import { activityInfo, ApplicationFailure, cancellationSignal, sleep } from '@temporalio/activity';
import type { BackendClient } from './backend';
import { BankError, type BankClient } from './bank';
import type { BankConfirmation, BankRequest, TransferInput, TransferResult } from './types';

/**
 * The attempt count the browser shows next to a retrying step. Activities
 * themselves have no attempt limit.
 */
const EVENT_MAX_ATTEMPTS = 10;

/** The transfer's Workflow ID, which every callback to the API carries. */
function workflowId(): string {
  const execution = activityInfo().workflowExecution;
  if (!execution) throw ApplicationFailure.nonRetryable('These Activities run only from a transfer Workflow');
  return execution.workflowId;
}

/** The Activities, with the API and bank clients they use injected when the Worker starts. */
export function createActivities(backend: BackendClient, bank: BankClient) {
  /**
   * Reports the bank's refusal to the browser and turns it into an Activity
   * failure. Temporal retries a 5xx, such as an outage, and doesn't retry a
   * 4xx, such as an invalid account, so the Workflow can undo what's done.
   */
  async function failed(id: string, step: string, attempt: number, err: unknown): Promise<never> {
    const signal = cancellationSignal();
    if (signal.aborted) throw err;
    if (err instanceof BankError && !err.retryable) {
      await backend.emit(id, { step, status: 'failed', error: err.message }, signal);
      throw ApplicationFailure.nonRetryable(err.message, 'BankRejected');
    }
    const message = err instanceof Error ? err.message : String(err);
    await backend.emit(
      id,
      { step, status: 'retrying', attempt, maxAttempts: EVENT_MAX_ATTEMPTS, error: message },
      signal,
    );
    throw ApplicationFailure.retryable(message, 'BankUnavailable');
  }

  return {
    /** Checks the transfer. */
    async validate(input: TransferInput): Promise<void> {
      const id = workflowId();
      await backend.emit(id, { step: 'validate', status: 'running' }, cancellationSignal());
      await sleep(1000);
      await backend.emit(
        id,
        { step: 'validate', status: 'completed', detail: `Validated: ${input.fromAccount} -> ${input.toAccount}` },
        cancellationSignal(),
      );
    },

    /** Takes the money out of the sending account. */
    async withdraw(request: BankRequest): Promise<BankConfirmation> {
      const id = workflowId();
      const { attempt } = activityInfo();
      const signal = cancellationSignal();
      await backend.emit(id, { step: 'withdraw', status: 'running', attempt, maxAttempts: EVENT_MAX_ATTEMPTS }, signal);
      let confirmationId: string;
      try {
        confirmationId = await bank.withdraw(id, request, attempt, signal);
      } catch (err) {
        return failed(id, 'withdraw', attempt, err);
      }
      await backend.emit(
        id,
        { step: 'withdraw', status: 'completed', detail: `Withdrawn $${request.amount.toFixed(2)} (${confirmationId})` },
        signal,
      );
      return { confirmationId };
    },

    /** Puts the money in the receiving account. */
    async deposit(request: BankRequest): Promise<BankConfirmation> {
      const id = workflowId();
      const { attempt } = activityInfo();
      const signal = cancellationSignal();
      await backend.emit(id, { step: 'deposit', status: 'running', attempt, maxAttempts: EVENT_MAX_ATTEMPTS }, signal);
      let confirmationId: string;
      try {
        confirmationId = await bank.deposit(id, request, attempt, signal);
      } catch (err) {
        return failed(id, 'deposit', attempt, err);
      }
      await backend.emit(
        id,
        { step: 'deposit', status: 'completed', detail: `Deposited $${request.amount.toFixed(2)} (${confirmationId})` },
        signal,
      );
      return { confirmationId };
    },

    /** Reverses a withdrawal, given the bank's confirmation for it. */
    async undoWithdraw(withdrawal: BankConfirmation): Promise<BankConfirmation> {
      const id = workflowId();
      const { attempt } = activityInfo();
      const signal = cancellationSignal();
      await backend.emit(id, { step: 'undo_withdraw', status: 'running' }, signal);
      let confirmationId: string;
      try {
        confirmationId = await bank.undoWithdraw(id, withdrawal.confirmationId, attempt, signal);
      } catch (err) {
        return failed(id, 'undo_withdraw', attempt, err);
      }
      await backend.emit(
        id,
        {
          step: 'undo_withdraw',
          status: 'completed',
          detail: `Withdrawal ${withdrawal.confirmationId} reversed (${confirmationId})`,
        },
        signal,
      );
      return { confirmationId };
    },

    /** Tells the customer the transfer finished. */
    async sendNotification(result: TransferResult): Promise<void> {
      await sleep(1000);
      await backend.emit(
        workflowId(),
        {
          step: 'send_notification_success',
          status: 'completed',
          detail: `Customer notified: Transfer completed successfully! Confirmation ${result.depositId}`,
        },
        cancellationSignal(),
      );
    },

    /** Puts the transfer on the Bank Operations tab. */
    async registerApproval(input: TransferInput): Promise<void> {
      const id = workflowId();
      const signal = cancellationSignal();
      await backend.emit(
        id,
        { step: 'approval_wait', status: 'running', detail: 'Awaiting bank employee approval...' },
        signal,
      );
      await backend.registerApproval(id, input, signal);
    },

    /** Takes the transfer off the Bank Operations tab after a timeout. */
    async removeApproval(): Promise<void> {
      const id = workflowId();
      const signal = cancellationSignal();
      await backend.removeApproval(id, signal);
      await backend.emit(
        id,
        { step: 'approval_wait', status: 'failed', detail: 'Approval timed out — transfer denied automatically' },
        signal,
      );
    },
  };
}
