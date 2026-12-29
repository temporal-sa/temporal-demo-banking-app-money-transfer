using System.Net.Http.Json;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace Banking;

/// <summary>
/// The bank refusing a call. A 5xx, such as an outage, is worth retrying; a
/// 4xx, such as an invalid account, will fail again.
/// </summary>
public class BankException(int status, string message) : Exception(message)
{
    public int Status { get; } = status;

    /// <summary>Whether the same call may work later: an outage, a timeout or a rate limit.</summary>
    public bool Retryable => Status >= 500 || Status == 408 || Status == 429;
}

/// <summary>
/// Calls the bank's withdraw and deposit API. In this demo, the app's server
/// plays the bank. With no URL, every call fails as an outage.
/// </summary>
public sealed class BankClient : IDisposable
{
    /// <summary>
    /// Bounds one call to the bank. The fake bank takes about a second. With a
    /// callback to the API before and after it (up to
    /// <see cref="BackendClient.CallbackTimeout"/> each), a hung bank still fails
    /// the Activity inside its 5 s StartToClose timeout, so the Activity reports
    /// the failure itself.
    /// </summary>
    public static readonly TimeSpan BankTimeout = TimeSpan.FromMilliseconds(2500);

    private readonly string baseUrl;
    private readonly HttpClient http;

    public BankClient(string? baseUrl)
    {
        this.baseUrl = (baseUrl ?? string.Empty).TrimEnd('/');
        http = BackendClient.NewHttpClient(BankTimeout);
    }

    /// <summary>
    /// Takes the amount out of the request's account and returns the bank's
    /// confirmation ID.
    /// </summary>
    public Task<string> WithdrawAsync(string transferId, BankRequest request, int attempt, CancellationToken token) =>
        CallAsync("withdraw", transferId, new Dictionary<string, object>
        {
            ["account"] = request.Account,
            ["amount"] = request.Amount,
            ["idempotency_key"] = request.IdempotencyKey,
            ["attempt"] = attempt,
        }, token);

    /// <summary>
    /// Puts the amount in the request's account and returns the bank's
    /// confirmation ID.
    /// </summary>
    public Task<string> DepositAsync(string transferId, BankRequest request, int attempt, CancellationToken token) =>
        CallAsync("deposit", transferId, new Dictionary<string, object>
        {
            ["account"] = request.Account,
            ["amount"] = request.Amount,
            ["idempotency_key"] = request.IdempotencyKey,
            ["attempt"] = attempt,
        }, token);

    /// <summary>
    /// Reverses the withdrawal with this confirmation ID and returns the bank's
    /// confirmation ID for the reversal.
    /// </summary>
    public Task<string> UndoWithdrawAsync(string transferId, string withdrawalId, int attempt, CancellationToken token) =>
        // The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
        CallAsync("undo-withdraw", transferId, new Dictionary<string, object>
        {
            ["withdrawal_id"] = withdrawalId,
            ["idempotency_key"] = withdrawalId,
            ["attempt"] = attempt,
        }, token);

    public void Dispose() => http.Dispose();

    private async Task<string> CallAsync(
        string operation, string transferId, Dictionary<string, object> body, CancellationToken token)
    {
        if (baseUrl.Length == 0)
        {
            throw new BankException(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached");
        }
        int status;
        byte[] data;
        try
        {
            using var response = await http.PostAsJsonAsync(
                $"{baseUrl}/api/internal/bank/{operation}/{Uri.EscapeDataString(transferId)}", body, token);
            status = (int)response.StatusCode;
            data = await response.Content.ReadAsByteArrayAsync(token);
        }
        catch (OperationCanceledException) when (!token.IsCancellationRequested)
        {
            // HttpClient's own timeout, not a cancellation.
            throw new BankException(503, "The bank can't be reached: the call timed out");
        }
        catch (HttpRequestException e)
        {
            throw new BankException(503, $"The bank can't be reached: {e.Message}");
        }

        // The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
        BankReply reply;
        try
        {
            reply = JsonSerializer.Deserialize<BankReply>(data) ?? new();
        }
        catch (JsonException)
        {
            reply = new();
        }
        if (status >= 400)
        {
            throw new BankException(
                status, string.IsNullOrEmpty(reply.Detail) ? $"The bank refused the {operation}" : reply.Detail);
        }
        if (string.IsNullOrEmpty(reply.ConfirmationId))
        {
            // Without the ID, a later undo couldn't name the withdrawal.
            throw new BankException(502, "The bank's reply had no confirmation ID");
        }
        return reply.ConfirmationId;
    }

    private sealed class BankReply
    {
        [JsonPropertyName("detail")]
        public string? Detail { get; set; }

        [JsonPropertyName("confirmation_id")]
        public string? ConfirmationId { get; set; }
    }
}
