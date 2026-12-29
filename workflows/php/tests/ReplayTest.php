<?php

declare(strict_types=1);

namespace Banking\Tests;

use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;
use Temporal\Api\History\V1\History;
use Temporal\Testing\Replay\WorkflowReplayer;

/**
 * Replays real transfer histories through the current code: a happy path,
 * API Downtime, an approved and a timed-out approval, and Invalid Account. A
 * change that would break transfers already running fails here. After a
 * deliberate change to the Workflow, record new ones: run each scenario with
 * `make demo WORKER=php`, then
 * `temporal workflow show -w <workflow_id> -o json > tests/testdata/histories/<name>.json`.
 *
 * The test Worker runs AccountTransferWorkflow on MoneyTransfer, the queue
 * these were recorded on.
 */
final class ReplayTest extends TestCase
{
    private static function saved(string $name): History
    {
        $history = new History();
        $history->mergeFromJsonString(\file_get_contents(__DIR__ . "/testdata/histories/{$name}.json"), true);
        return $history;
    }

    #[DataProvider('names')]
    public function testReplaysTheSavedHistory(string $name): void
    {
        (new WorkflowReplayer())->replayHistory(self::saved($name));
        $this->addToAssertionCount(1);
    }

    public static function names(): array
    {
        return \array_combine(
            $names = ['happy', 'downtime', 'approved', 'timeout', 'invalid'],
            \array_map(static fn(string $name): array => [$name], $names),
        );
    }

    /**
     * bug-stuck.json is a Bug in Workflow transfer recorded while stuck on the
     * bug: validate and withdraw done, its Workflow Task failing. "Deploy code
     * fix" depends on version 2 replaying it.
     */
    public function testReplaysASavedTransferStuckOnTheBugWithTheFix(): void
    {
        WorkflowTest::replayOn(Fixtures::BUG_V2, self::saved('bug-stuck'));
        $this->addToAssertionCount(1);
    }
}
