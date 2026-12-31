<?php

declare(strict_types=1);

// The test Worker, which RoadRunner runs for the tests (see .rr.test.yaml). It
// registers the Workflows as worker.php does, on the test Task Queues.

use Banking\AccountTransferWorkflow;
use Banking\BackendClient;
use Banking\BankClient;
use Banking\Tests\FakeActivities;
use Banking\Tests\Fixtures;
use Banking\TransferActivities;
use Banking\TransferSettings;
use Banking\Workers;
use Psr\Log\NullLogger;
use Temporal\Worker\WorkerOptions;
use Temporal\WorkerFactory;

\ini_set('display_errors', 'stderr');
require __DIR__ . '/../vendor/autoload.php';

$factory = WorkerFactory::create();
$fakes = new FakeActivities();

// Fake Activities: the tests read which ones ran from the history.
Workers::main($factory, Fixtures::FAKES, $fakes);
Workers::bug($factory, Fixtures::BUG_V1, TransferSettings::BUG_VERSION, '', $fakes);
Workers::bug($factory, Fixtures::BUG_V2, TransferSettings::FIXED_VERSION, '', $fakes);

// The real Activities, against the fake API and bank, without the demo's pauses.
$backendUrl = \getenv('BANKING_BACKEND_URL') ?: '';
$real = new class (new BackendClient($backendUrl, new NullLogger()), new BankClient($backendUrl)) extends TransferActivities {
    protected function pause(int $seconds): void {}
};
Workers::main($factory, Fixtures::REAL, $real);

// Heartbeats go out at once, so a cancelled Activity hears of it.
$worker = $factory->newWorker(
    Fixtures::CANCEL,
    WorkerOptions::new()->withMaxHeartbeatThrottleInterval(0.1),
);
$worker->registerWorkflowTypes(AccountTransferWorkflow::class);
$worker->registerActivity(FakeActivities::class, static fn() => $fakes);

// The replay tests replay saved histories on the queue they were recorded on.
Workers::main($factory, TransferSettings::TASK_QUEUE, $fakes);

$factory->run();
