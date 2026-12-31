package banking;

import static banking.Transfers.reason;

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
    // This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
    // Settings: approval limit and Activity timeout
    static final double APPROVAL_LIMIT = 1_000;
    static final int APPROVAL_SECONDS = 30;
    static final SearchAttributeKey<String> STEP = SearchAttributeKey.forKeyword("Step");

    static final ActivityOptions ACTIVITY_OPTIONS = ActivityOptions.newBuilder()
            .setStartToCloseTimeout(Duration.ofSeconds(5))
            .build();

    private final TransferActivities activities = Workflow.newActivityStub(TransferActivities.class, ACTIVITY_OPTIONS);

    @Override
    public TransferResult transfer(TransferInput input) {
        String idempotencyKey = Workflow.randomUUID().toString();

        // Validate
        setStep("Validate"); // Sets the Step Search Attribute for Temporal Advanced Visibility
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
                throw ApplicationFailure.newNonRetryableFailure("Transfer denied by a bank employee", "ApprovalDenied");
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
            throw ApplicationFailure.newNonRetryableFailure(reason(e), "DepositFailed");
        }

        // Send notification
        TransferResult result = TransferResult.of(withdrawal, deposit);
        setStep("Send notification");
        activities.sendNotification(result);
        return result;
    }

    // A bank employee's decision arrives as a Signal. Helpers, including setStep, are below.
    private Boolean approved = null; // null until a bank employee decides

    @Override
    public void approveTransfer() {
        approved = true;
    }

    @Override
    public void denyTransfer() {
        approved = false;
    }

    private void setStep(String step) {
        Workflow.upsertTypedSearchAttributes(STEP.valueSet(step));
    }
}
