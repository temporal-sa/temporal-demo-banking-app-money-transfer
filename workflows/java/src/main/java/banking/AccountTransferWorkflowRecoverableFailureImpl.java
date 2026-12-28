package banking;

import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.workflow.Workflow;

/**
 * Version 1 of the Bug in Workflow code, with the bug. Version 2,
 * AccountTransferWorkflowRecoverableFailureFixedImpl, is the fix that "Deploy code fix" runs.
 */
public class AccountTransferWorkflowRecoverableFailureImpl
        implements AccountTransferWorkflowRecoverableFailure {
    // The bug. To fix it by hand instead, set this to false and restart the Worker:
    // the stuck transfer carries on from where it stopped.
    private static final boolean SIMULATE_BUG = true;

    private final TransferActivities activities =
            Workflow.newActivityStub(TransferActivities.class, AccountTransferWorkflowImpl.ACTIVITY_OPTIONS);

    @Override
    public TransferResult transfer(TransferInput input) {
        String idempotencyKey = Workflow.randomUUID().toString();

        activities.validate(input);
        BankConfirmation withdrawal = activities.withdraw(BankRequest.from(input, idempotencyKey));

        // A plain exception fails the Workflow Task, not the Workflow, so the
        // transfer stays Running and Temporal retries the task until the code is fixed.
        if (SIMULATE_BUG) {
            throw new IllegalStateException("Simulated bug - fix me!");
        }

        BankConfirmation deposit = activities.deposit(BankRequest.to(input, idempotencyKey));
        TransferResult result = new TransferResult(
                withdrawal.confirmationId(), deposit.confirmationId());
        activities.sendNotification(result);
        return result;
    }
}
