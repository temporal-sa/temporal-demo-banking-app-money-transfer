using System.Net.Http.Json;
using System.Text.Json.Serialization;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;

namespace Banking;

/// <summary>A step update for the browser.</summary>
public record StepEvent(string Step, string Status)
{
    public int Attempt { get; init; } = 1;

    public int MaxAttempts { get; init; } = 1;

    public string? Error { get; init; }

    public string Detail { get; init; } = string.Empty;
}

/// <summary>One Bug in Workflow queue to run, as the API lists it.</summary>
public record BugQueue(
    [property: JsonPropertyName("task_queue")] string TaskQueue,
    [property: JsonPropertyName("version")] string Version);

/// <summary>The API, as the Bug in Workflow Worker manager uses it.</summary>
public interface IBugControl
{
    /// <summary>Lists the Bug in Workflow queues to run, and with which version of the code.</summary>
    Task<IReadOnlyList<BugQueue>> BugQueuesAsync(CancellationToken token);

    /// <summary>Tells the API a Bug in Workflow Worker started or stopped, so the browser can show it.</summary>
    Task ReportWorkerAsync(string taskQueue, string identity, string version, string state);
}

/// <summary>
/// Pushes step updates, approvals and Bug in Workflow Worker reports to the
/// API, and asks it which Bug in Workflow queues to run. Every push is best
/// effort: a missed UI update shouldn't fail the Activity. With no URL, calls
/// do nothing.
/// </summary>
public sealed class BackendClient : IBugControl, IDisposable
{
    /// <summary>
    /// Bounds one call to the API, connection and body included. An Activity
    /// makes up to two callbacks around about a second of work, so this keeps a
    /// slow API well inside the Activities' 5 s StartToClose timeout. Timing out
    /// there would retry the Activity and replay its UI events.
    /// </summary>
    public static readonly TimeSpan CallbackTimeout = TimeSpan.FromSeconds(1);

    /// <summary>How many keep-alive connections the Worker holds open to the API.</summary>
    private const int MaxConnectionsPerHost = 64;

    private readonly string baseUrl;
    private readonly HttpClient http;
    private readonly ILogger logger;

    public BackendClient(string? baseUrl, ILogger? logger = null)
    {
        this.baseUrl = (baseUrl ?? string.Empty).TrimEnd('/');
        this.logger = logger ?? NullLogger.Instance;
        http = NewHttpClient(CallbackTimeout);
    }

    /// <summary>
    /// An HTTP client whose every call, connection and body included, ends
    /// within timeout. Connections are renewed every 2 minutes, so a long-lived
    /// Worker sees DNS changes, and a reply over 1 MiB fails.
    /// </summary>
    internal static HttpClient NewHttpClient(TimeSpan timeout) =>
        new(new SocketsHttpHandler
        {
            MaxConnectionsPerServer = MaxConnectionsPerHost,
            PooledConnectionLifetime = TimeSpan.FromMinutes(2),
        })
        {
            Timeout = timeout,
            MaxResponseContentBufferSize = 1 << 20,
        };

    /// <summary>Sends a step update.</summary>
    public Task EmitAsync(string workflowId, StepEvent update, CancellationToken token = default)
    {
        var body = new Dictionary<string, object>
        {
            ["workflow_id"] = workflowId,
            ["step"] = update.Step,
            ["status"] = update.Status,
            ["attempt"] = update.Attempt,
            ["max_attempts"] = update.MaxAttempts,
            ["detail"] = update.Detail,
            ["timestamp"] = Now(),
        };
        if (!string.IsNullOrEmpty(update.Error))
        {
            body["error"] = update.Error;
        }
        return SendAsync(HttpMethod.Post, "/api/internal/events", body, token);
    }

    /// <summary>Adds a pending approval.</summary>
    public Task RegisterApprovalAsync(string workflowId, TransferInput input, CancellationToken token = default) =>
        SendAsync(HttpMethod.Post, $"/api/internal/pending-approvals/{Uri.EscapeDataString(workflowId)}", new Dictionary<string, object>
        {
            ["from_account"] = input.FromAccount,
            ["to_account"] = input.ToAccount,
            ["amount"] = input.Amount,
            ["created_at"] = Now(),
        }, token);

    /// <summary>Drops a pending approval.</summary>
    public Task RemoveApprovalAsync(string workflowId, CancellationToken token = default) =>
        SendAsync(HttpMethod.Delete, $"/api/internal/pending-approvals/{Uri.EscapeDataString(workflowId)}", null, token);

    public async Task<IReadOnlyList<BugQueue>> BugQueuesAsync(CancellationToken token)
    {
        if (baseUrl.Length == 0)
        {
            return [];
        }
        const string path = "/api/internal/bug-queues";
        using var response = await http.GetAsync(baseUrl + path, token);
        if (!response.IsSuccessStatusCode)
        {
            throw new HttpRequestException($"GET {path}: {(int)response.StatusCode}");
        }
        return await response.Content.ReadFromJsonAsync<List<BugQueue>>(token) ?? [];
    }

    public Task ReportWorkerAsync(string taskQueue, string identity, string version, string state) =>
        SendAsync(HttpMethod.Post, "/api/internal/bug-workers", new Dictionary<string, object>
        {
            ["task_queue"] = taskQueue,
            ["identity"] = identity,
            ["version"] = version,
            ["state"] = state,
        }, CancellationToken.None);

    public void Dispose() => http.Dispose();

    /// <summary>The local time with its offset, to the second, as Go's RFC 3339.</summary>
    private static string Now() => DateTimeOffset.Now.ToString("yyyy-MM-dd'T'HH:mm:sszzz");

    private async Task SendAsync(HttpMethod method, string path, object? body, CancellationToken token)
    {
        if (baseUrl.Length == 0)
        {
            return;
        }
        try
        {
            using var request = new HttpRequestMessage(method, baseUrl + path);
            if (body != null)
            {
                request.Content = JsonContent.Create(body, body.GetType());
            }
            // Reads the body to the end, so the connection goes back to the pool.
            using var response = await http.SendAsync(request, token);
            if (!response.IsSuccessStatusCode)
            {
                logger.LogWarning(
                    "API callback was rejected: method={Method} path={Path} status={Status}",
                    method, path, (int)response.StatusCode);
            }
        }
        catch (Exception e) when (!token.IsCancellationRequested)
        {
            // Best effort, see the class comment. A cancellation still stops the call.
            logger.LogWarning("API callback failed: method={Method} path={Path} error={Error}", method, path, e.Message);
        }
    }
}
