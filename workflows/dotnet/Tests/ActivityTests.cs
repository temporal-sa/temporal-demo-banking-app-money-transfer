using System.Diagnostics;
using System.Text.Json;
using Microsoft.Extensions.Logging;
using Temporalio.Exceptions;
using Temporalio.Testing;
using Xunit;
using static Banking.Tests.Helpers;

namespace Banking.Tests;

/// <summary>Activity and bank client tests against a fake API and bank.</summary>
public sealed class ActivityTests : IAsyncDisposable
{
    private const string WorkflowId = "transfer-1";

    /// <summary>The StartToClose timeout the Workflow gives each Activity.</summary>
    private static readonly TimeSpan ActivityTimeout = TimeSpan.FromSeconds(5);

    private static readonly BankRequest Deposit = new("ACC-002", 100, "key-1");

    private readonly List<FakeServer> servers = [];
    private readonly List<IDisposable> clients = [];

    public async ValueTask DisposeAsync()
    {
        clients.ForEach(c => c.Dispose());
        foreach (var server in servers)
        {
            await server.DisposeAsync();
        }
    }

    [Fact]
    public async Task ReturnsTheBanksConfirmationIdForADeposit()
    {
        var bank = await ServerAsync(BankReplying(200, """{"status":"ok","confirmation_id":"CONF-D"}"""));

        Assert.Equal(new BankConfirmation("CONF-D"), await RunAsync(ActivitiesFor(bank.Url), a => a.DepositAsync(Deposit)));

        var call = BankCall(bank);
        Assert.Equal($"/api/internal/bank/deposit/{WorkflowId}", call.Path);
        using var sent = JsonDocument.Parse(call.Body);
        Assert.Equal("ACC-002", sent.RootElement.GetProperty("account").GetString());
        Assert.Equal(100, sent.RootElement.GetProperty("amount").GetDouble());
        Assert.Equal("key-1", sent.RootElement.GetProperty("idempotency_key").GetString());
        Assert.Equal(1, sent.RootElement.GetProperty("attempt").GetInt32());
    }

    [Fact]
    public async Task SendsTheWithdrawalsConfirmationIdWithAnUndo()
    {
        var bank = await ServerAsync(BankReplying(200, """{"status":"ok","confirmation_id":"CONF-U"}"""));

        await RunAsync(ActivitiesFor(bank.Url), a => a.UndoWithdrawAsync(new("CONF-W")));

        var call = BankCall(bank);
        Assert.Equal($"/api/internal/bank/undo-withdraw/{WorkflowId}", call.Path);
        using var sent = JsonDocument.Parse(call.Body);
        Assert.Equal("CONF-W", sent.RootElement.GetProperty("withdrawal_id").GetString());
        Assert.Equal("CONF-W", sent.RootElement.GetProperty("idempotency_key").GetString());
    }

    [Fact]
    public async Task RetriesABankOutage()
    {
        var bank = await ServerAsync(BankReplying(503, """{"detail":"Bank API unavailable"}"""));

        var failure = await FailureOfAsync(ActivitiesFor(bank.Url), a => a.DepositAsync(Deposit));

        Assert.False(failure.NonRetryable);
        Assert.Equal("BankUnavailable", failure.ErrorType);
        Assert.Equal("Bank API unavailable", failure.Message);
    }

    [Fact]
    public async Task DoesntRetryAnInvalidAccount()
    {
        var bank = await ServerAsync(BankReplying(422, """{"detail":"Account is invalid"}"""));

        var failure = await FailureOfAsync(ActivitiesFor(bank.Url), a => a.DepositAsync(Deposit));

        Assert.True(failure.NonRetryable);
        Assert.Equal("BankRejected", failure.ErrorType);
        Assert.Equal("Account is invalid", failure.Message);
    }

    [Fact]
    public async Task FailsByTheStatusWhenTheReplyIsntJson()
    {
        var bank = await ServerAsync(BankReplying(502, "<html>Bad Gateway</html>"));

        var failure = await FailureOfAsync(ActivitiesFor(bank.Url), a => a.WithdrawAsync(Deposit));

        Assert.False(failure.NonRetryable);
        Assert.Equal("The bank refused the withdraw", failure.Message);
    }

    [Theory]
    [InlineData(408)]
    [InlineData(429)]
    public async Task RetriesARequestTimeoutAndARateLimit(int status)
    {
        var bank = await ServerAsync(BankReplying(status, """{"detail":"Slow down"}"""));

        var failure = await FailureOfAsync(ActivitiesFor(bank.Url), a => a.WithdrawAsync(Deposit));

        Assert.False(failure.NonRetryable);
    }

    [Fact]
    public async Task RetriesASuccessWithoutAConfirmationId()
    {
        var bank = await ServerAsync(BankReplying(200, """{"status":"ok"}"""));

        var failure = await FailureOfAsync(ActivitiesFor(bank.Url), a => a.WithdrawAsync(Deposit));

        Assert.False(failure.NonRetryable);
        Assert.Equal("The bank's reply had no confirmation ID", failure.Message);
    }

