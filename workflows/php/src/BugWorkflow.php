<?php

declare(strict_types=1);

// The Bug in Workflow scenario's Workflow, in two versions that both register
// under the same Workflow Type, each on its own Worker.

namespace Banking;

use Temporal\Workflow;
use Temporal\Workflow\ReturnType;
use Temporal\Workflow\WorkflowInterface;
use Temporal\Workflow\WorkflowMethod;

/**
 * Version 1 of the Bug in Workflow code, with the bug. Version 2,
 * AccountTransferWorkflowRecoverableFailureFixed, is the fix that "Deploy code
 * fix" runs.
 */
#[WorkflowInterface]
final class AccountTransferWorkflowRecoverableFailure
{
    // SIMULATE_BUG is the bug. To fix it by hand instead, set this to false and
    // restart the Worker: the stuck transfer carries on from where it stopped.
    public const SIMULATE_BUG = true;

    /** @var TransferActivitiesInterface the Activities, called through Temporal */
    private object $activities;

    public function __construct()
    {
        $this->activities = Workflow::newActivityStub(
            TransferActivitiesInterface::class,
            TransferSettings::activityOptions(),
        );
    }

    #[WorkflowMethod(name: 'AccountTransferWorkflowRecoverableFailure')]
    #[ReturnType('array')]
    public function run(array $input): \Generator
    {
        $idempotencyKey = (yield Workflow::uuid4())->toString();

        yield $this->activities->validate($input);
        $withdrawal = yield $this->activities->withdraw(
            BankRequest::from($input, $idempotencyKey),
        );

        // A PHP \Error fails the Workflow Task, not the Workflow, so the transfer
        // stays Running and Temporal retries the task until the code is fixed.
        // (A PHP \Exception would fail the Workflow.)
        if (self::SIMULATE_BUG) {
            throw new \Error('Simulated bug - fix me!');
        }

        $deposit = yield $this->activities->deposit(BankRequest::to($input, $idempotencyKey));
        $result = [
            'withdrawalId' => $withdrawal['confirmationId'],
            'depositId' => $deposit['confirmationId'],
        ];
        yield $this->activities->sendNotification($result);
        return $result;
    }
}

/**
 * Version 2 of the Bug in Workflow code: the same Workflow with the bug
 * removed. "Deploy code fix" runs it in a new Worker on the stuck transfer's
 * Task Queue. The new Worker replays the transfer's history (validate,
 * withdraw), which matches this code, and carries on with the deposit.
 */
#[WorkflowInterface]
final class AccountTransferWorkflowRecoverableFailureFixed
{
    /** @var TransferActivitiesInterface the Activities, called through Temporal */
    private object $activities;

    public function __construct()
    {
        $this->activities = Workflow::newActivityStub(
            TransferActivitiesInterface::class,
            TransferSettings::activityOptions(),
        );
    }

    #[WorkflowMethod(name: 'AccountTransferWorkflowRecoverableFailure')]
    #[ReturnType('array')]
    public function run(array $input): \Generator
    {
        $idempotencyKey = (yield Workflow::uuid4())->toString();

        yield $this->activities->validate($input);
        $withdrawal = yield $this->activities->withdraw(
            BankRequest::from($input, $idempotencyKey),
        );

        $deposit = yield $this->activities->deposit(BankRequest::to($input, $idempotencyKey));
        $result = [
            'withdrawalId' => $withdrawal['confirmationId'],
            'depositId' => $deposit['confirmationId'],
        ];
        yield $this->activities->sendNotification($result);
        return $result;
    }
}
