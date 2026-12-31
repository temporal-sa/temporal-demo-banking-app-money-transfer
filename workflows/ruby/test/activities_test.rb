# frozen_string_literal: true

# Activity and bank client tests against a fake API and bank.

require 'logger'
require 'stringio'
require 'test_helper'
require 'temporalio/testing/activity_environment'

require 'banking/activities'
require 'banking/backend_client'
require 'banking/bank_client'

class ActivitiesTest < Minitest::Test
  # The StartToClose timeout the Workflow gives each Activity, in seconds.
  ACTIVITY_TIMEOUT = 5
  WORKFLOW_ID = 'transfer-1'
  DEPOSIT = { 'account' => 'ACC-002', 'amount' => 100, 'idempotencyKey' => 'key-1' }.freeze

  def setup
    @servers = []
    @clients = []
  end

  def teardown
    @clients.each(&:close)
    @servers.each(&:close)
  end

  def server(&)
    FakeServer.new(&).tap { |s| @servers << s }
  end

  # A bank that answers every bank call with status and body, and every other
  # call with 200.
  def bank_replying(status, body)
    server do |call|
      call.path.start_with?('/api/internal/bank/') ? [status, body] : [200, '{"ok":true}']
    end
  end

  # A server that never answers the calls for which the block returns true.
  def hanging(&hangs)
    server { |call| hangs.call(call.path) ? nil : [200, '{"ok":true}'] }
  end

  def activities_for(url, logger: Logger.new(nil))
    backend = Banking::BackendClient.new(url, logger:)
    bank = Banking::BankClient.new(url)
    @clients.push(backend, bank)
    Banking::Activities.all(backend, bank).to_h { |a| [a.class.name.split('::').last, a] }
  end

  def run_activity(activity, *args)
    info = Temporalio::Testing::ActivityEnvironment.default_info.with(workflow_id: WORKFLOW_ID, attempt: 1)
    Temporalio::Testing::ActivityEnvironment.new(info:).run(activity, *args)
  end

  # The ApplicationError an Activity failed with.
  def failure_of(&)
    assert_raises(Temporalio::Error::ApplicationError, &)
  end

  def bank_call(server)
    server.calls.find { |c| c.path.start_with?('/api/internal/bank/') }
  end

  def test_returns_the_banks_confirmation_id_for_a_deposit
    bank = bank_replying(200, '{"status":"ok","confirmation_id":"CONF-D"}')

    assert_equal({ 'confirmationId' => 'CONF-D' }, run_activity(activities_for(bank.url)['Deposit'], DEPOSIT))

    call = bank_call(bank)
    assert_equal "/api/internal/bank/deposit/#{WORKFLOW_ID}", call.path
    assert_equal({ 'account' => 'ACC-002', 'amount' => 100, 'idempotency_key' => 'key-1', 'attempt' => 1 },
                 JSON.parse(call.body))
  end

  def test_sends_the_withdrawals_confirmation_id_with_an_undo
    bank = bank_replying(200, '{"status":"ok","confirmation_id":"CONF-U"}')

    run_activity(activities_for(bank.url)['UndoWithdraw'], { 'confirmationId' => 'CONF-W' })

    call = bank_call(bank)
    assert_equal "/api/internal/bank/undo-withdraw/#{WORKFLOW_ID}", call.path
    sent = JSON.parse(call.body)
    assert_equal 'CONF-W', sent['withdrawal_id']
    assert_equal 'CONF-W', sent['idempotency_key']
  end

  def test_retries_a_bank_outage
    bank = bank_replying(503, '{"detail":"Bank API unavailable"}')

    failure = failure_of { run_activity(activities_for(bank.url)['Deposit'], DEPOSIT) }

    refute failure.non_retryable
    assert_equal 'BankUnavailable', failure.type
    assert_equal 'Bank API unavailable', failure.message
  end

  def test_doesnt_retry_an_invalid_account
    bank = bank_replying(422, '{"detail":"Account is invalid"}')

    failure = failure_of { run_activity(activities_for(bank.url)['Deposit'], DEPOSIT) }

    assert failure.non_retryable
    assert_equal 'BankRejected', failure.type
    assert_equal 'Account is invalid', failure.message
  end

  def test_fails_by_the_status_when_the_reply_isnt_json
    bank = bank_replying(502, '<html>Bad Gateway</html>')

    failure = failure_of { run_activity(activities_for(bank.url)['Withdraw'], DEPOSIT) }

    refute failure.non_retryable
    assert_equal 'The bank refused the withdraw', failure.message
  end

  def test_retries_a_request_timeout_and_a_rate_limit
    [408, 429].each do |status|
      bank = bank_replying(status, '{"detail":"Slow down"}')

      failure = failure_of { run_activity(activities_for(bank.url)['Withdraw'], DEPOSIT) }

      refute failure.non_retryable, status.to_s
    end
  end

  def test_retries_a_success_without_a_confirmation_id
    bank = bank_replying(200, '{"status":"ok"}')

    failure = failure_of { run_activity(activities_for(bank.url)['Withdraw'], DEPOSIT) }

    refute failure.non_retryable
    assert_equal "The bank's reply had no confirmation ID", failure.message
  end

  def test_retries_when_the_backend_url_isnt_set
    failure = failure_of { run_activity(activities_for('')['Withdraw'], DEPOSIT) }

    refute failure.non_retryable
  end

  def test_reads_at_most_1_mb_of_a_reply_and_still_works_after
    huge = "{\"confirmation_id\":\"#{'x' * (2 << 20)}\"}"
    replies = [[200, huge], [200, '{"status":"ok","confirmation_id":"CONF-2"}']]
    bank = server do |call|
      call.path.start_with?('/api/internal/bank/') ? replies.shift : [200, '{"ok":true}']
    end
    activities = activities_for(bank.url)

    # The cut-off reply isn't JSON, so it has no confirmation ID: retryable.
    failure = failure_of { run_activity(activities['Withdraw'], DEPOSIT) }
    refute failure.non_retryable
    assert_equal({ 'confirmationId' => 'CONF-2' }, run_activity(activities['Withdraw'], DEPOSIT))
  end

  def test_reuses_connections
    api = fake_api
    activities = activities_for(api.url)

    3.times { run_activity(activities['Withdraw'], DEPOSIT) }

    # Two clients (API and bank), each reusing one connection.
    assert_equal 9, api.calls.size
    assert_equal 2, api.connections
  end

  def test_logs_an_error_status_from_the_api_and_still_succeeds
    api = server { [503, '{"detail":"Unknown session"}'] }
    log = StringIO.new

    run_activity(activities_for(api.url, logger: Logger.new(log))['RegisterApproval'], SMALL)

    ['status=503', 'path=/api/internal/events', "path=/api/internal/pending-approvals/#{WORKFLOW_ID}"].each do |want|
      assert_includes log.string, want
    end
  end

  def test_doesnt_let_a_hung_api_time_out_the_activity
    api = hanging { true }
    activities = activities_for(api.url)
    backend = Banking::BackendClient.new(api.url, logger: Logger.new(nil))
    @clients << backend

    started = monotonic
    backend.emit(WORKFLOW_ID, 'validate', 'running')
    assert_operator monotonic - started, :<, 2, 'a callback to a hung API took too long'

    # Validate makes two callbacks around a second of work, and must still
    # finish inside its StartToClose timeout so a retry doesn't replay its UI
    # events.
    started = monotonic
    run_activity(activities['Validate'], SMALL)
    assert_operator monotonic - started, :<, ACTIVITY_TIMEOUT
  end

  def test_fails_the_call_to_a_hung_bank_inside_the_activity_timeout
    api = hanging { |path| path.start_with?('/api/internal/bank/') }

    started = monotonic
    failure = failure_of { run_activity(activities_for(api.url)['Withdraw'], DEPOSIT) }

    assert_operator monotonic - started, :<, ACTIVITY_TIMEOUT
    refute failure.non_retryable, 'a hung bank failed the withdrawal for good'
  end

  def test_fails_the_call_inside_the_activity_timeout_when_the_api_and_the_bank_both_hang
    # The API and the bank are one server in this demo, so they slow down together.
    api = hanging { true }

    started = monotonic
    failure = failure_of { run_activity(activities_for(api.url)['Withdraw'], DEPOSIT) }

    assert_operator monotonic - started, :<, ACTIVITY_TIMEOUT
    refute failure.non_retryable, 'a hung server failed the withdrawal for good'
  end

  def backend_for(url)
    Banking::BackendClient.new(url, logger: Logger.new(nil)).tap { |b| @clients << b }
  end

  def test_bug_queues_reads_the_apis_list
    api = server do |call|
      if call.path == '/api/internal/bug-queues'
        [200, '[{"task_queue":"MoneyTransfer-bug-a1","version":"v2","workflow_id":"x"}]']
      else
        [404, '{}']
      end
    end

    assert_equal [Banking::BugQueue.new('MoneyTransfer-bug-a1', 'v2')], backend_for(api.url).bug_queues
  end

  def test_bug_queues_fails_on_an_error_status
    api = server { [503, '{"detail":"restarting"}'] }

    # An empty list here would make the manager stop every Worker.
    assert_raises(RuntimeError) { backend_for(api.url).bug_queues }
  end

  def test_report_worker_posts_the_workers_state
    api = server { [200, '{"ok":true}'] }

    backend_for(api.url).report_worker('MoneyTransfer-bug-a1', 'worker-1', 'v2', 'started')

    assert_equal 1, api.calls.size
    call = api.calls.first
    assert_equal %w[POST /api/internal/bug-workers], [call.method, call.path]
    assert_equal({ 'task_queue' => 'MoneyTransfer-bug-a1', 'identity' => 'worker-1', 'version' => 'v2',
                   'state' => 'started' }, JSON.parse(call.body))
  end
end
