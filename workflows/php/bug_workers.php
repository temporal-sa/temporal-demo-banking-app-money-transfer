<?php

declare(strict_types=1);

// Runs the Bug in Workflow Workers: one RoadRunner process per browser's queue,
// at the version the API asks for. RoadRunner starts this script as a service
// next to the main Worker (see "service" in .rr.yaml) and stops it with the
// main Worker.

use Banking\BackendClient;
use Banking\BugWorkerManager;
use Banking\BugWorkerPidFile;
use Banking\RoadRunnerLauncher;
use Banking\StderrLogger;
use Banking\TemporalConnection;

require __DIR__ . '/vendor/autoload.php';

// Workers that an earlier run of this script left behind (it was killed, or
// hit a fatal error) still poll their queues. Stop them before starting new
// ones, so two versions never poll one queue.
$pidFile = BugWorkerPidFile::default();
$leftovers = $pidFile->stopLeftovers();
if ($leftovers !== []) {
    (new StderrLogger())->warning('Bug in Workflow: stopped Workers left by an earlier run: ' . \implode(', ', $leftovers));
}

$manager = new BugWorkerManager(
    new BackendClient(\getenv('BANKING_BACKEND_URL') ?: ''),
    new RoadRunnerLauncher(
        // With the same TLS settings as the main Worker (see serve.php).
        [
            \getenv('BANKING_RR_BINARY') ?: 'rr', 'serve', '-c', '.rr.bug.yaml',
            ...TemporalConnection::fromEnvironment()->roadRunnerOptions(),
        ],
        __DIR__,
        pidFile: $pidFile,
        rpcDir: \sys_get_temp_dir(),
        logPath: RoadRunnerLauncher::parentLogPath(),
    ),
);

// However this script ends (a fatal error, exit()), don't leave Workers running.
\register_shutdown_function(static fn() => $manager->killAll());

// On SIGTERM (a deploy, docker stop) or Ctrl-C, stop every Bug in Workflow
// Worker at the same time; each gives its in-flight Activities a few seconds.
// A second Ctrl-C stops them at once.
$stopping = false;
$onSignal = static function (int $signal) use ($manager, &$stopping): void {
    if ($stopping && $signal === \SIGINT) {
        $manager->killAll();
        exit(130);
    }
    $stopping = true;
    $manager->stop();
};
\pcntl_async_signals(true);
\pcntl_signal(\SIGTERM, $onSignal);
\pcntl_signal(\SIGINT, $onSignal);

$manager->run();
