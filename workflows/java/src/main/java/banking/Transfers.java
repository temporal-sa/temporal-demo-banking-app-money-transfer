package banking;

/** The data a transfer passes around. Field names match the API's JSON. */
public final class Transfers {
    private Transfers() {}

    /** What the app sends to start a transfer. */
    public record TransferInput(double amount, String fromAccount, String toAccount) {}

    /** A withdraw or deposit at the bank. The idempotency key lets the bank spot a retried call. */
    public record BankRequest(String account, double amount, String idempotencyKey) {
        /** A request against the transfer's sending account. */
        public static BankRequest from(TransferInput transfer, String idempotencyKey) {
            return new BankRequest(transfer.fromAccount(), transfer.amount(), idempotencyKey);
        }

        /** A request against the transfer's receiving account. */
        public static BankRequest to(TransferInput transfer, String idempotencyKey) {
            return new BankRequest(transfer.toAccount(), transfer.amount(), idempotencyKey);
        }
    }

    /** The bank's record of a withdraw, deposit or undo. */
    public record BankConfirmation(String confirmationId) {}

    /** What a finished transfer returns: the bank's confirmation for each side. */
    public record TransferResult(String withdrawalId, String depositId) {}
}
