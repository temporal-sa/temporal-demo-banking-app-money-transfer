import type { BankRequest } from './types';

/**
 * The bank refusing a call. A 5xx, such as an outage, is worth retrying; a
 * 4xx, such as an invalid account, will fail again.
 */
export class BankError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
    this.name = 'BankError';
  }

  /** Whether the same call may work later: an outage, a timeout or a rate limit. */
  get retryable(): boolean {
    return this.status >= 500 || this.status === 408 || this.status === 429;
  }
}

/**
 * Bounds one call to the bank. The fake bank takes about two seconds. With a
 * callback to the API before and after it (up to CALLBACK_TIMEOUT_MS each), a
 * hung bank still fails the Activity inside its 5 s StartToClose timeout, so
 * the Activity reports the failure itself.
 */
export const BANK_TIMEOUT_MS = 2500;

/** Calls the bank's withdraw and deposit API. In this demo, the app's server plays the bank. */
export class BankClient {
  private readonly baseUrl: string;

  /** With no URL, every call fails as an outage. */
  constructor(baseUrl: string) {
    this.baseUrl = baseUrl.replace(/\/+$/, '');
  }

  /** Takes the amount out of the request's account and returns the bank's confirmation ID. */
  withdraw(transferId: string, request: BankRequest, attempt: number, signal?: AbortSignal): Promise<string> {
    return this.call(
      'withdraw',
      transferId,
      { account: request.account, amount: request.amount, idempotency_key: request.idempotencyKey, attempt },
      signal,
    );
  }

  /** Puts the amount in the request's account and returns the bank's confirmation ID. */
  deposit(transferId: string, request: BankRequest, attempt: number, signal?: AbortSignal): Promise<string> {
    return this.call(
      'deposit',
      transferId,
      { account: request.account, amount: request.amount, idempotency_key: request.idempotencyKey, attempt },
      signal,
    );
  }

  /** Reverses the withdrawal with this confirmation ID and returns the bank's confirmation ID for the reversal. */
  undoWithdraw(transferId: string, withdrawalId: string, attempt: number, signal?: AbortSignal): Promise<string> {
    // The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
    return this.call(
      'undo-withdraw',
      transferId,
      { withdrawal_id: withdrawalId, idempotency_key: withdrawalId, attempt },
      signal,
    );
  }

  private async call(
    operation: string,
    transferId: string,
    body: Record<string, unknown>,
    signal?: AbortSignal,
  ): Promise<string> {
    if (!this.baseUrl) {
      throw new BankError(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached");
    }
    const timeout = AbortSignal.timeout(BANK_TIMEOUT_MS);
    let status: number;
    let text: string;
    try {
      const response = await fetch(`${this.baseUrl}/api/internal/bank/${operation}/${transferId}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
      });
      status = response.status;
      text = await response.text();
    } catch (err) {
      // When the Worker shuts down, it cancels its running Activities: the
      // call stops here and the Activity reports the cancellation. These
      // Activities don't heartbeat, so a Workflow cancellation doesn't reach them.
      if (signal?.aborted) throw signal.reason;
      throw new BankError(503, `The bank can't be reached: ${(err as Error).message}`);
    }

    // The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
    let reply: { detail?: unknown; confirmation_id?: unknown } = {};
    try {
      const parsed: unknown = JSON.parse(text);
      if (parsed && typeof parsed === 'object') reply = parsed;
    } catch {
      // Not JSON: the status alone decides.
    }
    if (status >= 400) {
      const message = typeof reply.detail === 'string' && reply.detail ? reply.detail : `The bank refused the ${operation}`;
      throw new BankError(status, message);
    }
    if (typeof reply.confirmation_id !== 'string' || !reply.confirmation_id) {
      // Without the ID, a later undo couldn't name the withdrawal.
      throw new BankError(502, "The bank's reply had no confirmation ID");
    }
    return reply.confirmation_id;
  }
}
