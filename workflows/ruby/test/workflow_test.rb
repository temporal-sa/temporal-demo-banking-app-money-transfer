# frozen_string_literal: true

# Workflow tests on Temporal's time-skipping test server, and replay tests of
# saved histories.

require 'securerandom'
require 'test_helper'
require 'temporalio/api'
require 'temporalio/client'
require 'temporalio/testing/workflow_environment'
require 'temporalio/worker'
require 'temporalio/worker/workflow_replayer'
require 'temporalio/workflow_history'

require 'banking/account_transfer_workflow'
require 'banking/activities'
require 'banking/backend_client'
require 'banking/bank_client'
require 'banking/bug_workflow'

HISTORIES = File.expand_path('testdata/histories', __dir__)

# Records which fake Activities ran, in order, and what they were given.
class Recorder
  attr_reader :keys
  attr_accessor :undone

  def initialize(deposit_fails: false, deposit_hangs: false)
    @deposit_fails = deposit_fails
    @deposit_hangs = deposit_hangs
    @calls = []
    @keys = []
    @undone = nil
    @lock = Mutex.new
  end

  def deposit_fails? = @deposit_fails
  def deposit_hangs? = @deposit_hangs

  def ran(name, key = nil)
    @lock.synchronize do
      @calls << name
      @keys << key if key
    end
  end

  def calls
    @lock.synchronize { @calls.dup }
  end
end

# Stands in for the Activities, under the same names.
module Fakes
  # What every fake shares: the recorder.
  class Base < Temporalio::Activity::Definition
    def initialize(recorder)
      super()
      @recorder = recorder
    end
  end

  class Validate < Base
    def execute(_input) = @recorder.ran('Validate')
  end

  class Withdraw < Base
    def execute(request)
      @recorder.ran('Withdraw', request['idempotencyKey'])
      { 'confirmationId' => 'CONF-W' }
    end
  end

  class Deposit < Base
    def execute(request)
      @recorder.ran('Deposit', request['idempotencyKey'])
      # Heartbeats until the Activity is cancelled.
      loop do
        break unless @recorder.deposit_hangs?

        Temporalio::Activity::Context.current.heartbeat
        sleep 0.1
      end
      if @recorder.deposit_fails?
        raise Temporalio::Error::ApplicationError.new('Account is invalid', type: 'BankRejected', non_retryable: true)
      end

      { 'confirmationId' => 'CONF-D' }
    end
  end

  class UndoWithdraw < Base
    def execute(withdrawal)
      @recorder.ran('UndoWithdraw')
      @recorder.undone = withdrawal['confirmationId']
      { 'confirmationId' => 'CONF-U' }
    end
  end

  class SendNotification < Base
    def execute(_result) = @recorder.ran('SendNotification')
  end

  class RegisterApproval < Base
    def execute(_input) = @recorder.ran('RegisterApproval')
  end

  class RemoveApproval < Base
    def execute = @recorder.ran('RemoveApproval')
  end

  def self.all(recorder)
    [Validate, Withdraw, Deposit, UndoWithdraw, SendNotification, RegisterApproval, RemoveApproval]
      .map { |activity| activity.new(recorder) }
  end
end

# One time-skipping test server shared by the tests in this file. Tests that
# stop it from skipping time start their own with TestServer.start.
module TestServer
  def self.env
    @env ||= start.tap { |env| Minitest.after_run { env.shutdown } }
  end

  def self.start
    env = Temporalio::Testing::WorkflowEnvironment.start_time_skipping
    # The Workflow sets the Step Search Attribute; the server must know it.
    env.client.connection.operator_service.add_search_attributes(
      Temporalio::Api::OperatorService::V1::AddSearchAttributesRequest.new(
        namespace: env.client.namespace,
        search_attributes: { 'Step' => Temporalio::Api::Enums::V1::IndexedValueType::INDEXED_VALUE_TYPE_KEYWORD }
      )
    )
    env
  end
end

