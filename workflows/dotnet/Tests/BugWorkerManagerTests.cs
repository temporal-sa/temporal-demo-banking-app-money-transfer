using Temporalio.Api.Enums.V1;
using Temporalio.Client;
using Temporalio.Testing;
using Xunit;
using static Banking.Tests.Helpers;

namespace Banking.Tests;

/// <summary>
/// The API's Bug in Workflow list, set by the test, and the Worker reports it
/// was sent.
/// </summary>
public sealed class FakeControl : IBugControl
{
    private readonly List<string> reports = [];

    public IReadOnlyList<BugQueue> Queues { get; set; } = [];

    /// <summary>When set, every check of the list fails with it.</summary>
    public Exception? Failure { get; set; }

    public int Checks { get; private set; }

    public IReadOnlyList<string> Reports
    {
        get
        {
            lock (reports)
            {
                return [.. reports];
            }
        }
    }

    public void Set(params BugQueue[] queues) => Queues = queues;

    public Task<IReadOnlyList<BugQueue>> BugQueuesAsync(CancellationToken token)
    {
        Checks++;
        return Failure is { } failure ? Task.FromException<IReadOnlyList<BugQueue>>(failure) : Task.FromResult(Queues);
    }

    public Task ReportWorkerAsync(string taskQueue, string identity, string version, string state)
    {
        lock (reports)
        {
            reports.Add($"{taskQueue} {identity.Split('@')[0]} {state}");
        }
        return Task.CompletedTask;
    }
}

/// <summary>A Temporal dev server for the bug Worker tests, which the SDK downloads the first time.</summary>
public sealed class DevServer : IAsyncLifetime
{
    public WorkflowEnvironment Env { get; private set; } = null!;

    public async Task InitializeAsync() => Env = await WorkflowEnvironment.StartLocalAsync();

    public async Task DisposeAsync() => await Env.ShutdownAsync();
}

/// <summary>Bug in Workflow Worker manager tests. The Workers need a real server.</summary>
public sealed class BugWorkerManagerTests : IClassFixture<DevServer>, IAsyncLifetime
{
    private readonly WorkflowEnvironment env;
    private readonly FakeControl control = new();
    private FakeServer api = null!;
    private BackendClient backend = null!;
    private BankClient bank = null!;
    private BugWorkerManager manager = null!;

    public BugWorkerManagerTests(DevServer server) => env = server.Env;

    private static BugQueue Q(string taskQueue, string version) => new(taskQueue, version);

    public async Task InitializeAsync()
    {
        api = await FakeServer.FakeApiAsync();
        backend = new(api.Url);
        bank = new(api.Url);
        manager = new(env.Client, new(backend, bank), control);
    }

    public async Task DisposeAsync()
    {
        await manager.StopAllAsync();
        backend.Dispose();
        bank.Dispose();
        await api.DisposeAsync();
    }

    [Fact]
    public async Task FinishesTheStuckTransferOnceTheFixedWorkerIsDeployed()
    {
        var queue = $"bug-alice-{Guid.NewGuid()}";
        control.Set(Q(queue, BugWorkerManager.BugVersion));
        await manager.SyncAsync();

        var handle = await env.Client.StartWorkflowAsync(
            (AccountTransferWorkflowRecoverableFailure wf) => wf.RunAsync(Small),
            new($"transfer-{Guid.NewGuid()}", queue));

        // Stuck on the bug after the withdrawal: Running, its Workflow Task failing.
        await WaitForAsync("the transfer to get stuck on the bug", async () =>
            (await handle.FetchHistoryAsync()).Events.Any(e => e.EventType == EventType.WorkflowTaskFailed));
        Assert.Equal(WorkflowExecutionStatus.Running, (await handle.DescribeAsync()).Status);

        control.Set(Q(queue, BugWorkerManager.FixedVersion));
        await manager.SyncAsync();
        var result = await handle.GetResultAsync().WaitAsync(TimeSpan.FromSeconds(60));

        Assert.False(string.IsNullOrEmpty(result.WithdrawalId));
        Assert.False(string.IsNullOrEmpty(result.DepositId));
        // The fixed Worker replayed validate and withdraw from history: neither ran again.
        Assert.Equal(
            new SortedDictionary<string, int>
            {
                ["bank deposit"] = 1,
                ["bank withdraw"] = 1,
                ["deposit"] = 1,
                ["validate"] = 1,
                ["withdraw"] = 1,
            },
            StepsRun(api.Calls));
        // The old Worker stopped before the new one started.
        Assert.Equal(
            [$"{queue} v1-bug started", $"{queue} v1-bug stopped", $"{queue} v2-fixed started"],
            control.Reports);
    }

