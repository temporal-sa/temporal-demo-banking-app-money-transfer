# frozen_string_literal: true

require 'logger'
require 'socket'
require 'temporalio/cancellation'
require 'temporalio/worker'

require_relative 'bug_workflow'

module Banking
  # Runs the Bug in Workflow scenario's Workers: one per browser, each on that
  # browser's own Task Queue, so "Deploy code fix" in one browser changes only
  # that browser's Worker.
  #
  # Every couple of seconds it asks the API which queues to run and with which
  # version of the code. For a new queue it starts a Worker. When a queue's
  # version changes, it stops the old Worker before it starts the new one, so
  # the two versions never poll the same queue at once. When a queue drops off
  # the list, it stops its Worker. The main Worker, on the shared queue, isn't
  # touched.
  #
  # control is the API, as the manager uses it: it answers bug_queues and
  # report_worker(task_queue, identity, version, state), as BackendClient does.
  class BugWorkerManager
    # The Bug in Workflow code versions: v1 has the bug, v2 has the fix.
    BUG_VERSION = 'v1'
    FIXED_VERSION = 'v2'

    # How often the manager asks the API which queues to run, in seconds.
    SYNC_INTERVAL = 2

    # How long a stopping Worker gives its in-flight Activities, in seconds.
    SHUTDOWN_SECONDS = 5

    Running = Struct.new(:version, :identity, :worker, :cancel, :thread)

    # worker_options are added to every Worker's options, such as the thread
    # pool a payload codec needs.
    def initialize(client, activities, control, logger: Logger.new($stdout), worker_options: {})
      @client = client
      @activities = activities
      @control = control
      @logger = logger
      @worker_options = worker_options
      # The running Workers, by queue. Read and changed only under @lock.
      @running = {}
      @lock = Mutex.new
      # Syncs and the final stop run one at a time. A Worker that fails takes
      # only @lock, so it can remove itself while a sync waits for another.
      @sync_lock = Mutex.new
      @wake = Thread::Queue.new
      @stopped = false
    end

    # Checks the API every two seconds until stop is called, then stops every
    # Worker it started.
    def run
      until @stopped
        begin
          sync
        rescue StandardError => e
          # The API may be restarting; the next check tries again.
          @logger.warn("Bug in Workflow Workers: couldn't check the API: #{e.class}: #{e.message}") unless @stopped
        end
        @wake.pop(timeout: SYNC_INTERVAL)
      end
    ensure
      stop_all
    end

    # Makes run return, after it stops the Workers. Safe to call from any thread.
    def stop
      @stopped = true
      @wake.push(:stop)
    end

    # Makes one check: starts, swaps and stops Workers to match the API's list.
    def sync
      @sync_lock.synchronize do
        wanted = @control.bug_queues.to_h { |q| [q.task_queue, q.version] }
        stale = @lock.synchronize { @running.reject { |queue, r| wanted[queue] == r.version }.keys }
        stop_workers(stale)
        wanted.each do |queue, version|
          next if @lock.synchronize { @running.key?(queue) }

          begin
            start_worker(queue, version)
          rescue StandardError => e
            @logger.error("Bug in Workflow: couldn't start a Worker on #{queue}: #{e.class}: #{e.message}")
          end
        end
      end
    end

    # The queues with a Worker now, and each one's version.
    def versions
      @lock.synchronize { @running.transform_values(&:version) }
    end

    # Stops every Worker it started, all at once, so a shutdown takes no longer
    # than the slowest one.
    def stop_all
      @sync_lock.synchronize { stop_workers(@lock.synchronize { @running.keys }) }
    end

    private

    def start_worker(queue, version)
      fixed = version == FIXED_VERSION
      identity = "#{fixed ? 'v2-fixed' : 'v1-bug'}@#{process_name}"
      # Few slots and pollers: one browser's transfers need little, and each of
      # these Workers holds open long polls to Temporal, up to
      # BANKING_MAX_BUG_WORKERS of them per process.
      worker = Temporalio::Worker.new(
        client: @client,
        task_queue: queue,
        identity:,
        workflows: [fixed ? AccountTransferWorkflowRecoverableFailureFixed : AccountTransferWorkflowRecoverableFailure],
        activities: @activities,
        tuner: Temporalio::Worker::Tuner.create_fixed(workflow_slots: 2, activity_slots: 5, local_activity_slots: 1),
        workflow_task_poller_behavior: Temporalio::Worker::PollerBehavior::SimpleMaximum.new(2),
        activity_task_poller_behavior: Temporalio::Worker::PollerBehavior::SimpleMaximum.new(1),
        max_cached_workflows: 10,
        graceful_shutdown_period: SHUTDOWN_SECONDS,
        **@worker_options
      )
      cancellation, cancel = Temporalio::Cancellation.new
      running = Running.new(version, identity, worker, cancel, nil)
      @lock.synchronize { @running[queue] = running }
      # Reported before the Worker runs, so a Worker that fails at once reports
      # "stopped" after "started".
      @control.report_worker(queue, identity, version, 'started')
      @logger.info("Bug in Workflow: started Worker #{identity} on #{queue}")
      running.thread = Thread.new { run_worker(queue, running, cancellation) }
    end

    def run_worker(queue, running, cancellation)
      running.worker.run(cancellation:)
    rescue Exception => e # rubocop:disable Lint/RescueException -- any failure stops this Worker
      @logger.error("Bug in Workflow: Worker #{running.identity} on #{queue} failed: #{e.class}: #{e.message}")
      # The next check starts a new one. stop_workers reports the Workers it
      # stops, so report only one that failed while still listed.
      listed = @lock.synchronize { @running[queue].equal?(running) && @running.delete(queue) }
      @control.report_worker(queue, running.identity, running.version, 'stopped') if listed
    end

    # Stops these queues' Workers at the same time, and reports each one.
    def stop_workers(queues)
      stopping = @lock.synchronize { queues.filter_map { |queue| [queue, @running.delete(queue)] if @running.key?(queue) } }
      # Ask every Worker to stop first, then wait for each one.
      stopping.each { |_, running| running.cancel.call }
      stopping.each do |queue, running|
        running.thread&.join
        @control.report_worker(queue, running.identity, running.version, 'stopped')
        @logger.info("Bug in Workflow: stopped Worker #{running.identity} on #{queue}")
      end
    end

    # pid@host, as the SDK's own default Worker identity has it.
    def process_name
      "#{Process.pid}@#{Socket.gethostname}"
    end
  end
end
