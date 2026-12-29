<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\BugWorkerLauncher;
use Banking\BugWorkerManager;
use Banking\BugWorkerPidFile;
use Banking\RoadRunnerLauncher;
use Banking\TransferSettings;
use Psr\Log\NullLogger;
use Temporal\Api\Enums\V1\EventType;
use Temporal\Client\WorkflowOptions;
use Temporal\Testing\WorkflowTestCase;
use Temporal\Workflow\WorkflowExecutionStatus;

/**
 * Bug in Workflow Worker manager tests: with fake Workers, and once end to
 * end, with real RoadRunner Workers against the test server.
 */
final class BugWorkerManagerTest extends WorkflowTestCase
{
    private const V1 = TransferSettings::BUG_VERSION;
    private const V2 = TransferSettings::FIXED_VERSION;

    private FakeControl $control;

    protected function setUp(): void
    {
        parent::setUp();
        $this->control = new FakeControl();
    }

    private function manager(BugWorkerLauncher $launcher): BugWorkerManager
    {
        return new BugWorkerManager($this->control, $launcher, new NullLogger());
    }

    public function testStopsTheOldWorkerBeforeItStartsTheNewOneOnADeploy(): void
    {
        $manager = $this->manager(new FakeLauncher());
        $this->control->set(['bug-alice' => self::V1]);
        $manager->sync();
        $this->control->set(['bug-alice' => self::V2]);
        $manager->sync();

        self::assertSame(['bug-alice' => self::V2], $manager->versions());
        self::assertSame(
            ['bug-alice v1-bug started', 'bug-alice v1-bug stopped', 'bug-alice v2-fixed started'],
            $this->control->reports,
        );
    }

    public function testLeavesAnotherBrowsersWorkerAloneWhenOneBrowserDeploys(): void
    {
        $manager = $this->manager(new FakeLauncher());
        $this->control->set(['bug-alice' => self::V1, 'bug-bob' => self::V1]);
        $manager->sync();
        $this->control->set(['bug-alice' => self::V2, 'bug-bob' => self::V1]);
        $manager->sync();

        self::assertEquals(['bug-alice' => self::V2, 'bug-bob' => self::V1], $manager->versions());
        $bob = \array_values(\array_filter($this->control->reports, static fn(string $r): bool => \str_starts_with($r, 'bug-bob')));
        self::assertSame(['bug-bob v1-bug started'], $bob, "bob's Worker started once and never stopped");
    }

    public function testStopsTheWorkerOfAQueueThatDropsOffTheList(): void
    {
        $manager = $this->manager(new FakeLauncher());
        $this->control->set(['bug-alice' => self::V1]);
        $manager->sync();
        $this->control->set([]);
        $manager->sync();

        self::assertSame([], $manager->versions());
        self::assertSame('bug-alice v1-bug stopped', \end($this->control->reports));
    }

    public function testStopsEveryWorkerAtOnceWhenRunIsStopped(): void
    {
        // Each Worker takes a second to stop.
        $manager = $this->manager(new FakeLauncher(1.0));
        $this->control->set(['bug-alice' => self::V1, 'bug-bob' => self::V1]);
        $started = null;
        $this->control->onCheck = static function (int $checks) use ($manager, &$started): void {
            if ($checks === 2) {
                $started = \microtime(true);
                $manager->stop();
            }
        };

        $manager->run();

        self::assertSame([], $manager->versions());
        self::assertCount(2, \array_filter($this->control->reports, static fn(string $r): bool => \str_ends_with($r, 'stopped')));
        // Both stop at the same time, well inside Docker's 10 s grace period.
        self::assertLessThan(1.8, \microtime(true) - $started);
    }

    public function testKillsTheWorkersAGracefulStopIsWaitingFor(): void
    {
        // Workers that never stop by themselves, and a second Ctrl-C
        // (killAll) as soon as the graceful stop starts waiting for them.
        $launcher = new FakeLauncher(\INF);
        $manager = $this->manager($launcher);
        $launcher->onWait = static fn() => $manager->killAll();
        $this->control->set(['bug-alice' => self::V1, 'bug-bob' => self::V2]);
        $manager->sync();

        $started = \microtime(true);
        $manager->stopAll();

        self::assertTrue($launcher->started['bug-alice']->killed, "alice's Worker was killed");
        self::assertTrue($launcher->started['bug-bob']->killed, "bob's Worker was killed");
        self::assertLessThan(1.0, \microtime(true) - $started, 'the stop did not wait out its deadline');
        self::assertSame([], $manager->versions());
    }

    public function testKeepsCheckingWhenTheApiFails(): void
    {
        $manager = $this->manager(new FakeLauncher());
        $this->control->failing = true;
        $this->control->onCheck = static function (int $checks) use ($manager): void {
            if ($checks === 2) {
                $manager->stop();
            }
        };

        $manager->run();

        self::assertSame(2, $this->control->checks);
        self::assertSame([], $manager->versions());
    }

    public function testRemovesAndReportsAWorkerThatStopsByItself(): void
    {
        $launcher = new FakeLauncher();
        $manager = $this->manager($launcher);
        $this->control->set(['bug-crash' => self::V1]);
        $manager->sync();

        $launcher->started['bug-crash']->crash();

        self::assertSame([], $manager->versions());
        self::assertSame(['bug-crash v1-bug started', 'bug-crash v1-bug stopped'], $this->control->reports);
        // The next check starts a new one on that queue.
        $manager->sync();
        self::assertSame(['bug-crash' => self::V1], $manager->versions());
        self::assertSame(
            ['bug-crash v1-bug started', 'bug-crash v1-bug stopped', 'bug-crash v1-bug started'],
            $this->control->reports,
        );
    }

