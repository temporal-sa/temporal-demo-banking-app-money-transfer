<?php

declare(strict_types=1);

namespace Banking;

use Psr\Log\LoggerInterface;

/**
 * Runs the Bug in Workflow scenario's Workers: one per browser, each on that
 * browser's own Task Queue, so "Deploy code fix" in one browser changes only
 * that browser's Worker.
 *
 * Every couple of seconds it asks the API which queues to run and with which
 * version of the code. For a new queue it starts a Worker. When a queue's
 * version changes, it stops the old Worker before it starts the new one, so
 * the two versions never poll the same queue at once. When a queue drops off
 * the list, it stops its Worker. A Worker that stops by itself is reported
 * stopped and removed, and the next check starts a new one. The main Worker,
 * on the shared queue, isn't touched.
 *
 * Each Worker is a RoadRunner process of its own (see RoadRunnerLauncher).
 * The manager runs on one thread: the list of running Workers is read and
 * changed only by the loop in run(), and a signal only sets a flag.
 */
final class BugWorkerManager
{
    /** How often the manager asks the API which queues to run, in seconds. */
    public const SYNC_INTERVAL = 2.0;

    /**
     * How long a stopping Worker gets before it is killed, in seconds. Its
     * Temporal Worker gives in-flight Activities 5 seconds (worker.php).
     */
    public const STOP_SECONDS = 7.0;

    /** @var array<string, array{version: string, identity: string, process: BugWorkerProcess}> by queue */
    private array $running = [];

    /**
     * The Workers that stopWorkers() asked to stop and is waiting for, so a
     * second Ctrl-C during that wait can kill them too.
     *
     * @var array<string, array{version: string, identity: string, process: BugWorkerProcess}> by queue
     */
    private array $stopping = [];

    private bool $stopped = false;

    public function __construct(
        private readonly BugControlInterface $control,
        private readonly BugWorkerLauncher $launcher,
        private readonly LoggerInterface $logger = new StderrLogger(),
        private readonly string $processName = '',
    ) {}

    /**
     * Checks the API every two seconds until stop() is called, then stops
     * every Worker it started.
     */
    public function run(): void
    {
        try {
            while (!$this->stopped) {
                try {
                    $this->sync();
                } catch (\Throwable $e) {
                    if (!$this->stopped) {
                        // The API may be restarting; the next check tries again.
                        $this->logger->warning("Bug in Workflow Workers: couldn't check the API: {$e->getMessage()}");
                    }
                }
                $this->sleep(self::SYNC_INTERVAL);
            }
        } finally {
            $this->stopAll();
        }
    }

    /** Makes run() return, after it stops the Workers. Safe to call from a signal handler. */
    public function stop(): void
    {
        $this->stopped = true;
    }

    /** Makes one check: starts, swaps and stops Workers to match the API's list. */
    public function sync(): void
    {
        $this->removeStopped();
        $wanted = [];
        foreach ($this->control->bugQueues() as $queue) {
            $wanted[$queue->taskQueue] = $queue->version;
        }

        $stale = [];
        foreach ($this->running as $queue => $worker) {
            if (($wanted[$queue] ?? null) !== $worker['version']) {
                $stale[] = $queue;
            }
        }
        $this->stopWorkers($stale);

        foreach ($wanted as $queue => $version) {
            if ($this->stopped) {
                return;
            }
            if (!isset($this->running[$queue])) {
                try {
                    $this->startWorker((string) $queue, $version);
                } catch (\Throwable $e) {
                    $this->logger->error("Bug in Workflow: couldn't start a Worker on {$queue}: {$e->getMessage()}");
                }
            }
        }
    }

    /**
     * The queues with a Worker now, and each one's version.
     *
     * @return array<string, string>
     */
    public function versions(): array
    {
        $this->removeStopped();
        return \array_map(static fn(array $worker): string => $worker['version'], $this->running);
    }

    /** Stops every Worker it started, all at once, so a shutdown takes no longer than the slowest one. */
    public function stopAll(): void
    {
        $this->stopWorkers(\array_keys($this->running));
    }

    /**
     * Stops every Worker at once, without waiting for in-flight tasks: a
     * second Ctrl-C, or this process ending. That includes the Workers a
     * graceful stop is still waiting for.
     */
    public function killAll(): void
    {
        foreach ([...\array_values($this->running), ...\array_values($this->stopping)] as $worker) {
            $worker['process']->kill();
        }
        $this->running = [];
        $this->stopping = [];
    }

    private function startWorker(string $queue, string $version): void
    {
        $prefix = $version === TransferSettings::FIXED_VERSION ? 'v2-fixed' : 'v1-bug';
        $identity = "{$prefix}@{$this->processName()}";
        $process = $this->launcher->start($queue, $version, $identity);
        $this->running[$queue] = ['version' => $version, 'identity' => $identity, 'process' => $process];
        // Reported right after the start, before the next look at the
        // process can report it stopped.
        $this->control->reportWorker($queue, $identity, $version, 'started');
        $this->logger->info("Bug in Workflow: started Worker {$identity} on {$queue}");
    }

    /**
     * Stops these queues' Workers at the same time, and reports each one.
     *
     * @param list<string> $queues
     */
    private function stopWorkers(array $queues): void
    {
        $batch = [];
        foreach ($queues as $queue) {
            if (isset($this->running[$queue])) {
                // Moved to $this->stopping before the wait, so killAll() still
                // finds it while this waits.
                $batch[$queue] = $this->stopping[$queue] = $this->running[$queue];
                unset($this->running[$queue]);
            }
        }
        // Ask every Worker to stop first, then wait for each one.
        foreach ($batch as $worker) {
            $worker['process']->requestStop();
        }
        $deadline = \microtime(true) + self::STOP_SECONDS;
        foreach ($batch as $queue => $worker) {
            $worker['process']->wait(\max(0.0, $deadline - \microtime(true)));
            unset($this->stopping[$queue]);
            $this->control->reportWorker((string) $queue, $worker['identity'], $worker['version'], 'stopped');
            $this->logger->info("Bug in Workflow: stopped Worker {$worker['identity']} on {$queue}");
        }
    }

    /** Removes and reports the Workers that stopped by themselves, such as one that crashed. */
    private function removeStopped(): void
    {
        foreach ($this->running as $queue => $worker) {
            if (!$worker['process']->isRunning()) {
                unset($this->running[$queue]);
                $this->logger->error("Bug in Workflow: Worker {$worker['identity']} on {$queue} stopped by itself");
                $this->control->reportWorker((string) $queue, $worker['identity'], $worker['version'], 'stopped');
            }
        }
    }

    /** Waits, in short steps so a stop request or a stopped Worker is noticed quickly. */
    private function sleep(float $seconds): void
    {
        $deadline = \microtime(true) + $seconds;
        while (!$this->stopped && \microtime(true) < $deadline) {
            \usleep(100_000);
            \pcntl_signal_dispatch();
        }
        $this->removeStopped();
    }

    /** pid@host, as the SDK's own default Worker identity has it. */
    private function processName(): string
    {
        return $this->processName !== '' ? $this->processName : \getmypid() . '@' . \gethostname();
    }
}
