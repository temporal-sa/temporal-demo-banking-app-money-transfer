using Temporalio.Activities;
using Temporalio.Exceptions;

namespace Banking;

/// <summary>
/// The money transfer Activities. They call the bank, and report each step to
/// the app's server so the browser can show it. The API and bank clients are
/// injected when the Worker starts.
/// </summary>
public class TransferActivities(BackendClient backend, BankClient bank)
{
    /// <summary>
    /// The attempt count the browser shows next to a retrying step. Activities
    /// themselves have no attempt limit.
    /// </summary>
    private const int EventMaxAttempts = 10;

    private static ActivityExecutionContext Context => ActivityExecutionContext.Current;

    /// <summary>Stops the call if the Activity is cancelled or the Worker shuts down.</summary>
    private static CancellationToken Token => Context.CancellationToken;

    private static int Attempt => Context.Info.Attempt;

    /// <summary>The transfer's Workflow ID, which every callback to the API carries.</summary>
    private static string WorkflowId =>
        Context.Info.WorkflowId is { Length: > 0 } id
            ? id
            : throw new ApplicationFailureException(
                "These Activities run only from a transfer Workflow", nonRetryable: true);

    /// <summary>Checks the transfer.</summary>
    [Activity]
    public async Task ValidateAsync(TransferInput input)
    {
        var id = WorkflowId;
        await backend.EmitAsync(id, new("validate", "running"), Token);
        await Task.Delay(TimeSpan.FromSeconds(1), Token);
        await backend.EmitAsync(id, new("validate", "completed")
        {
            Detail = $"Validated: {input.FromAccount} -> {input.ToAccount}",
        }, Token);
    }

    /// <summary>Takes the money out of the sending account.</summary>
    [Activity]
    public async Task<BankConfirmation> WithdrawAsync(BankRequest request)
    {
        var (id, attempt) = (WorkflowId, Attempt);
        await backend.EmitAsync(id, new("withdraw", "running") { Attempt = attempt, MaxAttempts = EventMaxAttempts }, Token);
        string confirmationId;
        try
        {
            confirmationId = await bank.WithdrawAsync(id, request, attempt, Token);
        }
        catch (BankException e)
        {
            throw await FailedAsync(id, "withdraw", attempt, e);
        }
        await backend.EmitAsync(id, new("withdraw", "completed")
        {
            Detail = $"Withdrawn ${request.Amount:F2} ({confirmationId})",
        }, Token);
        return new(confirmationId);
    }

    /// <summary>Puts the money in the receiving account.</summary>
    [Activity]
    public async Task<BankConfirmation> DepositAsync(BankRequest request)
    {
        var (id, attempt) = (WorkflowId, Attempt);
        await backend.EmitAsync(id, new("deposit", "running") { Attempt = attempt, MaxAttempts = EventMaxAttempts }, Token);
        string confirmationId;
        try
        {
            confirmationId = await bank.DepositAsync(id, request, attempt, Token);
        }
        catch (BankException e)
        {
            throw await FailedAsync(id, "deposit", attempt, e);
        }
        await backend.EmitAsync(id, new("deposit", "completed")
        {
            Detail = $"Deposited ${request.Amount:F2} ({confirmationId})",
        }, Token);
        return new(confirmationId);
    }

    /// <summary>Reverses a withdrawal, given the bank's confirmation for it.</summary>
    [Activity]
    public async Task<BankConfirmation> UndoWithdrawAsync(BankConfirmation withdrawal)
    {
        var (id, attempt) = (WorkflowId, Attempt);
        await backend.EmitAsync(id, new("undo_withdraw", "running"), Token);
        string confirmationId;
        try
        {
            confirmationId = await bank.UndoWithdrawAsync(id, withdrawal.ConfirmationId, attempt, Token);
        }
        catch (BankException e)
        {
            throw await FailedAsync(id, "undo_withdraw", attempt, e);
        }
        await backend.EmitAsync(id, new("undo_withdraw", "completed")
        {
            Detail = $"Withdrawal {withdrawal.ConfirmationId} reversed ({confirmationId})",
        }, Token);
        return new(confirmationId);
    }

    /// <summary>Tells the customer the transfer finished.</summary>
    [Activity]
    public async Task SendNotificationAsync(TransferResult result)
    {
        var id = WorkflowId;
        await Task.Delay(TimeSpan.FromSeconds(1), Token);
        await backend.EmitAsync(id, new("send_notification_success", "completed")
        {
            Detail = $"Customer notified: Transfer completed successfully! Confirmation {result.DepositId}",
        }, Token);
    }

    /// <summary>Puts the transfer on the Bank Operations tab.</summary>
    [Activity]
    public async Task RegisterApprovalAsync(TransferInput input)
    {
        var id = WorkflowId;
        await backend.EmitAsync(id, new("approval_wait", "running")
        {
            Detail = "Awaiting bank employee approval...",
        }, Token);
        await backend.RegisterApprovalAsync(id, input, Token);
    }

    /// <summary>Takes the transfer off the Bank Operations tab after a timeout.</summary>
    [Activity]
    public async Task RemoveApprovalAsync()
    {
        var id = WorkflowId;
        await backend.RemoveApprovalAsync(id, Token);
        await backend.EmitAsync(id, new("approval_wait", "failed")
        {
            Detail = "Approval timed out — transfer denied automatically",
        }, Token);
    }

    /// <summary>
    /// Reports the bank's refusal to the browser and turns it into an Activity
    /// failure. Temporal retries a 5xx, such as an outage, and doesn't retry a
    /// 4xx, such as an invalid account, so the Workflow can undo what's done.
    /// </summary>
    private async Task<ApplicationFailureException> FailedAsync(string id, string step, int attempt, BankException e)
    {
        if (!e.Retryable)
        {
            await backend.EmitAsync(id, new(step, "failed") { Error = e.Message }, Token);
            return new(e.Message, "BankRejected", nonRetryable: true);
        }
        await backend.EmitAsync(id, new(step, "retrying")
        {
            Attempt = attempt,
            MaxAttempts = EventMaxAttempts,
            Error = e.Message,
        }, Token);
        return new(e.Message, "BankUnavailable");
    }
}
