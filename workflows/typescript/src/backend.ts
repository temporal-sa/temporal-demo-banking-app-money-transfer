import type { TransferInput } from './types';

/**
 * Bounds one call to the API, connection and body included. An Activity makes
 * up to two callbacks around about a second of work, so this keeps a slow API
 * well inside the Activities' 5 s StartToClose timeout. Timing out there would
 * retry the Activity and replay its UI events.
 */
export const CALLBACK_TIMEOUT_MS = 1000;

/** Where the client logs callbacks that fail. */
export interface Logger {
  warn(message: string, fields: Record<string, unknown>): void;
  error(message: string, fields: Record<string, unknown>): void;
}

export const consoleLogger: Logger = {
  warn: (message, fields) => console.warn(message, JSON.stringify(fields)),
  error: (message, fields) => console.error(message, JSON.stringify(fields)),
};

/** A step update for the browser. */
export interface Event {
  step: string;
  status: string;
  attempt?: number;
  maxAttempts?: number;
  error?: string;
  detail?: string;
}

/** One Bug in Workflow queue to run, and with which version of the code. */
export interface BugQueue {
  taskQueue: string;
  version: string;
}

/**
 * Pushes step updates, approvals and Bug in Workflow Worker reports to the
 * API, and asks it which Bug in Workflow queues to run. Every push is best
 * effort: a missed UI update shouldn't fail the Activity.
 */
export class BackendClient {
  private readonly baseUrl: string;

  /** With no URL, calls do nothing. */
  constructor(
    baseUrl: string,
    private readonly logger: Logger = consoleLogger,
  ) {
    this.baseUrl = baseUrl.replace(/\/+$/, '');
  }

  /** Sends a step update. */
  emit(workflowId: string, event: Event, signal?: AbortSignal): Promise<void> {
    return this.send(
      'POST',
      '/api/internal/events',
      {
        workflow_id: workflowId,
        step: event.step,
        status: event.status,
        attempt: event.attempt || 1,
        max_attempts: event.maxAttempts || 1,
        ...(event.error ? { error: event.error } : {}),
        detail: event.detail ?? '',
        timestamp: new Date().toISOString(),
      },
      signal,
    );
  }

  /** Adds a pending approval. */
  registerApproval(workflowId: string, input: TransferInput, signal?: AbortSignal): Promise<void> {
    return this.send(
      'POST',
      `/api/internal/pending-approvals/${workflowId}`,
      {
        from_account: input.fromAccount,
        to_account: input.toAccount,
        amount: input.amount,
        created_at: new Date().toISOString(),
      },
      signal,
    );
  }

  /** Drops a pending approval. */
  removeApproval(workflowId: string, signal?: AbortSignal): Promise<void> {
    return this.send('DELETE', `/api/internal/pending-approvals/${workflowId}`, undefined, signal);
  }

  /** Lists the Bug in Workflow queues to run, and with which version of the code. */
  async bugQueues(): Promise<BugQueue[]> {
    if (!this.baseUrl) return [];
    const response = await fetch(`${this.baseUrl}/api/internal/bug-queues`, {
      signal: AbortSignal.timeout(CALLBACK_TIMEOUT_MS),
    });
    if (response.status !== 200) {
      await response.body?.cancel();
      throw new Error(`GET /api/internal/bug-queues: ${response.status}`);
    }
    const queues = (await response.json()) as { task_queue: string; version: string }[] | null;
    return (queues ?? []).map((q) => ({ taskQueue: q.task_queue, version: q.version }));
  }

  /** Tells the API a Bug in Workflow Worker started or stopped, so the browser can show it. */
  reportWorker(taskQueue: string, identity: string, version: string, state: string): Promise<void> {
    return this.send('POST', '/api/internal/bug-workers', { task_queue: taskQueue, identity, version, state });
  }

  private async send(method: string, path: string, body: unknown, signal?: AbortSignal): Promise<void> {
    if (!this.baseUrl) return;
    const timeout = AbortSignal.timeout(CALLBACK_TIMEOUT_MS);
    try {
      const response = await fetch(this.baseUrl + path, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
      });
      // Read to the end so the connection goes back to the pool.
      await response.arrayBuffer();
      if (response.status < 200 || response.status > 299) {
        this.logger.warn('API callback was rejected', { method, path, status: response.status });
      }
    } catch (err) {
      this.logger.warn('API callback failed', { method, path, error: (err as Error).message });
    }
  }
}
