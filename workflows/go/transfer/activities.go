package transfer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

// eventMaxAttempts is the attempt count the browser shows next to a retrying
// step. Activities themselves have no attempt limit.
const eventMaxAttempts = 10

// Activities holds what the Activities need, injected when the Worker starts.
type Activities struct {
	Backend *BackendClient
	Bank    *BankClient
}

// Validate checks the transfer.
func (a *Activities) Validate(ctx context.Context, input TransferInput) error {
	id := workflowID(ctx)
	a.Backend.Emit(ctx, id, Event{Step: "validate", Status: "running"})
	if err := pause(ctx, time.Second); err != nil {
		return err
	}
	a.Backend.Emit(ctx, id, Event{
		Step: "validate", Status: "completed",
		Detail: fmt.Sprintf("Validated: %s -> %s", input.FromAccount, input.ToAccount),
	})
	return nil
}

// Withdraw takes the money out of the sending account.
func (a *Activities) Withdraw(ctx context.Context, request BankRequest) (BankConfirmation, error) {
	id, attempt := workflowID(ctx), attemptOf(ctx)
	a.Backend.Emit(ctx, id, Event{Step: "withdraw", Status: "running", Attempt: attempt, MaxAttempts: eventMaxAttempts})
	confirmationID, err := a.Bank.Withdraw(ctx, id, request, attempt)
	if err != nil {
		return BankConfirmation{}, a.failed(ctx, id, "withdraw", attempt, err)
	}
	a.Backend.Emit(ctx, id, Event{
		Step: "withdraw", Status: "completed",
		Detail: fmt.Sprintf("Withdrawn $%.2f (%s)", request.Amount, confirmationID),
	})
	return BankConfirmation{ConfirmationID: confirmationID}, nil
}

// Deposit puts the money in the receiving account.
func (a *Activities) Deposit(ctx context.Context, request BankRequest) (BankConfirmation, error) {
	id, attempt := workflowID(ctx), attemptOf(ctx)
	a.Backend.Emit(ctx, id, Event{Step: "deposit", Status: "running", Attempt: attempt, MaxAttempts: eventMaxAttempts})
	confirmationID, err := a.Bank.Deposit(ctx, id, request, attempt)
	if err != nil {
		return BankConfirmation{}, a.failed(ctx, id, "deposit", attempt, err)
	}
	a.Backend.Emit(ctx, id, Event{
		Step: "deposit", Status: "completed",
		Detail: fmt.Sprintf("Deposited $%.2f (%s)", request.Amount, confirmationID),
	})
	return BankConfirmation{ConfirmationID: confirmationID}, nil
}

// UndoWithdraw reverses a withdrawal, given the bank's confirmation for it.
func (a *Activities) UndoWithdraw(ctx context.Context, withdrawal BankConfirmation) (BankConfirmation, error) {
	id, attempt := workflowID(ctx), attemptOf(ctx)
	a.Backend.Emit(ctx, id, Event{Step: "undo_withdraw", Status: "running"})
	confirmationID, err := a.Bank.UndoWithdraw(ctx, id, withdrawal.ConfirmationID, attempt)
	if err != nil {
		return BankConfirmation{}, a.failed(ctx, id, "undo_withdraw", attempt, err)
	}
	a.Backend.Emit(ctx, id, Event{
		Step: "undo_withdraw", Status: "completed",
		Detail: fmt.Sprintf("Withdrawal %s reversed (%s)", withdrawal.ConfirmationID, confirmationID),
	})
	return BankConfirmation{ConfirmationID: confirmationID}, nil
}

// SendNotification tells the customer the transfer finished.
func (a *Activities) SendNotification(ctx context.Context, result TransferResult) error {
	if err := pause(ctx, time.Second); err != nil {
		return err
	}
	a.Backend.Emit(ctx, workflowID(ctx), Event{
		Step: "send_notification_success", Status: "completed",
		Detail: "Customer notified: Transfer completed successfully! Confirmation " + result.DepositID,
	})
	return nil
}

// RegisterApproval puts the transfer on the Bank Operations tab.
func (a *Activities) RegisterApproval(ctx context.Context, input TransferInput) error {
	id := workflowID(ctx)
	a.Backend.Emit(ctx, id, Event{Step: "approval_wait", Status: "running", Detail: "Awaiting bank employee approval..."})
	a.Backend.RegisterApproval(ctx, id, input)
	return nil
}

// RemoveApproval takes the transfer off the Bank Operations tab after a timeout.
func (a *Activities) RemoveApproval(ctx context.Context) error {
	id := workflowID(ctx)
	a.Backend.RemoveApproval(ctx, id)
	a.Backend.Emit(ctx, id, Event{
		Step: "approval_wait", Status: "failed", Detail: "Approval timed out — transfer denied automatically",
	})
	return nil
}

func workflowID(ctx context.Context) string {
	return activity.GetInfo(ctx).WorkflowExecution.ID
}

func attemptOf(ctx context.Context) int {
	return int(activity.GetInfo(ctx).Attempt)
}

// failed reports the bank's refusal to the browser and turns it into an
// Activity failure. Temporal retries a 5xx, such as an outage, and doesn't
// retry a 4xx, such as an invalid account, so the Workflow can undo what's
// done.
func (a *Activities) failed(ctx context.Context, id, step string, attempt int, err error) error {
	var bankErr *BankError
	if errors.As(err, &bankErr) && !bankErr.Retryable() {
		a.Backend.Emit(ctx, id, Event{Step: step, Status: "failed", Error: bankErr.Message})
		return temporal.NewNonRetryableApplicationError(bankErr.Message, "BankRejected", nil)
	}
	message := err.Error()
	a.Backend.Emit(ctx, id, Event{Step: step, Status: "retrying", Attempt: attempt, MaxAttempts: eventMaxAttempts, Error: message})
	return temporal.NewApplicationError(message, "BankUnavailable")
}

// pause stands in for work that takes a while, and stops early if the
// Activity is cancelled.
func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
