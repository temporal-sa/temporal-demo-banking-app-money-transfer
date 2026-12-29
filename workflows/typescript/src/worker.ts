import { loadClientConnectConfig } from '@temporalio/envconfig';
import { NativeConnection, Runtime, Worker } from '@temporalio/worker';
import { createActivities } from './activities';
import { BackendClient } from './backend';
import { BankClient } from './bank';
import { BugWorkerManager } from './bugWorkers';
import { bundlePath } from './bundles';
import { EncryptionCodec } from './codec';
import { TASK_QUEUE } from './workflows';

const TRUE_VALUES = ['1', 'true', 'yes', 'on'];

async function main() {
  // This process stops its Workers itself on SIGINT and SIGTERM, below, so the
  // Bug in Workflow Workers stop too.
  Runtime.install({ shutdownSignals: [] });

  // Environment only: a developer's default CLI profile may point at a real
  // Cloud namespace.
  const { connectionOptions, namespace } = loadClientConnectConfig({ configSource: undefined, disableFile: true });
  const connection = await NativeConnection.connect({
    ...connectionOptions,
    address: connectionOptions.address ?? 'localhost:7233',
  });

  const encrypt = TRUE_VALUES.includes((process.env.BANKING_ENCRYPT ?? '').toLowerCase());
  if (encrypt) console.log('Encrypting payloads');
  const dataConverter = encrypt ? { payloadCodecs: [new EncryptionCodec()] } : undefined;

  const taskQueue = process.env.TEMPORAL_TASK_QUEUE || TASK_QUEUE;
  const backendUrl = process.env.BANKING_BACKEND_URL ?? '';
  const backend = new BackendClient(backendUrl);
  const activities = createActivities(backend, new BankClient(backendUrl));

  // The main Worker runs every scenario but Bug in Workflow, on the shared queue.
  const worker = await Worker.create({
    connection,
    namespace: namespace ?? 'default',
    taskQueue,
    // Bundled by `npm run build`, so the Worker starts without the bundler.
    workflowBundle: { codePath: bundlePath('transfer') },
    activities,
    dataConverter,
    shutdownGraceTime: '10 seconds',
  });

  // On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and
  // give in-flight Activities up to shutdownGraceTime to finish.
  const stop = new AbortController();
  process.once('SIGINT', () => stop.abort());
  process.once('SIGTERM', () => stop.abort());

  const running = worker.run();
  // If the main Worker fails, stop the Bug in Workflow Workers as well.
  running.catch(() => stop.abort());
  console.log(`TypeScript worker started, listening on task queue: ${taskQueue}`);

  // Bug in Workflow runs on each browser's own queue, with its own Worker.
  // run returns once stop aborts, after stopping those Workers.
  await new BugWorkerManager({
    connection,
    namespace: namespace ?? 'default',
    activities,
    control: backend,
    dataConverter,
  }).run(stop.signal);

  if (worker.getState() === 'RUNNING') worker.shutdown();
  await running;
  await connection.close();
}

main().catch((err) => {
  console.error('Worker failed:', err);
  process.exit(1);
});
