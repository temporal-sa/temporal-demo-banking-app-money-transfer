package transfer

import (
	"go.temporal.io/sdk/workflow"
)

// BugWorkflowType is the Workflow Type of the Bug in Workflow scenario. Both
// versions below register under it.
const BugWorkflowType = "AccountTransferWorkflowRecoverableFailure"

// simulateBug is the bug. To fix it by hand instead, set this to false and
// restart the Worker: the stuck transfer carries on from where it stopped.
const simulateBug = true

// AccountTransferWorkflowRecoverableFailure is version 1 of the Bug in
// Workflow code, with the bug. Version 2,
// AccountTransferWorkflowRecoverableFailureFixed, is the fix that "Deploy
// code fix" runs.
func AccountTransferWorkflowRecoverableFailure(
	ctx workflow.Context, input TransferInput,
) (TransferResult, error) {
	ctx = workflow.WithActivityOptions(ctx, activityOptions)
	var a *Activities

	idempotencyKey, err := newIdempotencyKey(ctx)
	if err != nil {
		return TransferResult{}, err
	}

	if err := workflow.ExecuteActivity(ctx, a.Validate, input).Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	var withdrawal BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Withdraw,
		withdrawRequest(input, idempotencyKey),
	).Get(ctx, &withdrawal); err != nil {
		return TransferResult{}, err
	}

	// A panic fails the Workflow Task, not the Workflow, so the transfer stays
	// Running and Temporal retries the task until the code is fixed.
	if simulateBug {
		panic("Simulated bug - fix me!")
	}

	var deposit BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Deposit,
		depositRequest(input, idempotencyKey),
	).Get(ctx, &deposit); err != nil {
		return TransferResult{}, err
	}
	result := TransferResult{
		WithdrawalID: withdrawal.ConfirmationID,
		DepositID:    deposit.ConfirmationID,
	}
	notification := workflow.ExecuteActivity(ctx, a.SendNotification, result)
	if err := notification.Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

// AccountTransferWorkflowRecoverableFailureFixed is version 2 of the Bug in
// Workflow code: the same Workflow with the bug removed. "Deploy code fix"
// runs it in a new Worker on the stuck transfer's Task Queue. The new Worker
// replays the transfer's history (validate, withdraw), which matches this
// code, and carries on with the deposit.
func AccountTransferWorkflowRecoverableFailureFixed(
	ctx workflow.Context, input TransferInput,
) (TransferResult, error) {
	ctx = workflow.WithActivityOptions(ctx, activityOptions)
	var a *Activities

	idempotencyKey, err := newIdempotencyKey(ctx)
	if err != nil {
		return TransferResult{}, err
	}

	if err := workflow.ExecuteActivity(ctx, a.Validate, input).Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	var withdrawal BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Withdraw,
		withdrawRequest(input, idempotencyKey),
	).Get(ctx, &withdrawal); err != nil {
		return TransferResult{}, err
	}

	var deposit BankConfirmation
	if err := workflow.ExecuteActivity(ctx, a.Deposit,
		depositRequest(input, idempotencyKey),
	).Get(ctx, &deposit); err != nil {
		return TransferResult{}, err
	}
	result := TransferResult{
		WithdrawalID: withdrawal.ConfirmationID,
		DepositID:    deposit.ConfirmationID,
	}
	notification := workflow.ExecuteActivity(ctx, a.SendNotification, result)
	if err := notification.Get(ctx, nil); err != nil {
		return TransferResult{}, err
	}
	return result, nil
}
