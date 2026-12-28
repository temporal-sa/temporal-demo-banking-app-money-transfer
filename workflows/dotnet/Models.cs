using System.Linq.Expressions;
using System.Text.Json.Serialization;
using Temporalio.Workflows;

namespace Banking;

/// <summary>What the app sends to start a transfer. Field names match the API's JSON.</summary>
public record TransferInput(
    [property: JsonPropertyName("amount")] double Amount,
    [property: JsonPropertyName("fromAccount")] string FromAccount,
    [property: JsonPropertyName("toAccount")] string ToAccount);

/// <summary>
/// A withdraw or deposit at the bank. The idempotency key lets the bank spot a
/// retried call.
/// </summary>
public record BankRequest(
    [property: JsonPropertyName("account")] string Account,
    [property: JsonPropertyName("amount")] double Amount,
    [property: JsonPropertyName("idempotencyKey")] string IdempotencyKey)
{
    /// <summary>The withdrawal from the sender's account.</summary>
    public static BankRequest From(TransferInput input, string key) =>
        new(input.FromAccount, input.Amount, key);

    /// <summary>The deposit into the receiver's account.</summary>
    public static BankRequest To(TransferInput input, string key) =>
        new(input.ToAccount, input.Amount, key);
}

/// <summary>The bank's record of a withdraw, deposit or undo.</summary>
public record BankConfirmation([property: JsonPropertyName("confirmationId")] string ConfirmationId);

/// <summary>What a finished transfer returns: the bank's confirmation for each side.</summary>
public record TransferResult(
    [property: JsonPropertyName("withdrawalId")] string WithdrawalId,
    [property: JsonPropertyName("depositId")] string DepositId);

/// <summary>Settings the Workflows, the Workers and the tests share.</summary>
public static class Transfer
{
    /// <summary>The Task Queue, when TEMPORAL_TASK_QUEUE isn't set.</summary>
    public const string TaskQueue = "MoneyTransfer";

    /// <summary>
    /// The Workflow Type of the Bug in Workflow scenario. Both versions of its
    /// code register under it.
    /// </summary>
    public const string BugWorkflowType = "AccountTransferWorkflowRecoverableFailure";

    // This demo uses Temporal's default Retry Policy. To adjust retries, set a RetryPolicy.
    // See https://docs.temporal.io/encyclopedia/retry-policies
    public static ActivityOptions ActivityOptions =>
        new() { StartToCloseTimeout = TimeSpan.FromSeconds(5) };

    /// <summary>Runs an Activity from a Workflow, with the options above.</summary>
    public static Task ExecuteActivity(Expression<Func<TransferActivities, Task>> call) =>
        Workflow.ExecuteActivityAsync(call, ActivityOptions);

    /// <summary>Runs an Activity that returns a value, with the options above.</summary>
    public static Task<T> ExecuteActivity<T>(
        Expression<Func<TransferActivities, Task<T>>> call) =>
        Workflow.ExecuteActivityAsync(call, ActivityOptions);
}
