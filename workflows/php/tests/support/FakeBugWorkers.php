<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\BugControlInterface;
use Banking\BugQueue;
use Banking\BugWorkerLauncher;
use Banking\BugWorkerProcess;

/** The API's Bug in Workflow list, set by the test, and the Worker reports it was sent. */
final class FakeControl implements BugControlInterface
{
    public bool $failing = false;
    public int $checks = 0;
    /** @var list<string> "queue identity-prefix state" */
    public array $reports = [];
    /** @var list<string> the identity of each report */
    public array $identities = [];
    /** Called on each check, such as to stop the manager. */
    public ?\Closure $onCheck = null;
    /** @var list<BugQueue> */
    private array $queues = [];

    public function set(array $queues): void
    {
        $this->queues = [];
        foreach ($queues as $queue => $version) {
            $this->queues[] = new BugQueue($queue, $version);
        }
    }

    public function bugQueues(): array
    {
        ++$this->checks;
        if ($this->onCheck !== null) {
            ($this->onCheck)($this->checks);
        }
        if ($this->failing) {
            throw new \RuntimeException('API restarting');
        }
        return $this->queues;
    }

    public function reportWorker(string $taskQueue, string $identity, string $version, string $state): void
    {
        $this->reports[] = "{$taskQueue} " . \explode('@', $identity)[0] . " {$state}";
        $this->identities[] = $identity;
    }
}

/** A Worker that takes $stopSeconds to stop (INF: never by itself), and can crash. */
final class FakeProcess implements BugWorkerProcess
{
    public bool $killed = false;
    private ?float $stopsAt = null;
    private bool $crashed = false;

    /** @param ?\Closure $onWait called when a wait starts, such as to send a second Ctrl-C */
    public function __construct(private readonly float $stopSeconds, private readonly ?\Closure $onWait = null) {}

    public function isRunning(): bool
    {
        return !$this->crashed && !$this->killed && ($this->stopsAt === null || \microtime(true) < $this->stopsAt);
    }

    public function requestStop(): void
    {
        $this->stopsAt ??= \microtime(true) + $this->stopSeconds;
    }

    public function wait(float $seconds): void
    {
        if ($this->onWait !== null) {
            ($this->onWait)();
        }
        $deadline = \microtime(true) + $seconds;
        while ($this->isRunning() && \microtime(true) < $deadline) {
            \usleep(10_000);
        }
    }

    public function kill(): void
    {
        $this->killed = true;
    }

    public function crash(): void
    {
        $this->crashed = true;
    }
}

final class FakeLauncher implements BugWorkerLauncher
{
    /** @var array<string, FakeProcess> the latest Worker of each queue */
    public array $started = [];
    /** Passed to each new Worker: called when the manager starts waiting for it to stop. */
    public ?\Closure $onWait = null;

    public function __construct(private readonly float $stopSeconds = 0.0) {}

    public function start(string $taskQueue, string $version, string $identity): BugWorkerProcess
    {
        return $this->started[$taskQueue] = new FakeProcess($this->stopSeconds, $this->onWait);
    }
}
