using Temporalio.Common;
using Temporalio.Exceptions;
using Temporalio.Workflows;
using static Banking.Transfer;

namespace Banking;

/// <summary>
/// Moves money from one account to another. Every scenario but Bug in Workflow
/// runs it: the bank decides whether a step fails.
/// </summary>
[Workflow]
public class AccountTransferWorkflow
{
    // This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
    // Settings: approval limit
    private const double ApprovalLimit = 1_000;
    private const int ApprovalSeconds = 30;
    private static readonly TimeSpan ApprovalWait = TimeSpan.FromSeconds(ApprovalSeconds);

    private static readonly SearchAttributeKey<string> Step = SearchAttributeKey.CreateKeyword("Step");

    [WorkflowRun]
    public async Task<TransferResult> RunAsync(TransferInput input)
    {
        var key = Workflow.NewGuid().ToString(); // the bank's idempotency key

        // Validate
        SetStep("Validate"); // Sets the Step Search Attribute for Temporal Advanced Visibility
        await ExecuteActivity(a => a.ValidateAsync(input));

        // Large transfers wait for a bank employee's approval, before any money moves
        if (input.Amount > ApprovalLimit)
        {
            SetStep("Approval");
            await ExecuteActivity(a => a.RegisterApprovalAsync(input));
            if (!await Workflow.WaitConditionAsync(() => decided, ApprovalWait))
            {
                await ExecuteActivity(a => a.RemoveApprovalAsync());
                throw new ApplicationFailureException(
                    $"Approval not received within {ApprovalSeconds} seconds", "ApprovalTimeout", nonRetryable: true);
            }
            if (!approved)
            {
                throw new ApplicationFailureException(
                    "Transfer denied by a bank employee", "ApprovalDenied", nonRetryable: true);
            }
        }

        // Withdraw
        SetStep("Withdraw");
        var withdrawal = await ExecuteActivity(a => a.WithdrawAsync(BankRequest.From(input, key)));

        // Deposit, and undo the withdrawal if it fails for good
        SetStep("Deposit");
        BankConfirmation deposit;
        try
        {
            deposit = await ExecuteActivity(a => a.DepositAsync(BankRequest.To(input, key)));
        }
        catch (ActivityFailureException e) when (!TemporalException.IsCanceledException(e))
        {
            await ExecuteActivity(a => a.UndoWithdrawAsync(withdrawal));
            throw new ApplicationFailureException(Reason(e), "DepositFailed", nonRetryable: true);
        }

        // Send notification
        var result = new TransferResult(withdrawal.ConfirmationId, deposit.ConfirmationId);
        SetStep("Send notification");
        await ExecuteActivity(a => a.SendNotificationAsync(result));
        return result;
    }

    // A bank employee's decision arrives as a Signal. Helpers, including SetStep, are below.
    private bool decided;
    private bool approved;

    [WorkflowSignal("approveTransfer")]
    public async Task ApproveTransferAsync() => (decided, approved) = (true, true);

    [WorkflowSignal("denyTransfer")]
    public async Task DenyTransferAsync() => (decided, approved) = (true, false);

    /// <summary>
    /// Records the step in the Step Search Attribute, so it can be filtered on
    /// in the Temporal UI.
    /// </summary>
    private static void SetStep(string step) => Workflow.UpsertTypedSearchAttributes(Step.ValueSet(step));

    /// <summary>The bank's message inside an Activity failure, without the wrapping around it.</summary>
    private static string Reason(ActivityFailureException e) =>
        e.InnerException is ApplicationFailureException cause ? cause.Message : e.Message;
}
