/** What the app sends to start a transfer. Field names match the API's JSON. */
export interface TransferInput {
  amount: number;
  fromAccount: string;
  toAccount: string;
}

/** A withdraw or deposit at the bank. The idempotency key lets the bank spot a retried call. */
export interface BankRequest {
  account: string;
  amount: number;
  idempotencyKey: string;
}

export const BankRequest = {
  /** The withdrawal from the sender's account. */
  from: (input: TransferInput, idempotencyKey: string): BankRequest => ({
    account: input.fromAccount,
    amount: input.amount,
    idempotencyKey,
  }),
  /** The deposit into the receiver's account. */
  to: (input: TransferInput, idempotencyKey: string): BankRequest => ({
    account: input.toAccount,
    amount: input.amount,
    idempotencyKey,
  }),
};

/** The bank's record of a withdraw, deposit or undo. */
export interface BankConfirmation {
  confirmationId: string;
}

/** What a finished transfer returns: the bank's confirmation for each side. */
export interface TransferResult {
  withdrawalId: string;
  depositId: string;
}
