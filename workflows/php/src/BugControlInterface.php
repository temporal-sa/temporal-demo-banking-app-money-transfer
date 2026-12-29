<?php

declare(strict_types=1);

namespace Banking;

/** One Bug in Workflow queue to run, as the API lists it. */
final class BugQueue
{
    public function __construct(
        public readonly string $taskQueue,
        public readonly string $version,
    ) {}
}

/** The API, as the Bug in Workflow Worker manager uses it. */
interface BugControlInterface
{
    /**
     * Lists the Bug in Workflow queues to run, and with which version of the
     * code. Throws if the API can't answer.
     *
     * @return list<BugQueue>
     */
    public function bugQueues(): array;

    /** Tells the API a Bug in Workflow Worker started or stopped, so the browser can show it. */
    public function reportWorker(string $taskQueue, string $identity, string $version, string $state): void;
}

/** A running Bug in Workflow Worker. */
interface BugWorkerProcess
{
    public function isRunning(): bool;

    /** Asks the Worker to stop, and returns at once. */
    public function requestStop(): void;

    /** Waits until the Worker stops, and forces it after $seconds. */
    public function wait(float $seconds): void;

    /** Stops the Worker at once, without waiting for its in-flight tasks. */
    public function kill(): void;
}

/** Starts Bug in Workflow Workers. */
interface BugWorkerLauncher
{
    public function start(string $taskQueue, string $version, string $identity): BugWorkerProcess;
}
