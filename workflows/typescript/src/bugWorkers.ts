import { hostname } from 'node:os';
import { setTimeout as delay } from 'node:timers/promises';
import type { DataConverter } from '@temporalio/common';
import { type NativeConnection, Worker } from '@temporalio/worker';
import { consoleLogger, type BugQueue, type Logger } from './backend';
import { bundlePath } from './bundles';

/** The Bug in Workflow code versions: v1 has the bug, v2 has the fix. */
export const BUG_VERSION = 'v1';
export const FIXED_VERSION = 'v2';

/** How often the manager asks the API which queues to run. */
const SYNC_INTERVAL_MS = 2000;

/** The API, as the manager uses it. */
export interface BugControl {
  bugQueues(): Promise<BugQueue[]>;
  reportWorker(taskQueue: string, identity: string, version: string, state: string): Promise<void> | void;
}

export interface BugWorkerManagerOptions {
  connection: NativeConnection;
  namespace: string;
  activities: object;
  control: BugControl;
  dataConverter?: DataConverter;
  logger?: Logger;
}

interface Running {
  version: string;
  identity: string;
  worker: Worker;
  done: Promise<void>;
}

/**
 * Runs the Bug in Workflow scenario's Workers: one per browser, each on that
 * browser's own Task Queue, so "Deploy code fix" in one browser changes only
 * that browser's Worker.
 *
 * Every couple of seconds it asks the API which queues to run and with which
 * version of the code. For a new queue it starts a Worker. When a queue's
 * version changes, it stops the old Worker before it starts the new one, so
 * the two versions never poll the same queue at once. When a queue drops off
 * the list, it stops its Worker. The main Worker, on the shared queue, isn't
 * touched.
 */
export class BugWorkerManager {
  private readonly running = new Map<string, Running>();
  private readonly logger: Logger;
  /** Syncs and the final stop run one at a time, in order. */
  private queue: Promise<void> = Promise.resolve();

  constructor(private readonly options: BugWorkerManagerOptions) {
    this.logger = options.logger ?? consoleLogger;
  }

  /** Checks the API every two seconds until signal aborts, then stops every Worker it started. */
  async run(signal: AbortSignal): Promise<void> {
    try {
      while (!signal.aborted) {
        try {
          await this.sync();
        } catch (err) {
          // The API may be restarting; the next check tries again.
          if (!signal.aborted) {
            this.logger.warn("Bug in Workflow Workers: couldn't check the API", { error: (err as Error).message });
          }
        }
        await delay(SYNC_INTERVAL_MS, undefined, { signal }).catch(() => undefined);
      }
    } finally {
      await this.stopAll();
    }
  }

  /** Makes one check: starts, swaps and stops Workers to match the API's list. */
  sync(): Promise<void> {
    return this.serially(async () => {
      const queues = await this.options.control.bugQueues();
      const wanted = new Map(queues.map((q) => [q.taskQueue, q.version]));
      for (const [queue, running] of [...this.running]) {
        if (wanted.get(queue) !== running.version) await this.stop(queue);
      }
      for (const [queue, version] of wanted) {
        if (this.running.has(queue)) continue;
        try {
          await this.start(queue, version);
        } catch (err) {
          this.logger.error("Bug in Workflow: couldn't start a Worker", {
            task_queue: queue,
            error: (err as Error).message,
          });
        }
      }
    });
  }

  /** The queues with a Worker now, and each one's version. */
  versions(): Map<string, string> {
    return new Map([...this.running].map(([queue, r]) => [queue, r.version]));
  }

  /** Stops every Worker it started. */
  stopAll(): Promise<void> {
    return this.serially(async () => {
      for (const queue of [...this.running.keys()]) await this.stop(queue);
    });
  }

  private serially(task: () => Promise<void>): Promise<void> {
    const result = this.queue.then(task);
    this.queue = result.catch(() => undefined);
    return result;
  }

  private async start(queue: string, version: string): Promise<void> {
    const prefix = version === FIXED_VERSION ? 'v2-fixed@' : 'v1-bug@';
    // pid@host, as the SDK's own default Worker identity has it.
    const identity = `${prefix}${process.pid}@${hostname()}`;
    // Few slots and pollers: one browser's transfers need little, and each of
    // these Workers holds open long polls to Temporal, up to
    // BANKING_MAX_BUG_WORKERS of them per process.
    const worker = await Worker.create({
      connection: this.options.connection,
      namespace: this.options.namespace,
      taskQueue: queue,
      identity,
      // Each version's Workflow code, bundled by `npm run build`.
      workflowBundle: { codePath: bundlePath(version === FIXED_VERSION ? 'bugV2' : 'bugV1') },
      activities: this.options.activities,
      dataConverter: this.options.dataConverter,
      maxConcurrentWorkflowTaskExecutions: 2,
      maxConcurrentActivityTaskExecutions: 5,
      maxConcurrentWorkflowTaskPolls: 2,
      maxConcurrentActivityTaskPolls: 1,
      maxCachedWorkflows: 10,
      workflowThreadPoolSize: 1,
      shutdownGraceTime: '5 seconds',
    });
    const running: Running = { version, identity, worker, done: Promise.resolve() };
    running.done = worker.run().catch(async (err) => {
      this.logger.error('Bug in Workflow: a Worker failed', { identity, task_queue: queue, error: (err as Error).message });
      // The next check starts a new one. stop() reports the Workers it stops,
      // so report only one that failed while still listed.
      if (this.running.get(queue) === running) {
        this.running.delete(queue);
        await this.options.control.reportWorker(queue, identity, version, 'stopped');
      }
    });
    this.running.set(queue, running);
    await this.options.control.reportWorker(queue, identity, version, 'started');
    console.log(`Bug in Workflow: started Worker ${identity} on ${queue}`);
  }

  private async stop(queue: string): Promise<void> {
    const r = this.running.get(queue);
    if (!r) return;
    this.running.delete(queue);
    if (r.worker.getState() === 'RUNNING') r.worker.shutdown();
    await r.done;
    await this.options.control.reportWorker(queue, r.identity, r.version, 'stopped');
    console.log(`Bug in Workflow: stopped Worker ${r.identity} on ${queue}`);
  }
}
