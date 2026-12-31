# frozen_string_literal: true

require 'json'
require 'logger'
require 'temporalio/error'
require 'time'

require_relative 'http_client'

module Banking
  # One Bug in Workflow queue to run, as the API lists it.
  BugQueue = Struct.new(:task_queue, :version)

  # Pushes step updates, approvals and Bug in Workflow Worker reports to the
  # API, and asks it which Bug in Workflow queues to run. Every push is best
  # effort: a missed UI update shouldn't fail the Activity. With no URL, calls
  # do nothing.
  class BackendClient
    # Bounds one call to the API, in seconds, connection and body included. An
    # Activity makes up to two callbacks around about a second of work, so this
    # keeps a slow API well inside the Activities' 5 s StartToClose timeout.
    # Timing out there would retry the Activity and replay its UI events.
    CALLBACK_TIMEOUT = 1.0

    def initialize(base_url, logger: Logger.new($stdout))
      @base_url = base_url.chomp('/')
      @logger = logger
      @http = HttpClient.new(@base_url, CALLBACK_TIMEOUT)
    end

    # Sends a step update for the browser.
    def emit(workflow_id, step, status, attempt: 1, max_attempts: 1, error: nil, detail: '')
      event = {
        workflow_id:, step:, status:, attempt:, max_attempts:, detail:, timestamp: Time.now.iso8601
      }
      event[:error] = error if error && !error.empty?
      call_api(:post, '/api/internal/events', event)
    end

    # Adds a pending approval.
    def register_approval(workflow_id, input)
      call_api(:post, "/api/internal/pending-approvals/#{workflow_id}", {
                 from_account: input['fromAccount'], to_account: input['toAccount'],
                 amount: input['amount'], created_at: Time.now.iso8601
               })
    end

    # Drops a pending approval.
    def remove_approval(workflow_id)
      call_api(:delete, "/api/internal/pending-approvals/#{workflow_id}")
    end

    # Lists the Bug in Workflow queues to run, and with which version of the
    # code. Raises if the API can't answer.
    def bug_queues
      return [] if @base_url.empty?

      path = '/api/internal/bug-queues'
      reply = @http.request(:get, path)
      raise "GET #{path}: #{reply.status}" unless reply.status == 200

      JSON.parse(reply.body).map { |q| BugQueue.new(q.fetch('task_queue'), q.fetch('version')) }
    end

    # Tells the API a Bug in Workflow Worker started or stopped, so the browser
    # can show it.
    def report_worker(task_queue, identity, version, state)
      call_api(:post, '/api/internal/bug-workers', { task_queue:, identity:, version:, state: })
    end

    def close
      @http.close
    end

    private

    def call_api(method, path, body = nil)
      return if @base_url.empty?

      reply = @http.request(method, path, body)
      return if (200..299).cover?(reply.status)

      @logger.warn("API callback was rejected: method=#{method.upcase} path=#{path} status=#{reply.status}")
    rescue Temporalio::Error::CanceledError
      # An Activity cancellation still stops the call.
      raise
    rescue StandardError => e
      @logger.warn("API callback failed: method=#{method.upcase} path=#{path} error=#{e.class}: #{e.message}")
    end
  end
end
