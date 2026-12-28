<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\TransferSettings;
use PHPUnit\Framework\Attributes\DataProvider;
use Temporal\Api\Enums\V1\EventType;
use Temporal\Api\History\V1\History;
use Temporal\Api\History\V1\HistoryEvent;
use Temporal\Client\WorkflowOptions;
use Temporal\Client\WorkflowStubInterface;
use Temporal\Exception\Client\WorkflowFailedException;
use Temporal\Exception\Failure\ApplicationFailure;
use Temporal\Testing\Replay\WorkflowReplayer;
use Temporal\Testing\WorkflowTestCase;
use Temporal\Workflow\WorkflowExecutionStatus;
use Temporal\Workflow\WorkflowRunInterface;

/**
 * Workflow tests on Temporal's time-skipping test server, with the test
 * Worker in tests/worker.test.php.
 */
final class WorkflowTest extends WorkflowTestCase
{
    public const SMALL = ['amount' => 100, 'fromAccount' => 'ACC-001', 'toAccount' => 'ACC-002'];
    public const LARGE = ['amount' => 5000, 'fromAccount' => 'ACC-001', 'toAccount' => 'ACC-002'];

    /** Starts a transfer on the test Worker's queue. */
    private function start(
        string $taskQueue,
        array $input,
        string $type = 'AccountTransferWorkflow',
        ?string $workflowId = null,
    ): array {
        $stub = $this->workflowClient->newUntypedWorkflowStub(
            $type,
            WorkflowOptions::new()
                ->withTaskQueue($taskQueue)
                ->withWorkflowId($workflowId ?? 'transfer-' . \bin2hex(\random_bytes(8)))
                ->withWorkflowExecutionTimeout(120),
        );
        $run = $this->workflowClient->start($stub, $input);
        return [$stub, $run];
    }

    /** @return list<HistoryEvent> */
    private function events(WorkflowRunInterface $run): array
    {
        return \iterator_to_array(
            $this->workflowClient->getWorkflowHistory($run->getExecution())->getEvents(),
            false,
        );
    }

    /**
     * The Activities the Workflow scheduled, in order, with their input.
     *
     * @return list<array{string, mixed}>
     */
    private function scheduled(WorkflowRunInterface $run): array
    {
        $activities = [];
        foreach ($this->events($run) as $event) {
            if ($event->getEventType() === EventType::EVENT_TYPE_ACTIVITY_TASK_SCHEDULED) {
                $attributes = $event->getActivityTaskScheduledEventAttributes();
                $payloads = $attributes->getInput()?->getPayloads();
                $input = $payloads !== null && \count($payloads) > 0 ? \json_decode($payloads[0]->getData(), true) : null;
                $activities[] = [$attributes->getActivityType()->getName(), $input];
            }
        }
        return $activities;
    }

    /** @return list<string> */
    private function activities(WorkflowRunInterface $run): array
    {
        return \array_column($this->scheduled($run), 0);
    }

    private static function waitFor(string $what, callable $condition, float $timeout = 15): void
    {
        $deadline = \microtime(true) + $timeout;
        while (!$condition()) {
            if (\microtime(true) > $deadline) {
                self::fail("Timed out waiting for {$what}");
            }
            \usleep(100_000);
        }
    }

    /** The ApplicationFailure a Workflow failed with. */
    private static function failureOf(WorkflowRunInterface $run): ApplicationFailure
    {
        try {
            $run->getResult('array', 60);
        } catch (WorkflowFailedException $e) {
            self::assertInstanceOf(ApplicationFailure::class, $e->getPrevious());
            return $e->getPrevious();
        }
        self::fail('The Workflow did not fail');
    }

    /** Runs $body with time skipping held, so a timer doesn't fire while the test acts. */
    private function withoutTimeSkipping(callable $body): mixed
    {
        $this->testingService->lockTimeSkipping();
        try {
            return $body();
        } finally {
            $this->testingService->unlockTimeSkipping();
        }
    }

    public function testRunsEachStepInOrder(): void
    {
        [, $run] = $this->start(Fixtures::FAKES, self::SMALL);

        self::assertSame(['withdrawalId' => 'CONF-W', 'depositId' => 'CONF-D'], $run->getResult('array', 30));
        self::assertSame(['Validate', 'Withdraw', 'Deposit', 'SendNotification'], $this->activities($run));
    }

