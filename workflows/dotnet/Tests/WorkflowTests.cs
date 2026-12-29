using System.Text.Json;
using Temporalio.Activities;
using Temporalio.Api.Enums.V1;
using Temporalio.Api.OperatorService.V1;
using Temporalio.Client;
using Temporalio.Common;
using Temporalio.Exceptions;
using Temporalio.Testing;
using Temporalio.Worker;
using Xunit;
using static Banking.Tests.Helpers;

namespace Banking.Tests;

/// <summary>
/// Stands in for the Activities: records which ran, in order, and what they
/// were given.
/// </summary>
public class FakeActivities(bool depositFails = false, bool depositHangs = false)
{
    private readonly List<string> calls = [];

    public IReadOnlyList<string> Calls
    {
        get
        {
            lock (calls)
            {
                return [.. calls];
            }
        }
    }

    public List<string> Keys { get; } = [];

    public string Undone { get; private set; } = string.Empty;

    [Activity("Validate")]
    public Task ValidateAsync(TransferInput input) => Ran("Validate");

    [Activity("Withdraw")]
    public async Task<BankConfirmation> WithdrawAsync(BankRequest request)
    {
        await Ran("Withdraw");
        Keys.Add(request.IdempotencyKey);
        return new("CONF-W");
    }

    [Activity("Deposit")]
    public async Task<BankConfirmation> DepositAsync(BankRequest request)
    {
        await Ran("Deposit");
        Keys.Add(request.IdempotencyKey);
        // Heartbeats until the Activity is cancelled.
        while (depositHangs)
        {
            ActivityExecutionContext.Current.Heartbeat();
            await Task.Delay(100, ActivityExecutionContext.Current.CancellationToken);
        }
        if (depositFails)
        {
            throw new ApplicationFailureException("Account is invalid", "BankRejected", nonRetryable: true);
        }
        return new("CONF-D");
    }

    [Activity("UndoWithdraw")]
    public async Task<BankConfirmation> UndoWithdrawAsync(BankConfirmation withdrawal)
    {
        await Ran("UndoWithdraw");
        Undone = withdrawal.ConfirmationId;
        return new("CONF-U");
    }

    [Activity("SendNotification")]
    public Task SendNotificationAsync(TransferResult result) => Ran("SendNotification");

    [Activity("RegisterApproval")]
    public Task RegisterApprovalAsync(TransferInput input) => Ran("RegisterApproval");

    [Activity("RemoveApproval")]
    public Task RemoveApprovalAsync() => Ran("RemoveApproval");

    private Task Ran(string name)
    {
        lock (calls)
        {
            calls.Add(name);
        }
        return Task.CompletedTask;
    }
}

/// <summary>
/// Workflow tests on Temporal's time-skipping test server, and replay tests of
/// saved histories.
/// </summary>
public sealed class WorkflowTests : IAsyncLifetime
{
    private static readonly string Histories = Path.Combine(AppContext.BaseDirectory, "testdata", "histories");

    private WorkflowEnvironment env = null!;

    public async Task InitializeAsync()
    {
        env = await WorkflowEnvironment.StartTimeSkippingAsync();
        // The Workflow sets the Step Search Attribute; the server must know it.
        await env.Client.Connection.OperatorService.AddSearchAttributesAsync(new AddSearchAttributesRequest
        {
            Namespace = env.Client.Options.Namespace,
            SearchAttributes = { ["Step"] = IndexedValueType.Keyword },
        });
    }

    public async Task DisposeAsync() => await env.ShutdownAsync();

    [Fact]
    public async Task RunsEachStepInOrder()
    {
        var fake = new FakeActivities();
        var result = await RunAsync(fake, Small);

        Assert.Equal(new TransferResult("CONF-W", "CONF-D"), result);
        Assert.Equal(["Validate", "Withdraw", "Deposit", "SendNotification"], fake.Calls);
    }

    [Fact]
    public async Task WaitsForApprovalOnALargeTransferBeforeItWithdraws()
    {
        var fake = new FakeActivities();
        using var worker = NewWorker(fake);
        await worker.ExecuteAsync(async () =>
        {
            var handle = await StartAsync(worker, Large);
            await WaitForAsync("the approval to be registered", () => fake.Calls.Contains("RegisterApproval"));
            Assert.Equal(["Validate", "RegisterApproval"], fake.Calls);
            await handle.SignalAsync(wf => wf.ApproveTransferAsync());
            await handle.GetResultAsync();
        });

        Assert.Equal(["Validate", "RegisterApproval", "Withdraw", "Deposit", "SendNotification"], fake.Calls);
    }

    [Fact]
    public async Task FailsAnApprovalTimeoutBeforeAnyMoneyMoves()
    {
        var fake = new FakeActivities();
        var failure = await FailureOfAsync(fake, Large);

        Assert.Equal("ApprovalTimeout", failure.ErrorType);
        Assert.Equal(["Validate", "RegisterApproval", "RemoveApproval"], fake.Calls);
    }

