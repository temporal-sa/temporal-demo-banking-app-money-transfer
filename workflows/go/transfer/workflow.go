// Package transfer holds the money transfer Workflows, their Activities, the
// Bug in Workflow Workers and the payload codec.
package transfer

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const (
	// TaskQueue is used when TEMPORAL_TASK_QUEUE is not set.
	TaskQueue = "MoneyTransfer"

	approvalLimit   = 1_000
	approvalSeconds = 30
)

// This demo uses Temporal's default Retry Policy. To adjust retries, set a RetryPolicy.
// See https://docs.temporal.io/encyclopedia/retry-policies
var activityOptions = workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second}

var stepAttribute = temporal.NewSearchAttributeKeyKeyword("Step")

// AccountTransferWorkflow moves money from one account to another. Every
// scenario but Bug in Workflow runs it: the bank decides whether a step fails.
func AccountTransferWorkflow(
	ctx workflow.Context, input TransferInput,
) (TransferResult, error) {
	ctx = workflow.WithActivityOptions(ctx, activityOptions)
	var a *Activities

	// A bank employee's decision arrives as a Signal
	var decided, approved bool
	onDecision := func(signal string, approve bool) {
		workflow.Go(ctx, func(ctx workflow.Context) {
			decisions := workflow.GetSignalChannel(ctx, signal)
			for decisions.Receive(ctx, nil) {
				decided, approved = true, approve
			}
		})
	}
	onDecision("approveTransfer", true)
	onDecision("denyTransfer", false)

	idempotencyKey, err := newIdempotencyKey(ctx)
	if err != nil {
		return TransferResult{}, err
	}

	// Validate
	if err := setStep(ctx, "Validate"); err != nil {
		return TransferResult{}, err
	}
	if err := workflow.ExecuteActivity(ctx, a.Validate, input).Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}

	// Large transfers wait for a bank employee's approval, before any money moves
	if input.Amount > approvalLimit {
		if err := setStep(ctx, "Approval"); err != nil {
			return TransferResult{}, err
		}
		registered := workflow.ExecuteActivity(ctx, a.RegisterApproval, input)
		if err := registered.Get(ctx, nil); err != nil {
			return TransferResult{}, err
		}
		ok, err := workflow.AwaitWithTimeout(ctx, approvalSeconds*time.Second,
			func() bool { return decided })
		if err != nil {
			return TransferResult{}, err
		}
		if !ok {
			if err := workflow.ExecuteActivity(ctx, a.RemoveApproval).Get(ctx, nil); err != nil {
				return TransferResult{}, err
			}
			return TransferResult{}, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("Approval not received within %d seconds", approvalSeconds),
				"ApprovalTimeout", nil)
		}
		if !approved {
			return TransferResult{}, temporal.NewNonRetryableApplicationError(
				"Transfer denied by a bank employee", "ApprovalDenied", nil)
		}
	}

	// Withdraw
	if err := setStep(ctx, "Withdraw"); err != nil {
		return TransferResult{}, err
	}
	var withdrawal BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Withdraw,
		withdrawRequest(input, idempotencyKey),
	).Get(ctx, &withdrawal); err != nil {
		return TransferResult{}, err
	}

	// Deposit, and undo the withdrawal if it fails for good
	if err := setStep(ctx, "Deposit"); err != nil {
		return TransferResult{}, err
	}
	var deposit BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Deposit,
		depositRequest(input, idempotencyKey),
	).Get(ctx, &deposit); err != nil {
		undo := workflow.ExecuteActivity(ctx, a.UndoWithdraw, withdrawal)
		if err := undo.Get(ctx, nil); err != nil {
			return TransferResult{}, err
		}
		return TransferResult{}, temporal.NewNonRetryableApplicationError(
			reason(err), "DepositFailed", nil)
	}

	// Send notification
	result := TransferResult{
		WithdrawalID: withdrawal.ConfirmationID,
		DepositID:    deposit.ConfirmationID,
	}
	if err := setStep(ctx, "Send notification"); err != nil {
		return TransferResult{}, err
	}
	notification := workflow.ExecuteActivity(ctx, a.SendNotification, result)
	if err := notification.Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

// withdrawRequest is the bank request that takes the money from the sender.
func withdrawRequest(input TransferInput, idempotencyKey string) BankRequest {
	return BankRequest{Account: input.FromAccount, Amount: input.Amount, IdempotencyKey: idempotencyKey}
}

// depositRequest is the bank request that pays the money to the recipient.
func depositRequest(input TransferInput, idempotencyKey string) BankRequest {
	return BankRequest{Account: input.ToAccount, Amount: input.Amount, IdempotencyKey: idempotencyKey}
}

// setStep records the step in the Step Search Attribute, so it can be
// filtered on in the Temporal UI.
func setStep(ctx workflow.Context, step string) error {
	return workflow.UpsertTypedSearchAttributes(ctx, stepAttribute.ValueSet(step))
}

// newIdempotencyKey returns a random key that stays the same when the
// Workflow replays. The bank uses it to spot a retried withdraw or deposit.
func newIdempotencyKey(ctx workflow.Context) (string, error) {
	key, err := uuid.NewRandomFromReader(workflow.GetRandomStream(ctx, "idempotency-key"))
	if err != nil {
		return "", err
	}
	return key.String(), nil
}

// reason is the bank's message inside an Activity failure, without the
// "activity error" wrapping around it.
func reason(err error) string {
	var cause *temporal.ApplicationError
	if errors.As(err, &cause) {
		return cause.Message()
	}
	return err.Error()
}
