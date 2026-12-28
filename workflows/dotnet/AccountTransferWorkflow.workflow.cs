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
    private const double ApprovalLimit = 1_000;
    private const int ApprovalSeconds = 30;
    private static readonly TimeSpan ApprovalWait = TimeSpan.FromSeconds(ApprovalSeconds);

    private static readonly SearchAttributeKey<string> Step = SearchAttributeKey.CreateKeyword("Step");

    // A bank employee's decision arrives as a Signal
    private bool decided;
    private bool approved;

    [WorkflowSignal("approveTransfer")]
    public async Task ApproveTransferAsync() => (decided, approved) = (true, true);

    [WorkflowSignal("denyTransfer")]
    public async Task DenyTransferAsync() => (decided, approved) = (true, false);

    [WorkflowRun]
    public async Task<TransferResult> RunAsync(TransferInput input)
    {
        var key = Workflow.NewGuid().ToString(); // the bank's idempotency key

        // Validate
        SetStep("Validate");
        await Run(a => a.ValidateAsync(input));

        // Large transfers wait for a bank employee's approval, before any money moves
        if (input.Amount > ApprovalLimit)
        {
            SetStep("Approval");
            await Run(a => a.RegisterApprovalAsync(input));
            if (!await Workflow.WaitConditionAsync(() => decided, ApprovalWait))
            {
                await Run(a => a.RemoveApprovalAsync());
                throw new ApplicationFailureException(
                    $"Approval not received within {ApprovalSeconds} seconds",
                    "ApprovalTimeout", nonRetryable: true);
            }
            if (!approved)
            {
                throw new ApplicationFailureException(
                    "Transfer denied by a bank employee",
                    "ApprovalDenied", nonRetryable: true);
            }
        }

        // Withdraw
        SetStep("Withdraw");
        var withdrawal = await Run(a => a.WithdrawAsync(BankRequest.From(input, key)));

        // Deposit, and undo the withdrawal if it fails for good
        SetStep("Deposit");
        BankConfirmation deposit;
        try
        {
            deposit = await Run(a => a.DepositAsync(BankRequest.To(input, key)));
        }
        catch (ActivityFailureException e) when (!TemporalException.IsCanceledException(e))
        {
            await Run(a => a.UndoWithdrawAsync(withdrawal));
            throw new ApplicationFailureException(
                Reason(e), "DepositFailed", nonRetryable: true);
        }

        // Send notification
        var result = new TransferResult(withdrawal.ConfirmationId, deposit.ConfirmationId);
        SetStep("Send notification");
        await Run(a => a.SendNotificationAsync(result));
        return result;
    }

    /// <summary>
    /// Records the step in the Step Search Attribute, so it can be filtered on
    /// in the Temporal UI.
    /// </summary>
    private static void SetStep(string step) => Workflow.UpsertTypedSearchAttributes(Step.ValueSet(step));

    /// <summary>The bank's message inside an Activity failure, without the wrapping around it.</summary>
    private static string Reason(ActivityFailureException e) =>
        e.InnerException is ApplicationFailureException cause ? cause.Message : e.Message;
}