    [Fact]
    public async Task FailsADeniedTransferAtOnceBeforeAnyMoneyMoves()
    {
        var fake = new FakeActivities();
        ApplicationFailureException? failure = null;
        using var worker = NewWorker(fake);
        await worker.ExecuteAsync(async () =>
        {
            var handle = await StartAsync(worker, Large);
            await WaitForAsync("the approval to be registered", () => fake.Calls.Contains("RegisterApproval"));
            await handle.SignalAsync(wf => wf.DenyTransferAsync());
            failure = await FailureOfAsync(handle);
        });

        Assert.Equal("ApprovalDenied", failure!.ErrorType);
        // No RemoveApproval call: the transfer ended on the denial, not on the timeout.
        Assert.Equal(["Validate", "RegisterApproval"], fake.Calls);
    }

    [Fact]
    public async Task UndoesTheWithdrawalWhenTheDepositFails()
    {
        var fake = new FakeActivities(depositFails: true);
        var failure = await FailureOfAsync(fake, Small);

        Assert.Equal("DepositFailed", failure.ErrorType);
        Assert.Equal("Account is invalid", failure.Message);
        Assert.Equal(["Validate", "Withdraw", "Deposit", "UndoWithdraw"], fake.Calls);
        Assert.Equal("CONF-W", fake.Undone);
    }

    [Fact]
    public async Task DoesntUndoTheWithdrawalWhenTheTransferIsCancelledDuringTheDeposit()
    {
        var fake = new FakeActivities(depositHangs: true);
        using var worker = NewWorker(fake);
        await worker.ExecuteAsync(async () =>
        {
            var handle = await StartAsync(worker, Small);
            await WaitForAsync("the deposit to start", () => fake.Calls.Contains("Deposit"));
            await handle.CancelAsync();
            var e = await Assert.ThrowsAsync<WorkflowFailedException>(() => handle.GetResultAsync());
            Assert.IsType<CanceledFailureException>(e.InnerException);
            Assert.Equal(WorkflowExecutionStatus.Canceled, (await handle.DescribeAsync()).Status);
        });

        // A cancellation isn't a deposit failure, so nothing is undone.
        Assert.DoesNotContain("UndoWithdraw", fake.Calls);
    }

    [Fact]
    public async Task GivesTheWithdrawalAndTheDepositTheSameIdempotencyKey()
    {
        var fake = new FakeActivities();
        await RunAsync(fake, Small);

        Assert.Equal(2, fake.Keys.Count);
        Assert.False(string.IsNullOrEmpty(fake.Keys[0]));
        Assert.Equal(fake.Keys[0], fake.Keys[1]);
    }

    // Between them these cases run every Activity for real: a happy path, an
    // approval that times out, and a deposit that fails and is undone.
    [Theory]
    [InlineData("happy", false, false)]
    [InlineData("timeout", true, false)]
    [InlineData("rejected", false, true)]
    public async Task SendsTheWorkflowIdWithEveryCallback(string name, bool large, bool depositFails)
    {
        var workflowId = $"transfer-7f3a-{name}";
        await using var api = await FakeServer.FakeApiAsync(depositFails);
        using var backend = new BackendClient(api.Url);
        using var bank = new BankClient(api.Url);
        using var worker = NewWorker(new TransferActivities(backend, bank));
        await worker.ExecuteAsync(async () =>
        {
            var handle = await StartAsync(worker, large ? Large : Small, workflowId);
            try
            {
                await handle.GetResultAsync();
            }
            catch (WorkflowFailedException)
            {
            }
        });

        var seen = new Dictionary<string, int>();
        foreach (var call in api.Calls)
        {
            string key;
            if (call.Method == "POST" && call.Path == "/api/internal/events")
            {
                key = "event";
                using var doc = JsonDocument.Parse(call.Body);
                Assert.Equal(workflowId, doc.RootElement.GetProperty("workflow_id").GetString());
            }
            else if (call.Path.StartsWith("/api/internal/pending-approvals/", StringComparison.Ordinal))
            {
                key = $"{call.Method} approval";
                Assert.Equal($"/api/internal/pending-approvals/{workflowId}", call.Path);
            }
            else if (call.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal))
            {
                key = "bank";
                Assert.EndsWith($"/{workflowId}", call.Path);
            }
            else
            {
                throw new Xunit.Sdk.XunitException($"unexpected callback {call.Method} {call.Path}");
            }
            seen[key] = seen.GetValueOrDefault(key) + 1;
        }