    [Fact]
    public async Task RetriesWhenTheBackendUrlIsntSet()
    {
        var failure = await FailureOfAsync(ActivitiesFor(string.Empty), a => a.WithdrawAsync(Deposit));

        Assert.False(failure.NonRetryable);
    }

    [Fact]
    public async Task LogsAnErrorStatusFromTheApiAndStillSucceeds()
    {
        var api = await ServerAsync(_ => (503, """{"detail":"Unknown session"}"""));
        var logger = new ListLogger();

        await RunAsync(ActivitiesFor(api.Url, logger), a => a.RegisterApprovalAsync(Small));

        var logs = string.Join("\n", logger.Messages);
        foreach (var want in new[] { "status=503", "path=/api/internal/events", $"path=/api/internal/pending-approvals/{WorkflowId}" })
        {
            Assert.True(logs.Contains(want, StringComparison.Ordinal), $"logs don't mention {want}:\n{logs}");
        }
    }

    [Fact]
    public async Task DoesntLetAHungApiTimeOutTheActivity()
    {
        var api = await ServerAsync(_ => null);
        var activities = ActivitiesFor(api.Url);

        var watch = Stopwatch.StartNew();
        await RunAsync(activities, a => a.ValidateAsync(Small));

        // Validate makes two callbacks around a second of work, and must still
        // finish inside its StartToClose timeout so a retry doesn't replay its
        // UI events.
        Assert.True(watch.Elapsed < ActivityTimeout, $"Validate took {watch.Elapsed}");
    }

    [Fact]
    public async Task FailsTheCallToAHungBankInsideTheActivityTimeout()
    {
        var api = await ServerAsync(call => call.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal)
            ? null
            : (200, """{"ok":true}"""));

        var watch = Stopwatch.StartNew();
        var failure = await FailureOfAsync(ActivitiesFor(api.Url), a => a.WithdrawAsync(Deposit));

        Assert.True(watch.Elapsed < ActivityTimeout, $"Withdraw took {watch.Elapsed}");
        Assert.False(failure.NonRetryable, "a hung bank failed the withdrawal for good");
    }

    [Fact]
    public async Task FailsTheCallInsideTheActivityTimeoutWhenTheApiAndTheBankBothHang()
    {
        // The API and the bank are one server in this demo, so they slow down together.
        var api = await ServerAsync(_ => null);

        var watch = Stopwatch.StartNew();
        var failure = await FailureOfAsync(ActivitiesFor(api.Url), a => a.WithdrawAsync(Deposit));

        Assert.True(watch.Elapsed < ActivityTimeout, $"Withdraw took {watch.Elapsed}");
        Assert.False(failure.NonRetryable, "a hung server failed the withdrawal for good");
    }

    [Fact]
    public async Task StopsTheBankCallWhenTheActivityIsCancelled()
    {
        var api = await ServerAsync(call => call.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal)
            ? null
            : (200, """{"ok":true}"""));
        var env = NewEnvironment();
        var activities = ActivitiesFor(api.Url);

        var running = env.RunAsync(() => activities.WithdrawAsync(Deposit));
        await WaitForAsync("the bank call", () => api.Calls.Any(c => c.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal)));
        env.CancellationTokenSource.Cancel();

        // A cancellation isn't a bank failure: the Activity is cancelled, not retried.
        await Assert.ThrowsAnyAsync<OperationCanceledException>(() => running);
    }

    private static ActivityEnvironment NewEnvironment() => new()
    {
        Info = ActivityEnvironment.DefaultInfo with { WorkflowId = WorkflowId, Attempt = 1 },
    };

    private static Task<T> RunAsync<T>(TransferActivities activities, Func<TransferActivities, Task<T>> activity) =>
        NewEnvironment().RunAsync(() => activity(activities));

    private static Task RunAsync(TransferActivities activities, Func<TransferActivities, Task> activity) =>
        NewEnvironment().RunAsync(() => activity(activities));

    /// <summary>The ApplicationFailureException an Activity failed with.</summary>
    private static Task<ApplicationFailureException> FailureOfAsync(
        TransferActivities activities, Func<TransferActivities, Task> activity) =>
        Assert.ThrowsAsync<ApplicationFailureException>(() => RunAsync(activities, activity));

    /// <summary>A bank that answers every bank call with status and body, and every other call with 200.</summary>
    private static Func<Callback, (int, string)?> BankReplying(int status, string body) => call =>
        call.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal) ? (status, body) : (200, """{"ok":true}""");

    private static Callback BankCall(FakeServer server) =>
        server.Calls.First(c => c.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal));

    private async Task<FakeServer> ServerAsync(Func<Callback, (int, string)?> handler)
    {
        var server = await FakeServer.StartAsync(handler);
        servers.Add(server);
        return server;
    }

    private TransferActivities ActivitiesFor(string url, ILogger? logger = null)
    {
        var backend = new BackendClient(url, logger);
        var bank = new BankClient(url);
        clients.Add(backend);
        clients.Add(bank);
        return new(backend, bank);
    }
}