    public function testWaitsForApprovalOnALargeTransferBeforeItWithdraws(): void
    {
        $run = $this->withoutTimeSkipping(function (): WorkflowRunInterface {
            [$stub, $run] = $this->start(Fixtures::FAKES, self::LARGE);
            self::waitFor('the approval to be registered', fn() => \in_array('RegisterApproval', $this->activities($run), true));
            \usleep(500_000);
            self::assertSame(['Validate', 'RegisterApproval'], $this->activities($run), 'Activities ran while waiting');
            $stub->signal('approveTransfer');
            return $run;
        });
        $run->getResult('array', 30);

        self::assertSame(
            ['Validate', 'RegisterApproval', 'Withdraw', 'Deposit', 'SendNotification'],
            $this->activities($run),
        );
    }

    public function testFailsAnApprovalTimeoutBeforeAnyMoneyMoves(): void
    {
        // Time skipping fires the 30-second timer at once.
        [, $run] = $this->start(Fixtures::FAKES, self::LARGE);
        $failure = self::failureOf($run);

        self::assertSame('ApprovalTimeout', $failure->getType());
        self::assertTrue($failure->isNonRetryable());
        self::assertSame(['Validate', 'RegisterApproval', 'RemoveApproval'], $this->activities($run));
    }

    public function testFailsADeniedTransferAtOnceBeforeAnyMoneyMoves(): void
    {
        $run = $this->withoutTimeSkipping(function (): WorkflowRunInterface {
            [$stub, $run] = $this->start(Fixtures::FAKES, self::LARGE);
            self::waitFor('the approval to be registered', fn() => \in_array('RegisterApproval', $this->activities($run), true));
            $stub->signal('denyTransfer');
            return $run;
        });
        $failure = self::failureOf($run);

        self::assertSame('ApprovalDenied', $failure->getType());
        self::assertSame('Transfer denied by a bank employee', $failure->getOriginalMessage());
        // No RemoveApproval: the transfer ended on the denial, not on the timeout.
        self::assertSame(['Validate', 'RegisterApproval'], $this->activities($run));
    }

    public function testUndoesTheWithdrawalWhenTheDepositFails(): void
    {
        [, $run] = $this->start(Fixtures::FAKES, ['toAccount' => FakeActivities::INVALID_ACCOUNT] + self::SMALL);
        $failure = self::failureOf($run);

        self::assertSame('DepositFailed', $failure->getType());
        // The bank's own words, without the type or flags the PHP SDK would add.
        self::assertSame('Account is invalid', $failure->getOriginalMessage());
        self::assertTrue($failure->isNonRetryable());
        $scheduled = $this->scheduled($run);
        self::assertSame(['Validate', 'Withdraw', 'Deposit', 'UndoWithdraw'], \array_column($scheduled, 0));
        self::assertSame(['confirmationId' => 'CONF-W'], $scheduled[3][1], "the undo was given the withdrawal's confirmation");
    }

    public function testDoesntUndoTheWithdrawalWhenTheTransferIsCancelledDuringTheDeposit(): void
    {
        [$stub, $run] = $this->start(Fixtures::CANCEL, ['toAccount' => FakeActivities::HANGING_ACCOUNT] + self::SMALL);
        self::waitFor('the deposit to start', fn() => \in_array('Deposit', $this->activities($run), true));
        \usleep(500_000);

        $stub->cancel();
        try {
            $run->getResult('array', 30);
            self::fail('The Workflow did not end with the cancellation');
        } catch (WorkflowFailedException) {
        }

        self::assertSame(WorkflowExecutionStatus::Canceled, $run->describe()->info->status);
        // A cancellation isn't a deposit failure, so nothing is undone.
        self::assertNotContains('UndoWithdraw', $this->activities($run));
    }

    public function testGivesTheWithdrawalAndTheDepositTheSameIdempotencyKey(): void
    {
        [, $run] = $this->start(Fixtures::FAKES, self::SMALL);
        $run->getResult('array', 30);

        $keys = [];
        foreach ($this->scheduled($run) as [$type, $input]) {
            if ($type === 'Withdraw' || $type === 'Deposit') {
                $keys[] = $input['idempotencyKey'];
            }
        }
        self::assertCount(2, $keys);
        self::assertNotEmpty($keys[0]);
        self::assertSame($keys[0], $keys[1]);
    }

    /** A whole amount, which JSON sends as an integer, and an amount with decimals both go through. */
    #[DataProvider('amounts')]
    public function testMovesWholeAndDecimalAmounts(int|float $amount): void
    {
        $workflowId = 'transfer-amount-' . \bin2hex(\random_bytes(4));
        [, $run] = $this->start(Fixtures::REAL, ['amount' => $amount] + self::SMALL, workflowId: $workflowId);

        $result = $run->getResult('array', 30);

        self::assertNotEmpty($result['withdrawalId']);
        self::assertNotEmpty($result['depositId']);
        $sent = \array_map(
            static fn(array $call): mixed => \json_decode($call['body'], true)['amount'],
            \array_values(\array_filter(Fixtures::$api->bankCalls(), static fn(array $c): bool => \str_ends_with($c['path'], "/{$workflowId}"))),
        );
        self::assertSame([$amount, $amount], $sent);
    }