    [Fact]
    public async Task LeavesAnotherBrowsersWorkerAloneWhenOneBrowserDeploys()
    {
        control.Set(Q("bug-alice", BugWorkerManager.BugVersion), Q("bug-bob", BugWorkerManager.BugVersion));
        await manager.SyncAsync();

        control.Set(Q("bug-alice", BugWorkerManager.FixedVersion), Q("bug-bob", BugWorkerManager.BugVersion));
        await manager.SyncAsync();

        Assert.Equal(
            new Dictionary<string, string>
            {
                ["bug-alice"] = BugWorkerManager.FixedVersion,
                ["bug-bob"] = BugWorkerManager.BugVersion,
            },
            manager.Versions());
        // Bob's Worker started once and never stopped.
        Assert.Equal(["bug-bob v1-bug started"], control.Reports.Where(r => r.StartsWith("bug-bob", StringComparison.Ordinal)));
    }

    [Fact]
    public async Task StopsTheWorkerOfAQueueThatDropsOffTheList()
    {
        control.Set(Q("bug-alice", BugWorkerManager.BugVersion));
        await manager.SyncAsync();

        control.Set();
        await manager.SyncAsync();

        Assert.Empty(manager.Versions());
        Assert.Equal("bug-alice v1-bug stopped", control.Reports[^1]);
    }

    [Fact]
    public async Task StopsEveryWorkerWhenRunIsStopped()
    {
        control.Set(Q("bug-alice", BugWorkerManager.BugVersion), Q("bug-bob", BugWorkerManager.BugVersion));
        using var stop = new CancellationTokenSource();
        var running = manager.RunAsync(stop.Token);
        await WaitForAsync("run to start the Workers", () => manager.Versions().Count == 2, TimeSpan.FromSeconds(10));

        stop.Cancel();
        await running;

        Assert.Empty(manager.Versions());
        Assert.Contains("bug-alice v1-bug stopped", control.Reports);
        Assert.Contains("bug-bob v1-bug stopped", control.Reports);
    }

    [Fact]
    public async Task KeepsCheckingWhenTheApiFails()
    {
        control.Failure = new HttpRequestException("API restarting");
        using var stop = new CancellationTokenSource();
        var running = manager.RunAsync(stop.Token);
        await WaitForAsync("a second check", () => control.Checks >= 2, TimeSpan.FromSeconds(10));

        stop.Cancel();
        await running;

        Assert.Empty(manager.Versions());
    }

    [Fact]
    public async Task RemovesAndReportsAWorkerThatFails()
    {
        // A Worker on a Namespace that doesn't exist fails as it starts.
        var missing = await TemporalClient.ConnectAsync(new(env.Client.Connection.Options.TargetHost!)
        {
            Namespace = $"missing-{Guid.NewGuid()}",
        });
        var failing = new BugWorkerManager(missing, new(backend, bank), control);

        control.Set(Q("bug-carol", BugWorkerManager.BugVersion));
        await failing.SyncAsync();

        await WaitForAsync("the failed Worker to be removed", () => failing.Versions().Count == 0, TimeSpan.FromSeconds(10));
        Assert.Equal(["bug-carol v1-bug started", "bug-carol v1-bug stopped"], control.Reports);
    }
}
