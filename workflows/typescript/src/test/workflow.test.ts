import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { after, before, describe, it } from 'node:test';
import { heartbeat, sleep } from '@temporalio/activity';
import { WorkflowFailedError, type WorkflowHandle } from '@temporalio/client';
import { ApplicationFailure, CancelledFailure } from '@temporalio/common';
import { temporal } from '@temporalio/proto';
import { TestWorkflowEnvironment } from '@temporalio/testing';
import { DefaultLogger, Runtime, Worker, type WorkflowBundlePath as WorkflowBundle } from '@temporalio/worker';
import { createActivities } from '../activities';
import { BackendClient } from '../backend';
import { BankClient } from '../bank';
import { BUG_WORKFLOW_TYPE } from '../bugWorkflow';
import { bundlePath } from '../bundles';
import type { TransferInput, TransferResult } from '../types';
import type { Activities } from '../workflows';
import { fakeAPI, large, small, waitFor } from './helpers';

const HISTORIES = resolve(__dirname, '../../testdata/histories');

// The bug and the failure cases log warnings the tests expect.
Runtime.install({ logger: new DefaultLogger('ERROR') });

/** Stands in for the Activities: records which ran, in order, and what they were given. */
function fakeActivities(depositFails = false, depositHangs = false) {
  const fake = { calls: [] as string[], keys: [] as string[], undone: '' };
  const activities: Activities = {
    async validate() {
      fake.calls.push('validate');
    },
    async withdraw(request) {
      fake.calls.push('withdraw');
      fake.keys.push(request.idempotencyKey);
      return { confirmationId: 'CONF-W' };
    },
    async deposit(request) {
      fake.calls.push('deposit');
      fake.keys.push(request.idempotencyKey);
      // Heartbeats until the Activity is cancelled.
      while (depositHangs) {
        heartbeat();
        await sleep(100);
      }
      if (depositFails) throw ApplicationFailure.nonRetryable('Account is invalid', 'BankRejected');
      return { confirmationId: 'CONF-D' };
    },
    async undoWithdraw(withdrawal) {
      fake.calls.push('undoWithdraw');
      fake.undone = withdrawal.confirmationId;
      return { confirmationId: 'CONF-U' };
    },
    async sendNotification() {
      fake.calls.push('sendNotification');
    },
    async registerApproval() {
      fake.calls.push('registerApproval');
    },
    async removeApproval() {
      fake.calls.push('removeApproval');
    },
  };
  return { fake, activities };
}

/** The type of the ApplicationFailure a Workflow failed with. */
async function failureOf(result: Promise<unknown>): Promise<ApplicationFailure> {
  const err = await result.then(
    () => assert.fail('the Workflow completed, want a failure'),
    (e: unknown) => e,
  );
  assert.ok(err instanceof WorkflowFailedError, `want a WorkflowFailedError, got ${err}`);
  assert.ok(err.cause instanceof ApplicationFailure, `want an ApplicationFailure, got ${err.cause}`);
  return err.cause;
}

