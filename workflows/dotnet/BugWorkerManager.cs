using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;
using Temporalio.Client;
using Temporalio.Worker;
using Temporalio.Worker.Tuning;

namespace Banking;

/// <summary>
/// Runs the Bug in Workflow scenario's Workers: one per browser, each on that
/// browser's own Task Queue, so "Deploy code fix" in one browser changes only
/// that browser's Worker.
/// </summary>
/// <remarks>
/// Every couple of seconds it asks the API which queues to run and with which
/// version of the code. For a new queue it starts a Worker. When a queue's
/// version changes, it stops the old Worker before it starts the new one, so
/// the two versions never poll the same queue at once. When a queue drops off
/// the list, it stops its Worker. The main Worker, on the shared queue, isn't
/// touched.
/// </remarks>
public sealed class BugWorkerManager(
    ITemporalClient client, TransferActivities activities, IBugControl control, ILogger? logger = null)
{
    /// <summary>The Bug in Workflow code version with the bug.</summary>
    public const string BugVersion = "v1";

    /// <summary>The Bug in Workflow code version with the fix.</summary>
    public const string FixedVersion = "v2";

    /// <summary>How often the manager asks the API which queues to run.</summary>
    private static readonly TimeSpan SyncInterval = TimeSpan.FromSeconds(2);

    private readonly ILogger logger = logger ?? NullLogger.Instance;

    private readonly Dictionary<string, Running> running = [];

    // Syncs and the final stop run one at a time.
    private readonly SemaphoreSlim gate = new(1, 1);

    /// <summary>
    /// Checks the API every two seconds until stop is cancelled, then stops every
    /// Worker it started.
    /// </summary>
    public async Task RunAsync(CancellationToken stop)
    {
        try
        {
            while (!stop.IsCancellationRequested)
            {
                try
                {
                    await SyncAsync(stop);
                }
                catch (Exception e) when (!stop.IsCancellationRequested)
                {
                    // The API may be restarting; the next check tries again.
                    logger.LogWarning("Bug in Workflow Workers: couldn't check the API: {Error}", e.Message);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                try
                {
                    await Task.Delay(SyncInterval, stop);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
            }
        }
        finally
        {
            await StopAllAsync();
        }
    }

    /// <summary>Makes one check: starts, swaps and stops Workers to match the API's list.</summary>
    public async Task SyncAsync(CancellationToken token = default)
    {
        await gate.WaitAsync(token);
        try
        {
            var queues = await control.BugQueuesAsync(token);
            var wanted = new Dictionary<string, string>();
            foreach (var queue in queues)
            {
                wanted[queue.TaskQueue] = queue.Version;
            }
            foreach (var (queue, worker) in Snapshot())
            {
                if (!wanted.TryGetValue(queue, out var version) || version != worker.Version)
                {
                    await StopAsync(queue);
                }
            }
            foreach (var (queue, version) in wanted)
            {
                bool started;
                lock (running)
                {
                    started = running.ContainsKey(queue);
                }
                if (started)
                {
                    continue;
                }
                try
                {
                    await StartAsync(queue, version);
                }
                catch (Exception e)
                {
                    logger.LogError(e, "Bug in Workflow: couldn't start a Worker on {TaskQueue}", queue);
                }
            }
        }
        finally
        {
            gate.Release();
        }
    }

    /// <summary>The queues with a Worker now, and each one's version.</summary>
    public IReadOnlyDictionary<string, string> Versions()
    {
        lock (running)
        {
            return running.ToDictionary(r => r.Key, r => r.Value.Version);
        }
    }

    /// <summary>
    /// Stops every Worker it started, all at once, so a shutdown takes no longer
    /// than the slowest one.
    /// </summary>
    public async Task StopAllAsync()
    {
        await gate.WaitAsync();
        try
        {
            await Task.WhenAll(Snapshot().Select(r => StopAsync(r.Key)));
        }
        finally
        {
            gate.Release();
        }
    }

    /// <summary>
    /// A copy of the running Workers. A Worker that fails removes itself from
    /// another thread, so every read takes the lock.
    /// </summary>
    private List<KeyValuePair<string, Running>> Snapshot()
    {
        lock (running)
        {
            return [.. running];
        }
    }

    private async Task StartAsync(string queue, string version)
    {
        var fixedVersion = version == FixedVersion;
        var identity = (fixedVersion ? "v2-fixed@" : "v1-bug@") + ProcessName();
        // Few slots and pollers: one browser's transfers need little, and each of
        // these Workers holds open long polls to Temporal, up to
        // BANKING_MAX_BUG_WORKERS of them per process.
        var options = new TemporalWorkerOptions(queue)
        {
            Identity = identity,
            MaxConcurrentWorkflowTasks = 2,
            MaxConcurrentActivities = 5,
            WorkflowTaskPollerBehavior = new PollerBehavior.SimpleMaximum(2),
            ActivityTaskPollerBehavior = new PollerBehavior.SimpleMaximum(1),
            MaxCachedWorkflows = 10,
            GracefulShutdownTimeout = TimeSpan.FromSeconds(5),
        };
        if (fixedVersion)
        {
            options.AddWorkflow<AccountTransferWorkflowRecoverableFailureFixed>();
        }
        else
        {
            options.AddWorkflow<AccountTransferWorkflowRecoverableFailure>();
        }
        options.AddAllActivities(activities);

        var worker = new Running(version, identity, new TemporalWorker(client, options), new CancellationTokenSource());
        lock (running)
        {
            running[queue] = worker;
        }
        // Report before the Worker runs, so a Worker that fails at once can't
        // report "stopped" first.
        await control.ReportWorkerAsync(queue, identity, version, "started");
        worker.Task = RunWorkerAsync(queue, worker);
        logger.LogInformation("Bug in Workflow: started Worker {Identity} on {TaskQueue}", identity, queue);
    }

    private async Task RunWorkerAsync(string queue, Running worker)
    {
        // Return to StartAsync at once; the Worker runs on until it is stopped or fails.
        await Task.Yield();
        try
        {
            await worker.Worker.ExecuteAsync(worker.Stop.Token);
        }
        catch (OperationCanceledException) when (worker.Stop.IsCancellationRequested)
        {
            // Stopped by StopAsync.
        }
        catch (Exception e)
        {
            logger.LogError(e, "Bug in Workflow: Worker {Identity} on {TaskQueue} failed", worker.Identity, queue);
            // The next check starts a new one. StopAsync reports the Workers it
            // stops, so report only one that failed while still listed.
            bool listed;
            lock (running)
            {
                listed = running.TryGetValue(queue, out var current) && current == worker;
                if (listed)
                {
                    running.Remove(queue);
                }
            }
            if (listed)
            {
                worker.Worker.Dispose();
                worker.Stop.Dispose();
                await control.ReportWorkerAsync(queue, worker.Identity, worker.Version, "stopped");
            }
        }
    }

    private async Task StopAsync(string queue)
    {
        Running? worker;
        lock (running)
        {
            if (!running.Remove(queue, out worker))
            {
                return;
            }
        }
        // ExecuteAsync stops polling and waits for in-flight Activities, up to
        // GracefulShutdownTimeout.
        worker.Stop.Cancel();
        if (worker.Task != null)
        {
            await worker.Task;
        }
        worker.Worker.Dispose();
        worker.Stop.Dispose();
        await control.ReportWorkerAsync(queue, worker.Identity, worker.Version, "stopped");
        logger.LogInformation("Bug in Workflow: stopped Worker {Identity} on {TaskQueue}", worker.Identity, queue);
    }

    /// <summary>pid@host, as the SDK's own default Worker identity has it.</summary>
    private static string ProcessName() => $"{Environment.ProcessId}@{Environment.MachineName}";

    private sealed class Running(string version, string identity, TemporalWorker worker, CancellationTokenSource stop)
    {
        public string Version { get; } = version;

        public string Identity { get; } = identity;

        public TemporalWorker Worker { get; } = worker;

        public CancellationTokenSource Stop { get; } = stop;

        public Task? Task { get; set; }
    }
}
