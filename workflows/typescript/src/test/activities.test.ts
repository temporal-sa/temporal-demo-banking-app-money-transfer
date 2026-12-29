import assert from 'node:assert/strict';
import { after, describe, it } from 'node:test';
import { ApplicationFailure } from '@temporalio/common';
import { MockActivityEnvironment } from '@temporalio/testing';
import { DefaultLogger } from '@temporalio/worker';
import { createActivities } from '../activities';
import { BackendClient, type Logger } from '../backend';
import { BankClient } from '../bank';
import type { BankRequest } from '../types';
import { fakeServer, small, type FakeServer } from './helpers';

/** The StartToClose timeout the Workflow gives each Activity. */
const ACTIVITY_TIMEOUT_MS = 5000;
const WORKFLOW_ID = 'transfer-1';

const deposit: BankRequest = { account: 'ACC-002', amount: 100, idempotencyKey: 'key-1' };

const servers: FakeServer[] = [];
after(async () => {
  await Promise.all(servers.map((s) => s.close()));
});

/** A bank that answers every bank call with status and body, and every other call with 200. */
async function bankReplying(status: number, body: string): Promise<FakeServer> {
  const server = await fakeServer((call, response) => {
    if (call.path.startsWith('/api/internal/bank/')) response.writeHead(status).end(body);
    else response.end('{"ok":true}');
  });
  servers.push(server);
  return server;
}

/** A server that never answers the calls for which hangs returns true. */
async function hanging(hangs: (path: string) => boolean): Promise<FakeServer> {
  const server = await fakeServer((call, response) => {
    if (!hangs(call.path)) response.end('{"ok":true}');
  });
  servers.push(server);
  return server;
}

function activitiesFor(url: string, logger?: Logger) {
  return createActivities(new BackendClient(url, logger), new BankClient(url));
}

function run<P extends unknown[], R>(fn: (...args: P) => Promise<R>, ...args: P): Promise<R> {
  return new MockActivityEnvironment(
    { workflowExecution: { workflowId: WORKFLOW_ID, runId: 'run-1' }, attempt: 1 },
    // The tests check each failure themselves; the SDK's "Activity failed" warnings are noise here.
    { logger: new DefaultLogger('ERROR') },
  ).run(fn, ...args);
}

/** The ApplicationFailure an Activity failed with. */
async function failureOf(result: Promise<unknown>): Promise<ApplicationFailure> {
  const err = await result.then(
    () => assert.fail('the Activity succeeded, want a failure'),
    (e: unknown) => e,
  );
  assert.ok(err instanceof ApplicationFailure, `want an ApplicationFailure, got ${err}`);
  return err;
}

