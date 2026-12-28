using Temporalio.Workflows;
using static Banking.Transfer;

namespace Banking;

/// <summary>
/// Version 1 of the Bug in Workflow code, with the bug. Version 2,
/// <see cref="AccountTransferWorkflowRecoverableFailureFixed"/>, is the fix that
/// "Deploy code fix" runs. Both register under the same Workflow Type, each on
/// its own Worker.
/// </summary>
[Workflow(Transfer.BugWorkflowType)]
public class AccountTransferWorkflowRecoverableFailure
{
    // The bug. To fix it by hand instead, set this to false and restart the
    // Worker: the stuck transfer carries on from where it stopped.
    private static readonly bool SimulateBug = true;

    [WorkflowRun]
    public async Task<TransferResult> RunAsync(TransferInput input)
    {
        var key = Workflow.NewGuid().ToString(); // the bank's idempotency key

        await ExecuteActivity(a => a.ValidateAsync(input));
        var withdrawal = await ExecuteActivity(
            a => a.WithdrawAsync(BankRequest.From(input, key)));

        // An exception that isn't a Temporal failure fails the Workflow Task, not
        // the Workflow, so the transfer stays Running and Temporal retries the
        // task until the code is fixed.
        if (SimulateBug)
        {
            throw new InvalidOperationException("Simulated bug - fix me!");
        }

        var deposit = await ExecuteActivity(a => a.DepositAsync(BankRequest.To(input, key)));
        var result = new TransferResult(withdrawal.ConfirmationId, deposit.ConfirmationId);
        await ExecuteActivity(a => a.SendNotificationAsync(result));
        return result;
    }
}

/// <summary>
/// Version 2 of the Bug in Workflow code: the same Workflow with the bug
/// removed. "Deploy code fix" runs it in a new Worker on the stuck transfer's
/// Task Queue. The new Worker replays the transfer's history (validate,
/// withdraw), which matches this code, and carries on with the deposit.
/// </summary>
[Workflow(Transfer.BugWorkflowType)]
public class AccountTransferWorkflowRecoverableFailureFixed
{
    [WorkflowRun]
    public async Task<TransferResult> RunAsync(TransferInput input)
    {
        var key = Workflow.NewGuid().ToString(); // the bank's idempotency key

        await ExecuteActivity(a => a.ValidateAsync(input));
        var withdrawal = await ExecuteActivity(
            a => a.WithdrawAsync(BankRequest.From(input, key)));

        var deposit = await ExecuteActivity(a => a.DepositAsync(BankRequest.To(input, key)));
        var result = new TransferResult(withdrawal.ConfirmationId, deposit.ConfirmationId);
        await ExecuteActivity(a => a.SendNotificationAsync(result));
        return result;
    }
}
