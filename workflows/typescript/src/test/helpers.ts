import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { TransferInput } from '../types';

export const small: TransferInput = { amount: 100, fromAccount: 'ACC-001', toAccount: 'ACC-002' };
export const large: TransferInput = { amount: 1_500, fromAccount: 'ACC-001', toAccount: 'ACC-002' };

export interface Callback {
  method: string;
  path: string;
  body: string;
}

export interface FakeServer {
  url: string;
  calls(): Callback[];
  close(): Promise<void>;
}

type Handler = (call: Callback, response: ServerResponse) => void;

/** Starts an HTTP server on a free port that keeps every request and answers with handler. */
export async function fakeServer(handler: Handler): Promise<FakeServer> {
  const calls: Callback[] = [];
  const server = createServer((request: IncomingMessage, response: ServerResponse) => {
    const chunks: Buffer[] = [];
    request.on('data', (chunk: Buffer) => chunks.push(chunk));
    request.on('end', () => {
      const call = { method: request.method ?? '', path: request.url ?? '', body: Buffer.concat(chunks).toString() };
      calls.push(call);
      handler(call, response);
    });
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    calls: () => [...calls],
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => resolve());
      }),
  };
}

/**
 * A stand-in for the app's server: it plays the bank, failing deposits with
 * 422 when depositFails is set, and answers every other call with 200.
 */
export function fakeAPI(depositFails = false): Promise<FakeServer> {
  return fakeServer((call, response) => {
    response.setHeader('Content-Type', 'application/json');
    if (depositFails && call.path.startsWith('/api/internal/bank/deposit/')) {
      response.writeHead(422).end('{"detail":"Account is invalid"}');
    } else if (call.path.startsWith('/api/internal/bank/')) {
      response.end('{"status":"ok","confirmation_id":"CONF-1"}');
    } else {
      response.end('{"ok":true}');
    }
  });
}

/** Waits until check returns true, or fails after timeoutMs. */
export async function waitFor(what: string, check: () => boolean | Promise<boolean>, timeoutMs = 30_000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (!(await check())) {
    if (Date.now() > deadline) throw new Error(`Timed out waiting for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

/** The step events and bank calls in a list of callbacks, counted: what a step that ran again would repeat. */
export function stepsRun(calls: Callback[]): Record<string, number> {
  const ran: Record<string, number> = {};
  for (const call of calls) {
    if (call.path === '/api/internal/events') {
      const event = JSON.parse(call.body) as { step: string; status: string };
      if (event.status === 'running') ran[event.step] = (ran[event.step] ?? 0) + 1;
    }
    const bank = call.path.match(/^\/api\/internal\/bank\/([^/]+)\//);
    if (bank) ran[`bank ${bank[1]}`] = (ran[`bank ${bank[1]}`] ?? 0) + 1;
  }
  return ran;
}
