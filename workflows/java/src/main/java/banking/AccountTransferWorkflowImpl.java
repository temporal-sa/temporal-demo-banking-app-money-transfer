package banking;

import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.activity.ActivityOptions;
import io.temporal.common.SearchAttributeKey;
import io.temporal.failure.ActivityFailure;
import io.temporal.failure.ApplicationFailure;
import io.temporal.workflow.Workflow;
import java.time.Duration;

public class AccountTransferWorkflowImpl implements AccountTransferWorkflow {
    static final double APPROVAL_LIMIT = 1_000;
    static final int APPROVAL_SECONDS = 30;
    static final SearchAttributeKey<String> STEP = SearchAttributeKey.forKeyword("Step");

    // This demo uses Temporal's default Retry Policy. To adjust retries, set a RetryPolicy.
    // See https://docs.temporal.io/encyclopedia/retry-policies
    static final ActivityOptions ACTIVITY_OPTIONS = ActivityOptions.newBuilder()
            .setStartToCloseTimeout(Duration.ofSeconds(5))
            .build();

    private final TransferActivities activities =
            Workflow.newActivityStub(TransferActivities.class, ACTIVITY_OPTIONS);

    @Override
    public TransferResult transfer(TransferInput input) {
        String idempotencyKey = Workflow.randomUUID().toString();

        // Validate
        setStep("Validate");
        activities.validate(input);

        // Large transfers wait for a bank employee's approval, before any money moves
        if (input.amount() > APPROVAL_LIMIT) {
            setStep("Approval");
            activities.registerApproval(input);
            if (!Workflow.await(Duration.ofSeconds(APPROVAL_SECONDS), () -> approved != null)) {
                activities.removeApproval();
                throw ApplicationFailure.newNonRetryableFailure(
                        "Approval not received within " + APPROVAL_SECONDS + " seconds", "ApprovalTimeout");
            }
            if (!approved) {
                throw ApplicationFailure.newNonRetryableFailure(
                        "Transfer denied by a bank employee", "ApprovalDenied");
            }
        }

        // Withdraw
        setStep("Withdraw");
        BankConfirmation withdrawal = activities.withdraw(BankRequest.from(input, idempotencyKey));

        // Deposit, and undo the withdrawal if it fails for good
        setStep("Deposit");
        BankConfirmation deposit;
        try {
            deposit = activities.deposit(BankRequest.to(input, idempotencyKey));
        } catch (ActivityFailure e) {
            activities.undoWithdraw(withdrawal);
            String reason = e.getCause() instanceof ApplicationFailure cause
                    ? cause.getOriginalMessage()
                    : e.getMessage();
            throw ApplicationFailure.newNonRetryableFailure(reason, "DepositFailed");
        }

        // Send notification
        TransferResult result = new TransferResult(
                withdrawal.confirmationId(), deposit.confirmationId());
        setStep("Send notification");
        activities.sendNotification(result);

        return result;
    }

    // A bank employee's decision arrives as a Signal
    private Boolean approved = null; // null until a bank employee decides

    @Override
    public void approveTransfer() {
        approved = true;
    }

    @Override
    public void denyTransfer() {
        approved = false;
    }

    /** Records the step in the Step Search Attribute, so it can be filtered on in the Temporal UI. */
    private void setStep(String step) {
        Workflow.upsertTypedSearchAttributes(STEP.valueSet(step));
    }
}
