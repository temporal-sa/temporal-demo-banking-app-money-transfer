package banking;

import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.workflow.Workflow;

/**
 * Version 2 of the Bug in Workflow code: the same Workflow with the bug removed. "Deploy code fix"
 * runs this in a new Worker on the stuck transfer's Task Queue. The new Worker replays the
 * transfer's history (validate, withdraw), which matches this code, and carries on with the deposit.
 */
public class AccountTransferWorkflowRecoverableFailureFixedImpl implements AccountTransferWorkflowRecoverableFailure {
    private final TransferActivities activities =
            Workflow.newActivityStub(TransferActivities.class, AccountTransferWorkflowImpl.ACTIVITY_OPTIONS);

    @Override
    public TransferResult transfer(TransferInput input) {
        String idempotencyKey = Workflow.randomUUID().toString();

        activities.validate(input);
        BankConfirmation withdrawal = activities.withdraw(BankRequest.from(input, idempotencyKey));

        BankConfirmation deposit = activities.deposit(BankRequest.to(input, idempotencyKey));
        TransferResult result = TransferResult.of(withdrawal, deposit);
        activities.sendNotification(result);
        return result;
    }
}
