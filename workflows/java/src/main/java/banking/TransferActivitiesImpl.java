package banking;

import banking.BackendClient.Event;
import banking.BankClient.BankException;
import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.activity.Activity;
import io.temporal.failure.ApplicationFailure;

public class TransferActivitiesImpl implements TransferActivities {
    private static final int EVENT_MAX_ATTEMPTS = 10;

    private final BackendClient backend;
    private final BankClient bank;

    public TransferActivitiesImpl(BackendClient backend, BankClient bank) {
        this.backend = backend;
        this.bank = bank;
    }

    @Override
    public void validate(TransferInput input) {
        String id = workflowId();
        backend.emit(id, Event.of("validate", "running"));
        pause(1000);
        backend.emit(id, Event.of("validate", "completed")
                .detail("Validated: " + input.fromAccount() + " -> " + input.toAccount()));
    }

    @Override
    public BankConfirmation withdraw(BankRequest request) {
        String id = workflowId();
        int attempt = attempt();
        backend.emit(id, Event.of("withdraw", "running").attempt(attempt, EVENT_MAX_ATTEMPTS));
        String confirmationId;
        try {
            confirmationId = bank.withdraw(id, request, attempt);
        } catch (BankException e) {
            throw failed(id, "withdraw", attempt, e);
        }
        backend.emit(id, Event.of("withdraw", "completed")
                .detail(String.format("Withdrawn $%.2f (%s)", request.amount(), confirmationId)));
        return new BankConfirmation(confirmationId);
    }

    @Override
    public BankConfirmation deposit(BankRequest request) {
        String id = workflowId();
        int attempt = attempt();
        backend.emit(id, Event.of("deposit", "running").attempt(attempt, EVENT_MAX_ATTEMPTS));
        String confirmationId;
        try {
            confirmationId = bank.deposit(id, request, attempt);
        } catch (BankException e) {
            throw failed(id, "deposit", attempt, e);
        }
        backend.emit(id, Event.of("deposit", "completed")
                .detail(String.format("Deposited $%.2f (%s)", request.amount(), confirmationId)));
        return new BankConfirmation(confirmationId);
    }

    @Override
    public BankConfirmation undoWithdraw(BankConfirmation withdrawal) {
        String id = workflowId();
        int attempt = attempt();
        backend.emit(id, Event.of("undo_withdraw", "running"));
        String confirmationId;
        try {
            confirmationId = bank.undoWithdraw(id, withdrawal.confirmationId(), attempt);
        } catch (BankException e) {
            throw failed(id, "undo_withdraw", attempt, e);
        }
        backend.emit(id, Event.of("undo_withdraw", "completed")
                .detail("Withdrawal " + withdrawal.confirmationId() + " reversed (" + confirmationId + ")"));
        return new BankConfirmation(confirmationId);
    }

    @Override
    public void sendNotification(TransferResult result) {
        pause(1000);
        backend.emit(workflowId(), Event.of("send_notification_success", "completed")
                .detail("Customer notified: Transfer completed successfully! Confirmation " + result.depositId()));
    }

    @Override
    public void registerApproval(TransferInput input) {
        String id = workflowId();
        backend.emit(id, Event.of("approval_wait", "running").detail("Awaiting bank employee approval..."));
        backend.registerApproval(id, input);
    }

    @Override
    public void removeApproval() {
        String id = workflowId();
        backend.removeApproval(id);
        backend.emit(id, Event.of("approval_wait", "failed")
                .detail("Approval timed out — transfer denied automatically"));
    }

    private static String workflowId() {
        return Activity.getExecutionContext().getInfo().getWorkflowId();
    }

    private static int attempt() {
        return Activity.getExecutionContext().getInfo().getAttempt();
    }

    /**
     * Reports the bank's refusal to the browser and turns it into an Activity failure.
     * Temporal retries a 5xx, such as an outage, and doesn't retry a 4xx, such as an
     * invalid account, so the Workflow can undo what's done.
     */
    private ApplicationFailure failed(String id, String step, int attempt, BankException e) {
        if (e.isRetryable()) {
            backend.emit(id, Event.of(step, "retrying").attempt(attempt, EVENT_MAX_ATTEMPTS).error(e.getMessage()));
            return ApplicationFailure.newFailure(e.getMessage(), "BankUnavailable");
        }
        backend.emit(id, Event.of(step, "failed").error(e.getMessage()));
        return ApplicationFailure.newNonRetryableFailure(e.getMessage(), "BankRejected");
    }

    private static void pause(long ms) {
        try {
            Thread.sleep(ms);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw Activity.wrap(e);
        }
    }
}
