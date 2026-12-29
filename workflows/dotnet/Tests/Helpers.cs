using System.Collections.Concurrent;
using System.Diagnostics;
using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;

namespace Banking.Tests;

/// <summary>One request the fake server received.</summary>
public record Callback(string Method, string Path, string Body);

/// <summary>
/// An HTTP server on a free port that keeps every request and answers with its
/// handler. A handler that returns null never answers.
/// </summary>
public sealed class FakeServer : IAsyncDisposable
{
    private readonly WebApplication app;
    private readonly ConcurrentQueue<Callback> calls = new();

    private FakeServer(WebApplication app) => this.app = app;

    public string Url { get; private set; } = string.Empty;

    public IReadOnlyList<Callback> Calls => [.. calls];

    public static async Task<FakeServer> StartAsync(Func<Callback, (int Status, string Body)?> handler)
    {
        var builder = WebApplication.CreateSlimBuilder();
        builder.Logging.ClearProviders();
        builder.WebHost.UseUrls("http://127.0.0.1:0");
        var app = builder.Build();
        var server = new FakeServer(app);
        app.Run(async context =>
        {
            using var reader = new StreamReader(context.Request.Body);
            var call = new Callback(context.Request.Method, context.Request.Path.Value ?? string.Empty, await reader.ReadToEndAsync());
            server.calls.Enqueue(call);
            if (handler(call) is not { } reply)
            {
                // Hangs until the client gives up.
                await Task.Delay(Timeout.Infinite, context.RequestAborted).ContinueWith(_ => { });
                return;
            }
            context.Response.StatusCode = reply.Status;
            context.Response.ContentType = "application/json";
            await context.Response.WriteAsync(reply.Body);
        });
        await app.StartAsync();
        server.Url = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>()!.Addresses.First();
        return server;
    }

    /// <summary>
    /// A stand-in for the app's server: it plays the bank, failing deposits with
    /// 422 when depositFails is set, and answers every other call with 200.
    /// </summary>
    public static Task<FakeServer> FakeApiAsync(bool depositFails = false) => StartAsync(call =>
    {
        if (depositFails && call.Path.StartsWith("/api/internal/bank/deposit/", StringComparison.Ordinal))
        {
            return (422, """{"detail":"Account is invalid"}""");
        }
        if (call.Path.StartsWith("/api/internal/bank/", StringComparison.Ordinal))
        {
            return (200, """{"status":"ok","confirmation_id":"CONF-1"}""");
        }
        return (200, """{"ok":true}""");
    });

    public async ValueTask DisposeAsync()
    {
        using var timeout = new CancellationTokenSource(TimeSpan.FromMilliseconds(100));
        await app.StopAsync(timeout.Token);
        await app.DisposeAsync();
    }
}

public static class Helpers
{
    public static readonly TransferInput Small = new(100, "ACC-001", "ACC-002");
    public static readonly TransferInput Large = new(1_500, "ACC-001", "ACC-002");

    /// <summary>Waits until check returns true, or fails after timeout.</summary>
    public static async Task WaitForAsync(string what, Func<Task<bool>> check, TimeSpan? timeout = null)
    {
        var watch = Stopwatch.StartNew();
        while (!await check())
        {
            if (watch.Elapsed > (timeout ?? TimeSpan.FromSeconds(30)))
            {
                throw new TimeoutException($"Timed out waiting for {what}");
            }
            await Task.Delay(100);
        }
    }

    public static Task WaitForAsync(string what, Func<bool> check, TimeSpan? timeout = null) =>
        WaitForAsync(what, () => Task.FromResult(check()), timeout);

    /// <summary>
    /// The step events and bank calls in a list of callbacks, counted: what a
    /// step that ran again would repeat.
    /// </summary>
    public static SortedDictionary<string, int> StepsRun(IEnumerable<Callback> calls)
    {
        var ran = new SortedDictionary<string, int>();
        void Count(string key) => ran[key] = ran.GetValueOrDefault(key) + 1;
        foreach (var call in calls)
        {
            if (call.Path == "/api/internal/events")
            {
                using var doc = JsonDocument.Parse(call.Body);
                if (doc.RootElement.GetProperty("status").GetString() == "running")
                {
                    Count(doc.RootElement.GetProperty("step").GetString()!);
                }
            }
            var bank = Regex.Match(call.Path, "^/api/internal/bank/([^/]+)/");
            if (bank.Success)
            {
                Count($"bank {bank.Groups[1].Value}");
            }
        }
        return ran;
    }
}

/// <summary>A logger that keeps every message, for tests to check.</summary>
public sealed class ListLogger : ILogger
{
    private readonly ConcurrentQueue<string> messages = new();

    public IReadOnlyList<string> Messages => [.. messages];

    public IDisposable? BeginScope<TState>(TState state)
        where TState : notnull => null;

    public bool IsEnabled(LogLevel logLevel) => true;

    public void Log<TState>(
        LogLevel logLevel, EventId eventId, TState state, Exception? exception, Func<TState, Exception?, string> formatter) =>
        messages.Enqueue($"{logLevel}: {formatter(state, exception)}");
}
