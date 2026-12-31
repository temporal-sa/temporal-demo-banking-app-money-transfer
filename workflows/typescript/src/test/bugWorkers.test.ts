import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { after, afterEach, before, describe, it } from 'node:test';
import { TestWorkflowEnvironment } from '@temporalio/testing';
import { DefaultLogger, Runtime } from '@temporalio/worker';
import { createActivities } from '../activities';
import { BackendClient, type BugQueue } from '../backend';
import { BankClient } from '../bank';
import { BUG_WORKFLOW_TYPE } from '../bugWorkflow';
import { BUG_VERSION, type BugControl, BugWorkerManager, FIXED_VERSION } from '../bugWorkers';
import type { TransferResult } from '../types';
import { fakeAPI, type FakeServer, small, stepsRun, waitFor } from './helpers';

/** The API's Bug in Workflow list, set by the test, and the Worker reports it was sent. */
class FakeControl implements BugControl {
  queues: BugQueue[] = [];
  reports: string[] = [];

  set(...queues: BugQueue[]) {
    this.queues = queues;
  }

  async bugQueues() {
    return [...this.queues];
  }

  reportWorker(taskQueue: string, identity: string, _version: string, state: string) {
    this.reports.push(`${taskQueue} ${identity.slice(0, identity.indexOf('@'))} ${state}`);
  }
}

// The bug's failing Workflow Tasks log warnings the tests expect.
Runtime.install({ logger: new DefaultLogger('ERROR') });

const q = (taskQueue: string, version: string): BugQueue => ({ taskQueue, version });

// The Workers need a real server: a Temporal dev server, which the test
// environment downloads the first time.
describe('BugWorkerManager', () => {
  let env: TestWorkflowEnvironment;
  let api: FakeServer;
  let control: FakeControl;
  let manager: BugWorkerManager;

  before(async () => {
    env = await TestWorkflowEnvironment.createLocal();
  });

  after(async () => {
    await env?.teardown();
  });

  async function newManager() {
    api = await fakeAPI();
    control = new FakeControl();
    manager = new BugWorkerManager({
      connection: env.nativeConnection,
      namespace: env.namespace ?? 'default',
      activities: createActivities(new BackendClient(api.url), new BankClient(api.url)),
      control,
    });
  }

  afterEach(async () => {
    await manager?.stopAll();
    await api?.close();
  });

  it('finishes the stuck transfer once the fixed Worker is deployed', async () => {
    await newManager();
    const queue = `bug-alice-${randomUUID()}`;
    control.set(q(queue, BUG_VERSION));
    await manager.sync();

    const handle = await env.client.workflow.start(BUG_WORKFLOW_TYPE, {
      taskQueue: queue,
      workflowId: `transfer-${randomUUID()}`,
      args: [small],
    });
    // Stuck on the bug after the withdrawal: Running, its Workflow Task failing.
    await waitFor('the transfer to get stuck on the bug', async () =>
      ((await handle.fetchHistory()).events ?? []).some((e) => e.workflowTaskFailedEventAttributes),
    );
    assert.equal((await handle.describe()).status.name, 'RUNNING');

    control.set(q(queue, FIXED_VERSION));
    await manager.sync();
    const result = (await Promise.race([
      handle.result(),
      new Promise((_, reject) => setTimeout(() => reject(new Error("the transfer didn't finish after the fix")), 60_000)),
    ])) as TransferResult;

    assert.ok(result.withdrawalId && result.depositId, `result ${JSON.stringify(result)} has both confirmations`);
    // The fixed Worker replayed validate and withdraw from history: neither ran again.
    assert.deepEqual(stepsRun(api.calls()), {
      validate: 1,
      withdraw: 1,
      deposit: 1,
      'bank withdraw': 1,
      'bank deposit': 1,
    });
    // The old Worker stopped before the new one started.
    assert.deepEqual(control.reports, [`${queue} v1-bug started`, `${queue} v1-bug stopped`, `${queue} v2-fixed started`]);
  });

  it("leaves another browser's Worker alone when one browser deploys", async () => {
    await newManager();
    control.set(q('bug-alice', BUG_VERSION), q('bug-bob', BUG_VERSION));
    await manager.sync();

    control.set(q('bug-alice', FIXED_VERSION), q('bug-bob', BUG_VERSION));
    await manager.sync();

    assert.deepEqual(
      manager.versions(),
      new Map([
        ['bug-alice', FIXED_VERSION],
        ['bug-bob', BUG_VERSION],
      ]),
    );
    const bob = control.reports.filter((r) => r.startsWith('bug-bob'));
    assert.deepEqual(bob, ['bug-bob v1-bug started'], "bob's Worker started once and never stopped");
  });

  it('stops the Worker of a queue that drops off the list', async () => {
    await newManager();
    control.set(q('bug-alice', BUG_VERSION));
    await manager.sync();

    control.set();
    await manager.sync();

    assert.equal(manager.versions().size, 0);
    assert.equal(control.reports.at(-1), 'bug-alice v1-bug stopped');
  });

  it('stops every Worker when run is aborted', async () => {
    await newManager();
    control.set(q('bug-alice', BUG_VERSION));
    const stop = new AbortController();
    const running = manager.run(stop.signal);
    await waitFor('run to start the Worker', () => manager.versions().size > 0, 10_000);

    stop.abort();
    await running;

    assert.equal(manager.versions().size, 0);
    assert.equal(control.reports.at(-1), 'bug-alice v1-bug stopped');
  });
});
