using System.Runtime.InteropServices;
using Banking;
using Microsoft.Extensions.Logging;
using Temporalio.Client;
using Temporalio.Common.EnvConfig;
using Temporalio.Converters;
using Temporalio.Worker;

using var loggerFactory = LoggerFactory.Create(builder => builder.AddSimpleConsole(options =>
{
    options.SingleLine = true;
    options.TimestampFormat = "yyyy-MM-dd HH:mm:ss ";
}));
var logger = loggerFactory.CreateLogger("Banking");

// Environment only: a developer's default CLI profile may point at a real Cloud
// namespace.
var options = ClientEnvConfig.LoadClientConnectOptions(new() { DisableFile = true });
if (string.IsNullOrEmpty(options.TargetHost))
{
    options.TargetHost = "localhost:7233";
}
options.LoggerFactory = loggerFactory;
if (EncryptionCodec.Enabled)
{
    Console.WriteLine("Encrypting payloads");
    options.DataConverter = DataConverter.Default with { PayloadCodec = new EncryptionCodec() };
}
var client = await TemporalClient.ConnectAsync(options);

var configured = Environment.GetEnvironmentVariable("TEMPORAL_TASK_QUEUE");
var taskQueue = string.IsNullOrEmpty(configured) ? Transfer.TaskQueue : configured;

var backendUrl = Environment.GetEnvironmentVariable("BANKING_BACKEND_URL");
using var backend = new BackendClient(backendUrl, logger);
using var bank = new BankClient(backendUrl);
var activities = new TransferActivities(backend, bank);

// On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and give
// in-flight Activities time to finish. The main Worker and the Bug in Workflow
// Workers stop at the same time, so the whole shutdown fits in Docker's
// 10-second stop grace period.
using var shutdown = new CancellationTokenSource();
void OnSignal(PosixSignalContext context)
{
    // A second Ctrl-C quits at once, without waiting for the Workers.
    if (shutdown.IsCancellationRequested && context.Signal == PosixSignal.SIGINT)
    {
        return;
    }
    // Let the Workers stop before the process exits.
    context.Cancel = true;
    shutdown.Cancel();
}
using var onTerm = PosixSignalRegistration.Create(PosixSignal.SIGTERM, OnSignal);
using var onInt = PosixSignalRegistration.Create(PosixSignal.SIGINT, OnSignal);

// The main Worker runs every scenario but Bug in Workflow, on the shared queue.
using var worker = new TemporalWorker(
    client,
    new TemporalWorkerOptions(taskQueue)
    {
        // Under Docker's 10-second grace period, with time left to exit.
        GracefulShutdownTimeout = TimeSpan.FromSeconds(8),
    }
        .AddWorkflow<AccountTransferWorkflow>()
        .AddAllActivities(activities));
var running = worker.ExecuteAsync(shutdown.Token);
Console.WriteLine($".NET worker started, listening on task queue: {taskQueue}");

// Bug in Workflow runs on each browser's own queue, with its own Worker.
// RunAsync returns once shutdown is cancelled, after stopping those Workers.
var bugWorkers = new BugWorkerManager(client, activities, backend, logger).RunAsync(shutdown.Token);
try
{
    await running;
}
catch (OperationCanceledException) when (shutdown.IsCancellationRequested)
{
    // Stopped by a signal.
}
finally
{
    // If the main Worker failed, stop the Bug in Workflow Workers as well.
    shutdown.Cancel();
    await bugWorkers;
}
Console.WriteLine("Worker stopped");
