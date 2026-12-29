<?php

declare(strict_types=1);

namespace Banking;

use Temporal\DataConverter\BinaryConverter;
use Temporal\DataConverter\DataConverter;
use Temporal\DataConverter\DataConverterInterface;
use Temporal\DataConverter\JsonConverter;
use Temporal\DataConverter\NullConverter;
use Temporal\DataConverter\ProtoConverter;
use Temporal\DataConverter\ProtoJsonConverter;
use Temporal\Worker\WorkerFactoryInterface;
use Temporal\Worker\WorkerInterface;
use Temporal\Worker\WorkerOptions;

/** Sets up the Workers that worker.php runs. The tests set up theirs the same way. */
final class Workers
{
    /**
     * The data converter: the default one, or with BANKING_ENCRYPT set, one
     * that encrypts every payload.
     */
    public static function dataConverter(): ?DataConverterInterface
    {
        if (!EncryptingConverter::enabled()) {
            return null;
        }
        // The plain converters stay for decoding: the API doesn't use the
        // codec, so Workflow input arrives in plain JSON.
        return new DataConverter(
            new EncryptingConverter(DataConverter::createDefault()),
            new NullConverter(),
            new BinaryConverter(),
            new ProtoJsonConverter(),
            new ProtoConverter(),
            new JsonConverter(),
        );
    }

    /** The main Worker: every scenario but Bug in Workflow, on the shared queue. */
    public static function main(
        WorkerFactoryInterface $factory,
        string $taskQueue,
        TransferActivitiesInterface $activities,
        mixed ...$options,
    ): WorkerInterface {
        $worker = $factory->newWorker(
            $taskQueue,
            WorkerOptions::new()->withWorkerStopTimeout(7),
            ...$options,
        );
        $worker->registerWorkflowTypes(AccountTransferWorkflow::class);
        self::registerActivities($worker, $activities);
        return $worker;
    }

    /**
     * A Bug in Workflow Worker, on one browser's queue, with version 1 (the
     * bug) or version 2 (the fix) of the code.
     */
    public static function bug(
        WorkerFactoryInterface $factory,
        string $taskQueue,
        string $version,
        string $identity,
        TransferActivitiesInterface $activities,
        mixed ...$options,
    ): WorkerInterface {
        // Few slots and pollers: one browser's transfers need little, and each
        // of these Workers holds open long polls to Temporal, up to
        // BANKING_MAX_BUG_WORKERS of them per Worker container.
        $workerOptions = WorkerOptions::new()
            ->withMaxConcurrentWorkflowTaskExecutionSize(2)
            ->withMaxConcurrentActivityExecutionSize(2)
            ->withMaxConcurrentWorkflowTaskPollers(2)
            ->withMaxConcurrentActivityTaskPollers(1)
            ->withWorkerStopTimeout(5);
        if ($identity !== '') {
            $workerOptions = $workerOptions->withIdentity($identity);
        }
        $worker = $factory->newWorker($taskQueue, $workerOptions, ...$options);
        $worker->registerWorkflowTypes(
            $version === TransferSettings::FIXED_VERSION
                ? AccountTransferWorkflowRecoverableFailureFixed::class
                : AccountTransferWorkflowRecoverableFailure::class,
        );
        self::registerActivities($worker, $activities);
        return $worker;
    }

    private static function registerActivities(WorkerInterface $worker, TransferActivitiesInterface $activities): void
    {
        // One instance for every task, so the HTTP clients keep their connections.
        $worker->registerActivity($activities::class, static fn() => $activities);
    }
}