        Assert.True(seen.GetValueOrDefault("event") > 0, "the Workflow sent events");
        if (name == "timeout")
        {
            Assert.Equal(1, seen.GetValueOrDefault("POST approval"));
            Assert.Equal(1, seen.GetValueOrDefault("DELETE approval"));
        }
        if (name == "rejected")
        {
            // A withdraw, a deposit and an undo at the bank.
            Assert.Equal(3, seen.GetValueOrDefault("bank"));
        }
    }

    [Fact]
    public async Task BugStopsTheTransferAfterTheWithdrawalAndTheFixReplaysIt()
    {
        var fake = new FakeActivities();
        WorkflowHistory? history = null;
        using var worker = new TemporalWorker(
            env.Client,
            new TemporalWorkerOptions($"test-{Guid.NewGuid()}")
                .AddWorkflow<AccountTransferWorkflowRecoverableFailure>()
                .AddAllActivities(fake));
        await worker.ExecuteAsync(async () =>
        {
            var handle = await env.Client.StartWorkflowAsync(
                (AccountTransferWorkflowRecoverableFailure wf) => wf.RunAsync(Small),
                new($"transfer-{Guid.NewGuid()}", worker.Options.TaskQueue!));

            // An exception that isn't a Temporal failure fails the Workflow Task, not the Workflow.
            await WaitForAsync("the Workflow Task to fail", async () =>
                (await handle.FetchHistoryAsync()).Events.Any(e => e.EventType == EventType.WorkflowTaskFailed));
            Assert.Equal(WorkflowExecutionStatus.Running, (await handle.DescribeAsync()).Status);
            history = await handle.FetchHistoryAsync();
            await handle.TerminateAsync("test done");
        });

        Assert.Equal(["Validate", "Withdraw"], fake.Calls);
        var failed = history!.Events.First(e => e.EventType == EventType.WorkflowTaskFailed);
        Assert.Equal("Simulated bug - fix me!", failed.WorkflowTaskFailedEventAttributes.Failure.Message);
        // Version 2 makes the same commands as version 1 up to the bug, so it can
        // carry on with the stuck transfer.
        await new WorkflowReplayer(new WorkflowReplayerOptions().AddWorkflow<AccountTransferWorkflowRecoverableFailureFixed>())
            .ReplayWorkflowAsync(history);
    }

    // Replays real transfer histories through the current code: a happy path,
    // API Downtime, an approved and a timed-out approval, and Invalid Account. A
    // change that would break transfers already running fails here. After a
    // deliberate change to the Workflow, record new ones: run each scenario with
    // `make demo WORKER=dotnet`, then
    // `temporal workflow show -w <workflow_id> -o json > Tests/testdata/histories/<name>.json`.
    [Theory]
    [InlineData("happy")]
    [InlineData("downtime")]
    [InlineData("approved")]
    [InlineData("timeout")]
    [InlineData("invalid")]
    public async Task ReplaysTheSavedHistory(string name) =>
        await new WorkflowReplayer(new WorkflowReplayerOptions().AddWorkflow<AccountTransferWorkflow>())
            .ReplayWorkflowAsync(SavedHistory(name));

    // bug-stuck.json is a Bug in Workflow transfer recorded while stuck on the
    // bug: validate and withdraw done, its Workflow Task failing. "Deploy code
    // fix" depends on version 2 replaying it.
    [Fact]
    public async Task ReplaysASavedTransferStuckOnTheBugWithTheFix() =>
        await new WorkflowReplayer(
                new WorkflowReplayerOptions().AddWorkflow<AccountTransferWorkflowRecoverableFailureFixed>())
            .ReplayWorkflowAsync(SavedHistory("bug-stuck"));

    private static WorkflowHistory SavedHistory(string name) =>
        WorkflowHistory.FromJson(name, File.ReadAllText(Path.Combine(Histories, $"{name}.json")));

    /// <summary>A Worker for the transfer Workflow and these activities on a fresh Task Queue.</summary>
    private TemporalWorker NewWorker(object activities) => new(
        env.Client,
        new TemporalWorkerOptions($"test-{Guid.NewGuid()}")
            .AddWorkflow<AccountTransferWorkflow>()
            .AddAllActivities(activities.GetType(), activities));

    private Task<WorkflowHandle<AccountTransferWorkflow, TransferResult>> StartAsync(
        TemporalWorker worker, TransferInput input, string? workflowId = null) =>
        env.Client.StartWorkflowAsync(
            (AccountTransferWorkflow wf) => wf.RunAsync(input),
            new(workflowId ?? $"transfer-{Guid.NewGuid()}", worker.Options.TaskQueue!));

    private async Task<TransferResult> RunAsync(FakeActivities fake, TransferInput input)
    {
        using var worker = NewWorker(fake);
        return await worker.ExecuteAsync(async () => await (await StartAsync(worker, input)).GetResultAsync());
    }

    private async Task<ApplicationFailureException> FailureOfAsync(FakeActivities fake, TransferInput input)
    {
        using var worker = NewWorker(fake);
        return await worker.ExecuteAsync(async () => await FailureOfAsync(await StartAsync(worker, input)));
    }

    /// <summary>The ApplicationFailureException a Workflow failed with.</summary>
    private static async Task<ApplicationFailureException> FailureOfAsync(WorkflowHandle handle)
    {
        var e = await Assert.ThrowsAsync<WorkflowFailedException>(() => handle.GetResultAsync());
        return Assert.IsType<ApplicationFailureException>(e.InnerException);
    }
}
