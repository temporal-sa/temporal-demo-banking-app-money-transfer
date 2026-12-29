# frozen_string_literal: true

# Bug in Workflow Worker manager tests. The Workers need a real server: a
# Temporal dev server, which the test environment downloads the first time.

require 'logger'
require 'securerandom'
require 'test_helper'
require 'temporalio/client'
require 'temporalio/simple_plugin'
require 'temporalio/testing/workflow_environment'

require 'banking/activities'
require 'banking/backend_client'
require 'banking/bank_client'
require 'banking/bug_worker_manager'
require 'banking/bug_workflow'

# One dev server for every test in this file.
module DevServer
  def self.env
    @env ||= Temporalio::Testing::WorkflowEnvironment.start_local.tap do |env|
      Minitest.after_run { env.shutdown }
    end
  end
end

# The API's Bug in Workflow list, set by the test, and the Worker reports it
# was sent.
class FakeControl
  attr_accessor :failing

  def initialize
    @queues = []
    @reports = []
    @checks = 0
    @lock = Mutex.new
  end

  def set(*queues)
    @lock.synchronize { @queues = queues.map { |queue, version| Banking::BugQueue.new(queue, version) } }
  end

  def bug_queues
    @lock.synchronize do
      @checks += 1
      raise 'API restarting' if failing

      @queues.dup
    end
  end

  def report_worker(task_queue, identity, _version, state)
    @lock.synchronize { @reports << "#{task_queue} #{identity.split('@').first} #{state}" }
  end

  def reports = @lock.synchronize { @reports.dup }
  def checks = @lock.synchronize { @checks }
end

class BugWorkerManagerTest < Minitest::Test
  V1 = Banking::BugWorkerManager::BUG_VERSION
  V2 = Banking::BugWorkerManager::FIXED_VERSION

  def setup
    @env = DevServer.env
    @api = fake_api
    @control = FakeControl.new
    @backend = Banking::BackendClient.new(@api.url, logger: Logger.new(nil))
    @bank = Banking::BankClient.new(@api.url)
    @manager = manager_for(@env.client)
  end

  def teardown
    @manager.stop_all
    @backend.close
    @bank.close
    @api.close
  end

  def manager_for(client)
    Banking::BugWorkerManager.new(client, Banking::Activities.all(@backend, @bank), @control,
                                  logger: Logger.new(nil))
  end

  def test_finishes_the_stuck_transfer_once_the_fixed_worker_is_deployed
    queue = "bug-alice-#{SecureRandom.uuid}"
    @control.set([queue, V1])
    @manager.sync

    handle = @env.client.start_workflow(Banking::BUG_WORKFLOW_TYPE, SMALL,
                                        id: "transfer-#{SecureRandom.uuid}", task_queue: queue)
    # Stuck on the bug after the withdrawal: Running, its Workflow Task failing.
    wait_for('the transfer to get stuck on the bug') do
      handle.fetch_history_events.any? { |e| e.event_type == :EVENT_TYPE_WORKFLOW_TASK_FAILED }
    end
    assert_equal Temporalio::Client::WorkflowExecutionStatus::RUNNING, handle.describe.status

    @control.set([queue, V2])
    @manager.sync
    result = handle.result

    refute_empty result['withdrawalId'].to_s
    refute_empty result['depositId'].to_s
    # The fixed Worker replayed validate and withdraw from history: neither ran again.
    assert_equal({ 'validate' => 1, 'withdraw' => 1, 'deposit' => 1, 'bank withdraw' => 1, 'bank deposit' => 1 },
                 steps_run(@api.calls))
    # The old Worker stopped before the new one started.
    assert_equal ["#{queue} v1-bug started", "#{queue} v1-bug stopped", "#{queue} v2-fixed started"],
                 @control.reports
  end

  def test_leaves_another_browsers_worker_alone_when_one_browser_deploys
    @control.set(%W[bug-alice #{V1}], %W[bug-bob #{V1}])
    @manager.sync

    @control.set(%W[bug-alice #{V2}], %W[bug-bob #{V1}])
    @manager.sync

    assert_equal({ 'bug-alice' => V2, 'bug-bob' => V1 }, @manager.versions)
    bob = @control.reports.select { |r| r.start_with?('bug-bob') }
    assert_equal ['bug-bob v1-bug started'], bob, "bob's Worker started once and never stopped"
  end

  def test_stops_the_worker_of_a_queue_that_drops_off_the_list
    @control.set(%W[bug-alice #{V1}])
    @manager.sync

    @control.set
    @manager.sync

    assert_empty @manager.versions
    assert_equal 'bug-alice v1-bug stopped', @control.reports.last
  end

  def test_stops_every_worker_when_run_is_stopped
    @control.set(%W[bug-alice #{V1}], %W[bug-bob #{V1}])
    running = Thread.new { @manager.run }
    wait_for('run to start the Workers', timeout: 10) { @manager.versions.size == 2 }

    started = monotonic
    @manager.stop
    running.join

    assert_empty @manager.versions
    assert_equal 2, @control.reports.count { |r| r.end_with?('stopped') }
    # Both stop at the same time, well inside Docker's 10 s grace period.
    assert_operator monotonic - started, :<, 8
  end

  def test_keeps_checking_when_the_api_fails
    @control.failing = true
    running = Thread.new { @manager.run }
    wait_for('a second check', timeout: 10) { @control.checks >= 2 }
    @manager.stop
    running.join

    assert_empty @manager.versions
  end

  def test_removes_and_reports_a_worker_that_fails
    # A plugin that makes the first Worker fail: it runs, shuts down after
    # 0.2 seconds, and then raises. Later Workers run normally.
    runs = 0
    crash = Temporalio::SimplePlugin.new(name: 'crash', run_context: proc do |options, next_call|
      runs += 1
      next next_call.call(options) unless runs == 1

      cancellation, cancel = Temporalio::Cancellation.new(options.cancellation)
      Thread.new do
        sleep 0.2
        cancel.call
      end
      next_call.call(options.with(cancellation:))
      raise 'Worker crashed'
    end)
    manager = Banking::BugWorkerManager.new(@env.client, Banking::Activities.all(@backend, @bank), @control,
                                            logger: Logger.new(nil), worker_options: { plugins: [crash] })
    queue = "bug-crash-#{SecureRandom.uuid}"
    @control.set([queue, V1])
    manager.sync

    wait_for('the failed Worker to be removed', timeout: 20) { manager.versions.empty? }
    assert_equal ["#{queue} v1-bug started", "#{queue} v1-bug stopped"], @control.reports

    # The next check starts a new Worker on that queue.
    manager.sync
    assert_equal({ queue => V1 }, manager.versions)
    assert_equal ["#{queue} v1-bug started", "#{queue} v1-bug stopped", "#{queue} v1-bug started"], @control.reports
    sleep 0.5
    assert_equal({ queue => V1 }, manager.versions, 'the new Worker keeps running')
  ensure
    manager&.stop_all
  end
end
