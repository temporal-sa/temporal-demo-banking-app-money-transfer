<?php

declare(strict_types=1);

// The PHP worker that RoadRunner runs. RoadRunner owns the connection to
// Temporal (see .rr.yaml) and starts this script for its PHP worker pool.
//
// It runs one of two Workers:
// - the main Worker, with every scenario but Bug in Workflow, on the shared
//   queue (php serve.php, which runs rr serve -c .rr.yaml);
// - a Bug in Workflow Worker, on one browser's queue, when bug_workers.php
//   starts it with BANKING_BUG_QUEUE set (rr serve -c .rr.bug.yaml).

use Banking\BackendClient;
use Banking\BankClient;
use Banking\EncryptingConverter;
use Banking\StderrLogger;
use Banking\TemporalConnection;
use Banking\TransferActivities;
use Banking\TransferSettings;
use Banking\Workers;
use Temporal\WorkerFactory;

\ini_set('display_errors', 'stderr');
require __DIR__ . '/vendor/autoload.php';

$backendUrl = \getenv('BANKING_BACKEND_URL') ?: '';
$activities = new TransferActivities(new BackendClient($backendUrl), new BankClient($backendUrl));
// RoadRunner sends the API key, if one is set, with each call to Temporal.
$factory = WorkerFactory::create(Workers::dataConverter(), null, TemporalConnection::fromEnvironment()->credentials());
$logger = new StderrLogger();

$bugQueue = \getenv('BANKING_BUG_QUEUE') ?: '';
if ($bugQueue === '') {
    $taskQueue = \getenv('TEMPORAL_TASK_QUEUE') ?: TransferSettings::TASK_QUEUE;
    Workers::main($factory, $taskQueue, $activities);
    // RoadRunner starts several of these processes, so this shows once for each.
    if (EncryptingConverter::enabled()) {
        $logger->info('Encrypting payloads');
    }
    $logger->info("PHP worker started, listening on task queue: {$taskQueue}");
} else {
    Workers::bug(
        $factory,
        $bugQueue,
        \getenv('BANKING_BUG_VERSION') ?: TransferSettings::BUG_VERSION,
        \getenv('BANKING_BUG_IDENTITY') ?: '',
        $activities,
    );
}

$factory->run();