    public static function amounts(): array
    {
        return ['whole' => [100], 'decimal' => [100.5]];
    }

    /** Between them these cases run every Activity for real: a happy path, an approval that times out, and a deposit that fails and is undone. */
    #[DataProvider('callbackCases')]
    public function testSendsTheWorkflowIdWithEveryCallback(string $name, array $input): void
    {
        $workflowId = "transfer-7f3a-{$name}-" . \bin2hex(\random_bytes(4));
        // The tests run one at a time, so every call from here on is this transfer's.
        $before = \count(Fixtures::$api->calls());
        [, $run] = $this->start(Fixtures::REAL, $input, workflowId: $workflowId);
        if ($name === 'timeout') {
            // Fast-forward the test server past the 30-second approval wait.
            self::waitFor('the approval to be registered', fn() => \in_array('RegisterApproval', $this->activities($run), true));
            $this->testingService->unlockTimeSkippingWithSleep(31);
        }
        try {
            $run->getResult('array', 60);
        } catch (WorkflowFailedException) {
        }

        $seen = [];
        foreach (\array_slice(Fixtures::$api->calls(), $before) as $call) {
            if ($call['method'] === 'POST' && $call['path'] === '/api/internal/events') {
                $event = \json_decode($call['body'], true);
                self::assertSame($workflowId, $event['workflow_id'], "{$event['step']}/{$event['status']} event");
                $key = 'event';
            } elseif (\str_starts_with($call['path'], '/api/internal/pending-approvals/')) {
                $key = "{$call['method']} approval";
                self::assertSame("/api/internal/pending-approvals/{$workflowId}", $call['path']);
            } elseif (\str_starts_with($call['path'], '/api/internal/bank/')) {
                $key = 'bank';
                self::assertStringEndsWith("/{$workflowId}", $call['path']);
            } else {
                self::fail("unexpected callback {$call['method']} {$call['path']}");
            }
            $seen[$key] = ($seen[$key] ?? 0) + 1;
        }

        self::assertGreaterThan(0, $seen['event'] ?? 0, 'the Workflow sent events');
        if ($name === 'timeout') {
            self::assertSame(1, $seen['POST approval'] ?? 0, 'one approval registered');
            self::assertSame(1, $seen['DELETE approval'] ?? 0, 'one approval removed');
        }
        if ($name === 'rejected') {
            self::assertSame(3, $seen['bank'] ?? 0, 'a withdraw, a deposit and an undo at the bank');
        }
    }

    public static function callbackCases(): array
    {
        return [
            'happy' => ['happy', self::SMALL],
            'timeout' => ['timeout', self::LARGE],
            'rejected' => ['rejected', ['toAccount' => 'ACC-999'] + self::SMALL],
        ];
    }

    public function testBugStopsTheTransferAfterTheWithdrawalAndTheFixReplaysIt(): void
    {
        [$stub, $run] = $this->start(Fixtures::BUG_V1, self::SMALL, TransferSettings::BUG_WORKFLOW_TYPE);
        $taskFailed = function () use ($run): ?HistoryEvent {
            foreach ($this->events($run) as $event) {
                if ($event->getEventType() === EventType::EVENT_TYPE_WORKFLOW_TASK_FAILED) {
                    return $event;
                }
            }
            return null;
        };

        // A PHP \Error fails the Workflow Task, not the Workflow.
        self::waitFor('the Workflow Task to fail', fn() => $taskFailed() !== null);
        self::assertSame(WorkflowExecutionStatus::Running, $run->describe()->info->status);
        self::assertStringStartsWith(
            'Simulated bug - fix me!',
            $taskFailed()->getWorkflowTaskFailedEventAttributes()->getFailure()->getMessage(),
        );
        self::assertSame(['Validate', 'Withdraw'], $this->activities($run));

        $history = $this->workflowClient->getWorkflowHistory($run->getExecution())->getHistory();
        $stub->terminate('test done');

        // Version 2 makes the same commands as version 1 up to the bug, so it
        // can carry on with the stuck transfer. The test Worker runs version 2
        // on its own queue, so the history moves to that queue.
        self::replayOn(Fixtures::BUG_V2, $history);
        $this->addToAssertionCount(1);
    }

    /** Replays a history on the test Worker's Workflows for this Task Queue. */
    public static function replayOn(string $taskQueue, History $history): void
    {
        $history->getEvents()[0]->getWorkflowExecutionStartedEventAttributes()->getTaskQueue()->setName($taskQueue);
        (new WorkflowReplayer())->replayHistory($history);
    }
}
