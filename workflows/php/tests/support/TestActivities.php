<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\TransferActivities;

/** The real Activities, outside a Worker: a fixed Workflow ID and attempt. */
final class TestActivities extends TransferActivities
{
    public const WORKFLOW_ID = 'transfer-1';

    protected function workflowId(): string
    {
        return self::WORKFLOW_ID;
    }

    protected function attempt(): int
    {
        return 1;
    }
}
