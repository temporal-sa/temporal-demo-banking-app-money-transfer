package banking;

import banking.Transfers.BankConfirmation;
import banking.Transfers.BankRequest;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.activity.ActivityInterface;

@ActivityInterface
public interface TransferActivities {
    void validate(TransferInput input);

    BankConfirmation withdraw(BankRequest request);

    BankConfirmation deposit(BankRequest request);

    /** Reverses a withdrawal, given the bank's confirmation for it. */
    BankConfirmation undoWithdraw(BankConfirmation withdrawal);

    void sendNotification(TransferResult result);

    void registerApproval(TransferInput input);

    void removeApproval();
}