describe('Activities', () => {
  it("returns the bank's confirmation ID for a deposit", async () => {
    const bank = await bankReplying(200, '{"status":"ok","confirmation_id":"CONF-D"}');

    assert.deepEqual(await run(activitiesFor(bank.url).deposit, deposit), { confirmationId: 'CONF-D' });

    const call = bank.calls().find((c) => c.path.startsWith('/api/internal/bank/'));
    assert.equal(call?.path, `/api/internal/bank/deposit/${WORKFLOW_ID}`);
    assert.deepEqual(JSON.parse(call.body), { account: 'ACC-002', amount: 100, idempotency_key: 'key-1', attempt: 1 });
  });

  it("sends the withdrawal's confirmation ID with an undo", async () => {
    const bank = await bankReplying(200, '{"status":"ok","confirmation_id":"CONF-U"}');

    await run(activitiesFor(bank.url).undoWithdraw, { confirmationId: 'CONF-W' });

    const call = bank.calls().find((c) => c.path.startsWith('/api/internal/bank/'));
    assert.equal(call?.path, `/api/internal/bank/undo-withdraw/${WORKFLOW_ID}`);
    const sent = JSON.parse(call.body) as Record<string, unknown>;
    assert.equal(sent.withdrawal_id, 'CONF-W');
    assert.equal(sent.idempotency_key, 'CONF-W');
  });

  it('retries a bank outage', async () => {
    const bank = await bankReplying(503, '{"detail":"Bank API unavailable"}');

    const failure = await failureOf(run(activitiesFor(bank.url).deposit, deposit));

    assert.equal(failure.nonRetryable, false);
    assert.equal(failure.type, 'BankUnavailable');
    assert.equal(failure.message, 'Bank API unavailable');
  });

  it("doesn't retry an invalid account", async () => {
    const bank = await bankReplying(422, '{"detail":"Account is invalid"}');

    const failure = await failureOf(run(activitiesFor(bank.url).deposit, deposit));

    assert.equal(failure.nonRetryable, true);
    assert.equal(failure.type, 'BankRejected');
    assert.equal(failure.message, 'Account is invalid');
  });

  it("fails by the status when the reply isn't JSON", async () => {
    const bank = await bankReplying(502, '<html>Bad Gateway</html>');

    const failure = await failureOf(run(activitiesFor(bank.url).withdraw, deposit));

    assert.equal(failure.nonRetryable, false);
    assert.equal(failure.message, 'The bank refused the withdraw');
  });

  it('retries a rate limit', async () => {
    const bank = await bankReplying(429, '{"detail":"Slow down"}');

    const failure = await failureOf(run(activitiesFor(bank.url).withdraw, deposit));

    assert.equal(failure.nonRetryable, false);
  });

  it('retries a success without a confirmation ID', async () => {
    const bank = await bankReplying(200, '{"status":"ok"}');

    const failure = await failureOf(run(activitiesFor(bank.url).withdraw, deposit));

    assert.equal(failure.nonRetryable, false);
    assert.equal(failure.message, "The bank's reply had no confirmation ID");
  });

  it('logs an error status from the API and still succeeds', async () => {
    const api = await fakeServer((_call, response) => {
      response.writeHead(503).end('{"detail":"Unknown session"}');
    });
    servers.push(api);
    const logs: string[] = [];
    const logger: Logger = {
      warn: (message, fields) => logs.push(`${message} ${JSON.stringify(fields)}`),
      error: (message, fields) => logs.push(`${message} ${JSON.stringify(fields)}`),
    };

    await run(activitiesFor(api.url, logger).registerApproval, small);

    const all = logs.join('\n');
    for (const want of ['"status":503', '"path":"/api/internal/events"', `"path":"/api/internal/pending-approvals/${WORKFLOW_ID}"`]) {
      assert.ok(all.includes(want), `logs don't mention ${want}:\n${all}`);
    }
  });

  it("doesn't let a hung API time out the Activity", async () => {
    const api = await hanging(() => true);
    const quiet: Logger = { warn() {}, error() {} };
    const backend = new BackendClient(api.url, quiet);

    let started = Date.now();
    await backend.emit(WORKFLOW_ID, { step: 'validate', status: 'running' });
    assert.ok(Date.now() - started < 2000, `a callback to a hung API took ${Date.now() - started} ms`);

    // Validate makes two callbacks around a second of work, and must still
    // finish inside its StartToClose timeout so a retry doesn't replay its UI
    // events.
    started = Date.now();
    await run(createActivities(backend, new BankClient(api.url)).validate, small);
    assert.ok(Date.now() - started < ACTIVITY_TIMEOUT_MS, `Validate took ${Date.now() - started} ms`);
  });

  it('fails the call to a hung bank inside the Activity timeout', async () => {
    const api = await hanging((path) => path.startsWith('/api/internal/bank/'));

    const started = Date.now();
    const failure = await failureOf(run(activitiesFor(api.url).withdraw, deposit));

    assert.ok(Date.now() - started < ACTIVITY_TIMEOUT_MS, `Withdraw took ${Date.now() - started} ms`);
    assert.equal(failure.nonRetryable, false, 'a hung bank failed the withdrawal for good');
  });

  it('fails the call inside the Activity timeout when the API and the bank both hang', async () => {
    // The API and the bank are one server in this demo, so they slow down together.
    const api = await hanging(() => true);
    const quiet: Logger = { warn() {}, error() {} };

    const started = Date.now();
    const failure = await failureOf(run(activitiesFor(api.url, quiet).withdraw, deposit));

    assert.ok(Date.now() - started < ACTIVITY_TIMEOUT_MS, `Withdraw took ${Date.now() - started} ms`);
    assert.equal(failure.nonRetryable, false, 'a hung server failed the withdrawal for good');
  });
});