    public function testNamesEachWorkerByItsVersionAndThisProcess(): void
    {
        $manager = new BugWorkerManager($this->control, new FakeLauncher(), new NullLogger(), '42@host');
        $this->control->set(['q1' => self::V1, 'q2' => self::V2]);
        $manager->sync();

        self::assertSame(['v1-bug@42@host', 'v2-fixed@42@host'], $this->control->identities);
    }

    /**
     * End to end: real RoadRunner Workers, started by the manager, against the
     * test server and the fake API.
     */
    public function testFinishesTheStuckTransferOnceTheFixedWorkerIsDeployed(): void
    {
        $api = new FakeServer();
        $pidFile = new BugWorkerPidFile(\tempnam(\sys_get_temp_dir(), 'pids'));
        $manager = $this->manager(new RoadRunnerLauncher(
            [\getenv('ROADRUNNER_BINARY') ?: 'rr', 'serve', '-c', '.rr.bug.yaml'],
            \dirname(__DIR__),
            ['BANKING_BACKEND_URL' => $api->url],
            $pidFile,
            \sys_get_temp_dir(),
        ));
        try {
            $queue = 'bug-alice-' . \bin2hex(\random_bytes(4));
            $this->control->set([$queue => self::V1]);
            $manager->sync();
            self::assertCount(1, $pidFile->pids(), 'the Worker is recorded in the PID file');

            $stub = $this->workflowClient->newUntypedWorkflowStub(
                TransferSettings::BUG_WORKFLOW_TYPE,
                WorkflowOptions::new()->withTaskQueue($queue)->withWorkflowExecutionTimeout(120),
            );
            $run = $this->workflowClient->start($stub, WorkflowTest::SMALL);

            // Stuck on the bug after the withdrawal: Running, its Workflow Task failing.
            $deadline = \microtime(true) + 30;
            while (!$this->taskFailed($run)) {
                self::assertLessThan($deadline, \microtime(true), 'the transfer did not get stuck on the bug');
                \usleep(200_000);
            }
            self::assertSame(WorkflowExecutionStatus::Running, $run->describe()->info->status);

            $this->control->set([$queue => self::V2]);
            $manager->sync();
            $result = $run->getResult('array', 60);

            self::assertNotEmpty($result['withdrawalId']);
            self::assertNotEmpty($result['depositId']);
            // The fixed Worker replayed validate and withdraw from history: neither ran again.
            $steps = [];
            foreach ($api->calls() as $call) {
                $body = \json_decode($call['body'], true);
                if (($body['status'] ?? '') === 'running') {
                    $steps[] = $body['step'];
                } elseif (\str_starts_with($call['path'], '/api/internal/bank/')) {
                    $steps[] = 'bank ' . \explode('/', $call['path'])[4];
                }
            }
            \sort($steps);
            self::assertSame(['bank deposit', 'bank withdraw', 'deposit', 'validate', 'withdraw'], $steps);
            // The old Worker stopped before the new one started.
            self::assertSame(
                ["{$queue} v1-bug started", "{$queue} v1-bug stopped", "{$queue} v2-fixed started"],
                $this->control->reports,
            );
        } finally {
            $manager->stopAll();
            $api->stop();
        }
        self::assertSame([], $pidFile->pids(), 'stopped Workers leave the PID file');
    }

    public function testStopsTheWorkersAnEarlierRunLeftBehind(): void
    {
        $pidFile = new BugWorkerPidFile(\tempnam(\sys_get_temp_dir(), 'pids'));
        // A leftover Worker, which ignores SIGTERM so the SIGKILL is needed too,
        // and another program that has the PID of a Worker that is long gone.
        $leftover = \proc_open(
            [\PHP_BINARY, '-r', 'pcntl_signal(SIGTERM, SIG_IGN); sleep(60);', '--', '.rr.bug.yaml'],
            [],
            $pipes,
        );
        $other = \proc_open([\PHP_BINARY, '-r', 'sleep(60);'], [], $pipes);
        try {
            $leftoverPid = \proc_get_status($leftover)['pid'];
            $otherPid = \proc_get_status($other)['pid'];
            $pidFile->add($leftoverPid);
            $pidFile->add($otherPid);
            \usleep(300_000); // Let PHP start and ignore SIGTERM.

            self::assertSame([$leftoverPid], $pidFile->stopLeftovers(0.5));

            $deadline = \microtime(true) + 5;
            while (\proc_get_status($leftover)['running'] && \microtime(true) < $deadline) {
                \usleep(20_000);
            }
            self::assertFalse(\proc_get_status($leftover)['running'], 'the leftover Worker was killed');
            self::assertTrue(\proc_get_status($other)['running'], 'the other program was left alone');
            self::assertSame([], $pidFile->pids());
        } finally {
            \proc_terminate($leftover, 9);
            \proc_terminate($other, 9);
        }
    }

    private function taskFailed(\Temporal\Workflow\WorkflowRunInterface $run): bool
    {
        foreach ($this->workflowClient->getWorkflowHistory($run->getExecution())->getEvents() as $event) {
            if ($event->getEventType() === EventType::EVENT_TYPE_WORKFLOW_TASK_FAILED) {
                return true;
            }
        }
        return false;
    }
}
