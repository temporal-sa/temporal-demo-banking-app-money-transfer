package transfer

// TransferInput is what the app sends to start a transfer. Field names match
// the API's JSON.
type TransferInput struct {
	Amount      float64 `json:"amount"`
	FromAccount string  `json:"fromAccount"`
	ToAccount   string  `json:"toAccount"`
}

// BankRequest is a withdraw or deposit at the bank. The idempotency key lets
// the bank spot a retried call.
type BankRequest struct {
	Account        string  `json:"account"`
	Amount         float64 `json:"amount"`
	IdempotencyKey string  `json:"idempotencyKey"`
}

// BankConfirmation is the bank's record of a withdraw, deposit or undo.
type BankConfirmation struct {
	ConfirmationID string `json:"confirmationId"`
}

// TransferResult is what a finished transfer returns: the bank's confirmation
// for each side.
type TransferResult struct {
	WithdrawalID string `json:"withdrawalId"`
	DepositID    string `json:"depositId"`
}
