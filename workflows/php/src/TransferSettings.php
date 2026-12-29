<?php

declare(strict_types=1);

namespace Banking;

use Temporal\Activity\ActivityOptions;

/**
 * Settings that the Workflows and the Worker share. They live here, not in a
 * Workflow class, so no Workflow class depends on another.
 */
final class TransferSettings
{
    /** The Task Queue of the main Worker when TEMPORAL_TASK_QUEUE is not set. */
    public const TASK_QUEUE = 'MoneyTransfer';

    /** The Workflow Type of the Bug in Workflow scenario. Both of its versions run under it. */
    public const BUG_WORKFLOW_TYPE = 'AccountTransferWorkflowRecoverableFailure';

    /** The Bug in Workflow code versions: v1 has the bug, v2 has the fix. */
    public const BUG_VERSION = 'v1';
    public const FIXED_VERSION = 'v2';

    /** Every Activity's options. */
    public static function activityOptions(): ActivityOptions
    {
        return ActivityOptions::new()->withStartToCloseTimeout(5);
    }
}
