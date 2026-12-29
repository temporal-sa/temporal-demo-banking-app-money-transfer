import { defineSearchAttributeKey, SearchAttributeType } from '@temporalio/common';
import {
  ActivityFailure,
  type ActivityOptions,
  ApplicationFailure,
  condition,
  defineSignal,
  isCancellation,
  proxyActivities,
  setHandler,
  upsertSearchAttributes,
  uuid4,
} from '@temporalio/workflow';
import type { createActivities } from './activities';
import { BankRequest, type TransferInput, type TransferResult } from './types';

// This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
// Settings: approval limit and Activity timeout
const APPROVAL_LIMIT = 1_000;
const APPROVAL_SECONDS = 30;

const STEP = defineSearchAttributeKey('Step', SearchAttributeType.KEYWORD);

export type Activities = ReturnType<typeof createActivities>;
export const activityOptions: ActivityOptions = { startToCloseTimeout: '5 seconds' };
const activities = proxyActivities<Activities>(activityOptions);

export const approveTransfer = defineSignal('approveTransfer');
export const denyTransfer = defineSignal('denyTransfer');

/** The Task Queue used when TEMPORAL_TASK_QUEUE is not set. */
export const TASK_QUEUE = 'MoneyTransfer';

/**
 * Moves money from one account to another. Every scenario but Bug in Workflow
 * runs it: the bank decides whether a step fails.
 */
export async function AccountTransferWorkflow(input: TransferInput): Promise<TransferResult> {
  // A bank employee's decision arrives as a Signal
  let decided = false;
  let approved = false;
  setHandler(approveTransfer, () => { decided = true; approved = true; });
  setHandler(denyTransfer, () => { decided = true; approved = false; });

  const idempotencyKey = uuid4();

  // Validate
  setStep('Validate'); // Sets the Step Search Attribute for Temporal Advanced Visibility
  await activities.validate(input);

  // Large transfers wait for a bank employee's approval, before any money moves
  if (input.amount > APPROVAL_LIMIT) {
    setStep('Approval');
    await activities.registerApproval(input);
    if (!(await condition(() => decided, `${APPROVAL_SECONDS} seconds`))) {
      await activities.removeApproval();
      const message = `Approval not received within ${APPROVAL_SECONDS} seconds`;
      throw ApplicationFailure.nonRetryable(message, 'ApprovalTimeout');
    }
    if (!approved) {
      throw ApplicationFailure.nonRetryable('Transfer denied by a bank employee', 'ApprovalDenied');
    }
  }

  // Withdraw
  setStep('Withdraw');
  const withdrawal = await activities.withdraw(BankRequest.from(input, idempotencyKey));

  // Deposit, and undo the withdrawal if it fails for good
  setStep('Deposit');
  let deposit;
  try {
    deposit = await activities.deposit(BankRequest.to(input, idempotencyKey));
  } catch (err) {
    if (!(err instanceof ActivityFailure) || isCancellation(err)) throw err;
    await activities.undoWithdraw(withdrawal);
    throw ApplicationFailure.nonRetryable(reason(err), 'DepositFailed');
  }

  // Send notification
  const result = { withdrawalId: withdrawal.confirmationId, depositId: deposit.confirmationId };
  setStep('Send notification');
  await activities.sendNotification(result);
  return result;
}

// Helpers, including setStep

/** Records the step in the Step Search Attribute, so it can be filtered on in the Temporal UI. */
function setStep(step: string): void {
  upsertSearchAttributes([{ key: STEP, value: step }]);
}

/** The bank's message inside an Activity failure, without the "Activity task failed" wrapping. */
function reason(err: ActivityFailure): string {
  return err.cause instanceof ApplicationFailure ? err.cause.message : err.message;
}