class WorkflowTest < Minitest::Test
  def env = @own_env || TestServer.env

  # Runs the block with a Worker for workflow and activities on a fresh Task Queue.
  def with_worker(activities, workflow: Banking::AccountTransferWorkflow, **options, &)
    worker = Temporalio::Worker.new(
      client: env.client, task_queue: "test-#{SecureRandom.uuid}", workflows: [workflow], activities:, **options
    )
    worker.run { yield worker }
  end

  def start(worker, input, workflow_id: "transfer-#{SecureRandom.uuid}", type: 'AccountTransferWorkflow')
    env.client.start_workflow(type, input, id: workflow_id, task_queue: worker.task_queue)
  end

  # The ApplicationError a Workflow failed with.
  def failure_of(handle)
    error = assert_raises(Temporalio::Error::WorkflowFailedError) { handle.result }
    assert_kind_of Temporalio::Error::ApplicationError, error.cause
    error.cause
  end

  def test_runs_each_step_in_order
    recorder = Recorder.new
    result = with_worker(Fakes.all(recorder)) { |w| start(w, SMALL).result }

    assert_equal({ 'withdrawalId' => 'CONF-W', 'depositId' => 'CONF-D' }, result)
    assert_equal %w[Validate Withdraw Deposit SendNotification], recorder.calls
  end

  def test_waits_for_approval_on_a_large_transfer_before_it_withdraws
    recorder = Recorder.new
    with_worker(Fakes.all(recorder)) do |w|
      handle = start(w, LARGE)
      wait_for('the approval to be registered') { recorder.calls.include?('RegisterApproval') }
      assert_equal %w[Validate RegisterApproval], recorder.calls, 'Activities ran while waiting'
      handle.signal('approveTransfer')
      handle.result
    end

    assert_equal %w[Validate RegisterApproval Withdraw Deposit SendNotification], recorder.calls
  end

  def test_fails_an_approval_timeout_before_any_money_moves
    recorder = Recorder.new
    failure = with_worker(Fakes.all(recorder)) { |w| failure_of(start(w, LARGE)) }

    assert_equal 'ApprovalTimeout', failure.type
    assert_equal %w[Validate RegisterApproval RemoveApproval], recorder.calls
  end

  def test_fails_a_denied_transfer_at_once_before_any_money_moves
    recorder = Recorder.new
    failure = with_worker(Fakes.all(recorder)) do |w|
      handle = start(w, LARGE)
      wait_for('the approval to be registered') { recorder.calls.include?('RegisterApproval') }
      handle.signal('denyTransfer')
      failure_of(handle)
    end

    assert_equal 'ApprovalDenied', failure.type
    # No RemoveApproval: the transfer ended on the denial, not on the timeout.
    assert_equal %w[Validate RegisterApproval], recorder.calls
  end

  def test_ends_canceled_when_cancelled_during_the_approval_wait
    recorder = Recorder.new
    with_worker(Fakes.all(recorder)) do |w|
      handle = start(w, LARGE)
      wait_for('the approval to be registered') { recorder.calls.include?('RegisterApproval') }
      handle.cancel
      error = assert_raises(Temporalio::Error::WorkflowFailedError) { handle.result }
      # Canceled, not failed with ApprovalTimeout.
      assert_kind_of Temporalio::Error::CanceledError, error.cause
      assert_equal Temporalio::Client::WorkflowExecutionStatus::CANCELED, handle.describe.status
    end

    # No RemoveApproval: that runs only when the approval times out.
    assert_equal %w[Validate RegisterApproval], recorder.calls
  end

  def test_undoes_the_withdrawal_when_the_deposit_fails
    recorder = Recorder.new(deposit_fails: true)
    failure = with_worker(Fakes.all(recorder)) { |w| failure_of(start(w, SMALL)) }

    assert_equal 'DepositFailed', failure.type
    assert_equal 'Account is invalid', failure.message
    assert_equal %w[Validate Withdraw Deposit UndoWithdraw], recorder.calls
    assert_equal 'CONF-W', recorder.undone, "the undo was given the withdrawal's confirmation"
  end

  def test_doesnt_undo_the_withdrawal_when_the_transfer_is_cancelled_during_the_deposit
    recorder = Recorder.new(deposit_hangs: true)
    # Its own test server: the cancelled Activity's result is dropped, and the
    # server holds time skipping until that Activity times out.
    @own_env = TestServer.start
    # Heartbeats go out at once, so the Activity hears of the cancellation.
    with_worker(Fakes.all(recorder), max_heartbeat_throttle_interval: 0.1,
                                     default_heartbeat_throttle_interval: 0.1) do |w|
      handle = start(w, SMALL)
      wait_for('the deposit to start') { recorder.calls.include?('Deposit') }
      handle.cancel
      error = assert_raises(Temporalio::Error::WorkflowFailedError) { handle.result }
      assert_kind_of Temporalio::Error::CanceledError, error.cause
      assert_equal Temporalio::Client::WorkflowExecutionStatus::CANCELED, handle.describe.status
    end

    # A cancellation isn't a deposit failure, so nothing is undone.
    refute_includes recorder.calls, 'UndoWithdraw'
  ensure
    @own_env&.shutdown
  end

  def test_gives_the_withdrawal_and_the_deposit_the_same_idempotency_key
    recorder = Recorder.new
    with_worker(Fakes.all(recorder)) { |w| start(w, SMALL).result }

    assert_equal 2, recorder.keys.size
    refute_empty recorder.keys[0]
    assert_equal recorder.keys[0], recorder.keys[1]
  end

  # Between them these cases run every Activity for real: a happy path, an
  # approval that times out, and a deposit that fails and is undone.
  { 'happy' => [SMALL, false], 'timeout' => [LARGE, false], 'rejected' => [SMALL, true] }
    .each do |name, (input, deposit_fails)|
    define_method("test_sends_the_workflow_id_with_every_callback_#{name}") do
      workflow_id = "transfer-7f3a-#{name}-#{SecureRandom.hex(4)}"
      api = fake_api(deposit_fails:)
      backend = Banking::BackendClient.new(api.url, logger: Logger.new(nil))
      bank = Banking::BankClient.new(api.url)
      begin
        with_worker(Banking::Activities.all(backend, bank)) do |w|
          handle = start(w, input, workflow_id:)
          begin
            handle.result
          rescue Temporalio::Error::WorkflowFailedError
            nil
          end
        end
      ensure
        backend.close
        bank.close
        api.close
      end

      seen = Hash.new(0)
      api.calls.each do |call|
        if call.method == 'POST' && call.path == '/api/internal/events'
          key = 'event'
          event = JSON.parse(call.body)
          assert_equal workflow_id, event['workflow_id'], "#{event['step']}/#{event['status']} event"
        elsif call.path.start_with?('/api/internal/pending-approvals/')
          key = "#{call.method} approval"
          assert_equal "/api/internal/pending-approvals/#{workflow_id}", call.path
        elsif call.path.start_with?('/api/internal/bank/')
          key = 'bank'
          assert call.path.end_with?("/#{workflow_id}"), "bank call #{call.path}"
        else
          flunk "unexpected callback #{call.method} #{call.path}"
        end
        seen[key] += 1
      end

      assert seen['event'].positive?, 'the Workflow sent events'
      if name == 'timeout'
        assert_equal 1, seen['POST approval'], 'one approval registered'
        assert_equal 1, seen['DELETE approval'], 'one approval removed'
      end
      assert_equal 3, seen['bank'], 'a withdraw, a deposit and an undo at the bank' if name == 'rejected'
    end
  end

  def test_bug_stops_the_transfer_after_the_withdrawal_and_the_fix_replays_it
    recorder = Recorder.new
    # Its own test server: after a Workflow Task fails, the server can no
    # longer skip time, and later tests that wait on a timer would wait in
    # real time.
    @own_env = TestServer.start
    history = with_worker(Fakes.all(recorder), workflow: Banking::AccountTransferWorkflowRecoverableFailure) do |w|
      handle = start(w, SMALL, type: Banking::BUG_WORKFLOW_TYPE)
      task_failed = lambda do
        handle.fetch_history_events.any? { |e| e.event_type == :EVENT_TYPE_WORKFLOW_TASK_FAILED }
      end
      # A plain Ruby exception fails the Workflow Task, not the Workflow.
      wait_for('the Workflow Task to fail') { task_failed.call }
      assert_equal Temporalio::Client::WorkflowExecutionStatus::RUNNING, handle.describe.status
      history = handle.fetch_history
      handle.terminate('test done')
      history
    end

    assert_equal %w[Validate Withdraw], recorder.calls
    failed = history.events.find { |e| e.event_type == :EVENT_TYPE_WORKFLOW_TASK_FAILED }
    assert_equal 'Simulated bug - fix me!', failed.workflow_task_failed_event_attributes.failure.message
    # Version 2 makes the same commands as version 1 up to the bug, so it can
    # carry on with the stuck transfer.
    Temporalio::Worker::WorkflowReplayer.new(workflows: [Banking::AccountTransferWorkflowRecoverableFailureFixed])
                                        .replay_workflow(history)
  ensure
    @own_env&.shutdown
  end

  def saved_history(name)
    Temporalio::WorkflowHistory.from_history_json(File.read(File.join(HISTORIES, "#{name}.json")))
  end

  # Replays real transfer histories through the current code: a happy path, API
  # Downtime, an approved and a timed-out approval, and Invalid Account. A
  # change that would break transfers already running fails here. After a
  # deliberate change to the Workflow, record new ones: run each scenario with
  # `make demo WORKER=ruby`, then
  # `temporal workflow show -w <workflow_id> -o json > test/testdata/histories/<name>.json`.
  %w[happy downtime approved timeout invalid].each do |name|
    define_method("test_replays_the_saved_#{name}_history") do
      Temporalio::Worker::WorkflowReplayer.new(workflows: [Banking::AccountTransferWorkflow])
                                          .replay_workflow(saved_history(name))
    end
  end

  # bug-stuck.json is a Bug in Workflow transfer recorded while stuck on the
  # bug: validate and withdraw done, its Workflow Task failing. "Deploy code
  # fix" depends on version 2 replaying it.
  def test_replays_a_saved_transfer_stuck_on_the_bug_with_the_fix
    Temporalio::Worker::WorkflowReplayer.new(workflows: [Banking::AccountTransferWorkflowRecoverableFailureFixed])
                                        .replay_workflow(saved_history('bug-stuck'))
  end
end
