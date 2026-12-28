import { proxyActivities, uuid4 } from '@temporalio/workflow';
import { BankRequest, type TransferInput, type TransferResult } from './types';
import { activityOptions, type Activities } from './workflows';

/** The Workflow Type of the Bug in Workflow scenario. Both versions below run under it. */
export const BUG_WORKFLOW_TYPE = 'AccountTransferWorkflowRecoverableFailure';

// simulateBug is the bug. To fix it by hand instead, set this to false and
// restart the Worker: the stuck transfer carries on from where it stopped.
const simulateBug = true;

const activities = proxyActivities<Activities>(activityOptions);

/**
 * Version 1 of the Bug in Workflow code, with the bug. Version 2,
 * AccountTransferWorkflowRecoverableFailureFixed, is the fix that "Deploy code
 * fix" runs. bugWorkflowV1.ts and bugWorkflowV2.ts register each one under
 * BUG_WORKFLOW_TYPE.
 */
export async function AccountTransferWorkflowRecoverableFailure(
  input: TransferInput,
): Promise<TransferResult> {
  const idempotencyKey = uuid4();

  await activities.validate(input);
  const withdrawal = await activities.withdraw(BankRequest.from(input, idempotencyKey));

  // A plain Error fails the Workflow Task, not the Workflow, so the transfer
  // stays Running and Temporal retries the task until the code is fixed.
  if (simulateBug) {
    throw new Error('Simulated bug - fix me!');
  }

  const deposit = await activities.deposit(BankRequest.to(input, idempotencyKey));
  const result = {
    withdrawalId: withdrawal.confirmationId,
    depositId: deposit.confirmationId,
  };
  await activities.sendNotification(result);
  return result;
}

/**
 * Version 2 of the Bug in Workflow code: the same Workflow with the bug
 * removed. "Deploy code fix" runs it in a new Worker on the stuck transfer's
 * Task Queue. The new Worker replays the transfer's history (validate,
 * withdraw), which matches this code, and carries on with the deposit.
 */
export async function AccountTransferWorkflowRecoverableFailureFixed(
  input: TransferInput,
): Promise<TransferResult> {
  const idempotencyKey = uuid4();

  await activities.validate(input);
  const withdrawal = await activities.withdraw(BankRequest.from(input, idempotencyKey));

  const deposit = await activities.deposit(BankRequest.to(input, idempotencyKey));
  const result = {
    withdrawalId: withdrawal.confirmationId,
    depositId: deposit.confirmationId,
  };
  await activities.sendNotification(result);
  return result;
}