describe('AccountTransferWorkflow', () => {
  let env: TestWorkflowEnvironment;
  // The bundles `npm test` builds, as the Workers load them.
  const transfer: WorkflowBundle = { codePath: bundlePath('transfer') };
  const bugV1: WorkflowBundle = { codePath: bundlePath('bugV1') };
  const bugV2: WorkflowBundle = { codePath: bundlePath('bugV2') };

  before(async () => {
    env = await TestWorkflowEnvironment.createTimeSkipping();
    // The Workflow sets the Step Search Attribute; the server must know it.
    await env.connection.operatorService.addSearchAttributes({
      namespace: env.namespace ?? 'default',
      searchAttributes: { Step: temporal.api.enums.v1.IndexedValueType.INDEXED_VALUE_TYPE_KEYWORD },
    });
  });

  after(async () => {
    await env?.teardown();
  });

  /** Runs fn with a Worker for bundle and activities on a fresh Task Queue. */
  async function withWorker<T>(
    activities: object,
    fn: (taskQueue: string) => Promise<T>,
    bundle: WorkflowBundle = transfer,
  ): Promise<T> {
    const taskQueue = `test-${randomUUID()}`;
    const worker = await Worker.create({
      connection: env.nativeConnection,
      taskQueue,
      workflowBundle: bundle,
      activities,
    });
    return worker.runUntil(() => fn(taskQueue));
  }

  function start(taskQueue: string, input: TransferInput, workflowId = `transfer-${randomUUID()}`) {
    return env.client.workflow.start('AccountTransferWorkflow', { taskQueue, workflowId, args: [input] }) as Promise<
      WorkflowHandle<(input: TransferInput) => Promise<TransferResult>>
    >;
  }

  it('runs each step in order', async () => {
    const { fake, activities } = fakeActivities();
    const result = await withWorker(activities, async (taskQueue) => (await start(taskQueue, small)).result());

    assert.deepEqual(result, { withdrawalId: 'CONF-W', depositId: 'CONF-D' });
    assert.deepEqual(fake.calls, ['validate', 'withdraw', 'deposit', 'sendNotification']);
  });

  it('waits for approval on a large transfer before it withdraws', async () => {
    const { fake, activities } = fakeActivities();
    await withWorker(activities, async (taskQueue) => {
      const handle = await start(taskQueue, large);
      await waitFor('the approval to be registered', () => fake.calls.includes('registerApproval'));
      assert.deepEqual(fake.calls, ['validate', 'registerApproval'], 'Activities run while waiting');
      await handle.signal('approveTransfer');
      await handle.result();
    });

    assert.deepEqual(fake.calls, ['validate', 'registerApproval', 'withdraw', 'deposit', 'sendNotification']);
  });

  it('fails an approval timeout before any money moves', async () => {
    const { fake, activities } = fakeActivities();
    const failure = await withWorker(activities, async (taskQueue) => failureOf((await start(taskQueue, large)).result()));

    assert.equal(failure.type, 'ApprovalTimeout');
    assert.deepEqual(fake.calls, ['validate', 'registerApproval', 'removeApproval']);
  });

  it('fails a denied transfer at once, before any money moves', async () => {
    const { fake, activities } = fakeActivities();
    const failure = await withWorker(activities, async (taskQueue) => {
      const handle = await start(taskQueue, large);
      await waitFor('the approval to be registered', () => fake.calls.includes('registerApproval'));
      await handle.signal('denyTransfer');
      return failureOf(handle.result());
    });

    assert.equal(failure.type, 'ApprovalDenied');
    // No removeApproval call: the transfer ended on the denial, not on the timeout.
    assert.deepEqual(fake.calls, ['validate', 'registerApproval']);
  });

  it('undoes the withdrawal when the deposit fails', async () => {
    const { fake, activities } = fakeActivities(true);
    const failure = await withWorker(activities, async (taskQueue) => failureOf((await start(taskQueue, small)).result()));

    assert.equal(failure.type, 'DepositFailed');
    assert.equal(failure.message, 'Account is invalid');
    assert.deepEqual(fake.calls, ['validate', 'withdraw', 'deposit', 'undoWithdraw']);
    assert.equal(fake.undone, 'CONF-W', "the undo was given the withdrawal's confirmation");
  });

  it("doesn't undo the withdrawal when the transfer is cancelled during the deposit", async () => {
    const { fake, activities } = fakeActivities(false, true);
    await withWorker(activities, async (taskQueue) => {
      const handle = await start(taskQueue, small);
      await waitFor('the deposit to start', () => fake.calls.includes('deposit'));
      await handle.cancel();
      const err = await handle.result().then(
        () => assert.fail('the Workflow completed, want a cancellation'),
        (e: unknown) => e,
      );
      assert.ok(err instanceof WorkflowFailedError, `want a WorkflowFailedError, got ${err}`);
      assert.ok(err.cause instanceof CancelledFailure, `want a CancelledFailure, got ${err.cause}`);
      assert.equal((await handle.describe()).status.name, 'CANCELLED');
    });

    // A cancellation isn't a deposit failure, so nothing is undone.
    assert.ok(!fake.calls.includes('undoWithdraw'), `Activities ran ${fake.calls}`);
  });

  it('gives the withdrawal and the deposit the same idempotency key', async () => {
    const { fake, activities } = fakeActivities();
    await withWorker(activities, async (taskQueue) => (await start(taskQueue, small)).result());

    assert.equal(fake.keys.length, 2);
    assert.ok(fake.keys[0], 'the key is not empty');
    assert.equal(fake.keys[0], fake.keys[1]);
  });

  // Between them these cases run every Activity for real: a happy path, an
  // approval that times out, and a deposit that fails and is undone.
  for (const [name, input, depositFails] of [
    ['happy', small, false],
    ['timeout', large, false],
    ['rejected', small, true],
  ] as const) {
    it(`sends the Workflow ID with every callback: ${name}`, async () => {
      const workflowId = `transfer-7f3a-${name}`;
      const api = await fakeAPI(depositFails);
      try {
        const activities = createActivities(new BackendClient(api.url), new BankClient(api.url));
        await withWorker(activities, async (taskQueue) => {
          await (await start(taskQueue, input, workflowId)).result().catch(() => undefined);
        });

        const seen: Record<string, number> = {};
        const count = (key: string) => (seen[key] = (seen[key] ?? 0) + 1);
        for (const call of api.calls()) {
          if (call.method === 'POST' && call.path === '/api/internal/events') {
            count('event');
            const event = JSON.parse(call.body) as { step: string; status: string; workflow_id: string };
            assert.equal(event.workflow_id, workflowId, `${event.step}/${event.status} event`);
          } else if (call.path.startsWith('/api/internal/pending-approvals/')) {
            count(`${call.method} approval`);
            assert.equal(call.path, `/api/internal/pending-approvals/${workflowId}`);
          } else if (call.path.startsWith('/api/internal/bank/')) {
            count('bank');
            assert.ok(call.path.endsWith(`/${workflowId}`), `bank call ${call.path}`);
          } else {
            assert.fail(`unexpected callback ${call.method} ${call.path}`);
          }
        }

        assert.ok(seen.event, 'the Workflow sent events');
        if (name === 'timeout') {
          assert.equal(seen['POST approval'], 1, 'one approval registered');
          assert.equal(seen['DELETE approval'], 1, 'one approval removed');
        }
        if (name === 'rejected') assert.equal(seen.bank, 3, 'a withdraw, a deposit and an undo at the bank');
      } finally {
        await api.close();
      }
    });
  }

  it('stops the Bug in Workflow transfer after the withdrawal, and the fix replays it', async () => {
    const { fake, activities } = fakeActivities();
    const history = await withWorker(
      activities,
      async (taskQueue) => {
        const handle = await env.client.workflow.start(BUG_WORKFLOW_TYPE, {
          taskQueue,
          workflowId: `transfer-${randomUUID()}`,
          args: [small],
        });
        // A plain Error fails the Workflow Task, not the Workflow.
        await waitFor('the Workflow Task to fail', async () =>
          ((await handle.fetchHistory()).events ?? []).some((e) => e.workflowTaskFailedEventAttributes),
        );
        assert.equal((await handle.describe()).status.name, 'RUNNING');
        const history = await handle.fetchHistory();
        await handle.terminate('test done');
        return history;
      },
      bugV1,
    );

    assert.deepEqual(fake.calls, ['validate', 'withdraw']);
    const failure = history.events?.find((e) => e.workflowTaskFailedEventAttributes);
    assert.equal(failure?.workflowTaskFailedEventAttributes?.failure?.message, 'Simulated bug - fix me!');
    // Version 2 makes the same commands as version 1 up to the bug, so it can
    // carry on with the stuck transfer.
    await Worker.runReplayHistory({ workflowBundle: bugV2, replayName: 'bug-live' }, history);
  });

  // Replays real transfer histories through the current code: a happy path,
  // API Downtime, an approved and a timed-out approval, and Invalid Account. A
  // change that would break transfers already running fails here. After a
  // deliberate change to the Workflow, record new ones: run each scenario with
  // `make demo WORKER=typescript`, then
  // `temporal workflow show -w <workflow_id> -o json > testdata/histories/<name>.json`.
  for (const name of ['happy', 'downtime', 'approved', 'timeout', 'invalid']) {
    it(`replays the saved ${name} history`, async () => {
      const history: unknown = JSON.parse(readFileSync(resolve(HISTORIES, `${name}.json`), 'utf8'));
      await Worker.runReplayHistory({ workflowBundle: transfer, replayName: name }, history);
    });
  }

  // bug-stuck.json is a Bug in Workflow transfer recorded while stuck on the
  // bug: validate and withdraw done, its Workflow Task failing. "Deploy code
  // fix" depends on version 2 replaying it.
  it('replays a saved transfer stuck on the bug with the fix', async () => {
    const history: unknown = JSON.parse(readFileSync(resolve(HISTORIES, 'bug-stuck.json'), 'utf8'));
    await Worker.runReplayHistory({ workflowBundle: bugV2, replayName: 'bug-stuck' }, history);
  });
});
