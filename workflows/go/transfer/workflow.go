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

// This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
// Settings: approval limit and Activity timeout
const (
	approvalLimit   = 1_000
	approvalSeconds = 30
)

var stepAttribute = temporal.NewSearchAttributeKeyKeyword("Step")

var activityOptions = workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second}

// AccountTransferWorkflow moves money from one account to another. Every
// scenario but Bug in Workflow runs it: the bank decides whether a step fails.
func AccountTransferWorkflow(ctx workflow.Context, input TransferInput) (TransferResult, error) {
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

	idempotencyKey := newIdempotencyKey(ctx)

	// Validate
	setStep(ctx, "Validate") // Sets the Step Search Attribute for Temporal Advanced Visibility
	if err := workflow.ExecuteActivity(ctx, a.Validate, input).Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}

	// Large transfers wait for a bank employee's approval, before any money moves
	if input.Amount > approvalLimit {
		setStep(ctx, "Approval")
		if err := workflow.ExecuteActivity(ctx, a.RegisterApproval, input).Get(ctx, nil); err != nil {
			return TransferResult{}, err
		}
		ok, err := workflow.AwaitWithTimeout(ctx, approvalSeconds*time.Second, func() bool { return decided })
		if err != nil {
			return TransferResult{}, err
		}
		if !ok {
			if err := workflow.ExecuteActivity(ctx, a.RemoveApproval).Get(ctx, nil); err != nil {
				return TransferResult{}, err
			}
			message := fmt.Sprintf("Approval not received within %d seconds", approvalSeconds)
			return TransferResult{}, temporal.NewNonRetryableApplicationError(message, "ApprovalTimeout", nil)
		}
		if !approved {
			message := "Transfer denied by a bank employee"
			return TransferResult{}, temporal.NewNonRetryableApplicationError(message, "ApprovalDenied", nil)
		}
	}

	// Withdraw
	setStep(ctx, "Withdraw")
	request := withdrawRequest(input, idempotencyKey)
	var withdrawal BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Withdraw, request).Get(ctx, &withdrawal); err != nil {
		return TransferResult{}, err
	}

	// Deposit, and undo the withdrawal if it fails for good
	setStep(ctx, "Deposit")
	request = depositRequest(input, idempotencyKey)
	var deposit BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Deposit, request).Get(ctx, &deposit); err != nil {
		if err := workflow.ExecuteActivity(ctx, a.UndoWithdraw, withdrawal).Get(ctx, nil); err != nil {
			return TransferResult{}, err
		}
		return TransferResult{}, temporal.NewNonRetryableApplicationError(reason(err), "DepositFailed", nil)
	}

	// Send notification
	result := TransferResult{WithdrawalID: withdrawal.ConfirmationID, DepositID: deposit.ConfirmationID}
	setStep(ctx, "Send notification")
	if err := workflow.ExecuteActivity(ctx, a.SendNotification, result).Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

// Helpers, including setStep

// withdrawRequest is the bank request that takes the money from the sender.
func withdrawRequest(input TransferInput, idempotencyKey string) BankRequest {
	return BankRequest{Account: input.FromAccount, Amount: input.Amount, IdempotencyKey: idempotencyKey}
}

// depositRequest is the bank request that pays the money to the recipient.
func depositRequest(input TransferInput, idempotencyKey string) BankRequest {
	return BankRequest{Account: input.ToAccount, Amount: input.Amount, IdempotencyKey: idempotencyKey}
}

// setStep records the step in the Step Search Attribute, so it can be
// filtered on in the Temporal UI. A failure here only affects the UI, so it is logged.
func setStep(ctx workflow.Context, step string) {
	if err := workflow.UpsertTypedSearchAttributes(ctx, stepAttribute.ValueSet(step)); err != nil {
		workflow.GetLogger(ctx).Warn("Could not record the step", "step", step, "error", err)
	}
}

// newIdempotencyKey returns a random key that stays the same when the
// Workflow replays. The bank uses it to spot a retried withdraw or deposit.
func newIdempotencyKey(ctx workflow.Context) string {
	return uuid.Must(uuid.NewRandomFromReader(workflow.GetRandomStream(ctx, "idempotency-key"))).String()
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
