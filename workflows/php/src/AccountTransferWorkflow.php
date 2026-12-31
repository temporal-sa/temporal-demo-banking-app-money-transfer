<?php

declare(strict_types=1);

namespace Banking;

use Temporal\Common\SearchAttributes\SearchAttributeKey;
use Temporal\Exception\Failure\ActivityFailure;
use Temporal\Exception\Failure\ApplicationFailure;
use Temporal\Exception\Failure\CanceledFailure;
use Temporal\Workflow;
use Temporal\Workflow\ReturnType;
use Temporal\Workflow\SignalMethod;
use Temporal\Workflow\WorkflowInterface;
use Temporal\Workflow\WorkflowMethod;

/**
 * Moves money from one account to another. Every scenario but Bug in Workflow
 * runs it: the bank decides whether a step fails.
 */
#[WorkflowInterface]
final class AccountTransferWorkflow
{
    // This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
    // Settings: approval limit and Activity options
    private const APPROVAL_LIMIT = 1_000;
    private const APPROVAL_SECONDS = 30;

    /** @var TransferActivitiesInterface the Activities, called through Temporal */
    private object $activities;

    public function __construct()
    {
        $this->activities = Workflow::newActivityStub(
            TransferActivitiesInterface::class,
            TransferSettings::activityOptions(),
        );
    }

    #[WorkflowMethod(name: 'AccountTransferWorkflow')]
    #[ReturnType('array')]
    public function run(array $input): \Generator
    {
        $idempotencyKey = (yield Workflow::uuid4())->toString();

        // Validate
        self::setStep('Validate'); // Sets the Step Search Attribute for Temporal Advanced Visibility
        yield $this->activities->validate($input);

        // Large transfers wait for a bank employee's approval, before any money moves
        if ($input['amount'] > self::APPROVAL_LIMIT) {
            self::setStep('Approval');
            yield $this->activities->registerApproval($input);
            $decided = yield Workflow::awaitWithTimeout(self::APPROVAL_SECONDS, fn() => $this->approved !== null);
            if (!$decided) {
                yield $this->activities->removeApproval();
                $message = \sprintf('Approval not received within %d seconds', self::APPROVAL_SECONDS);
                throw Failures::plain(new ApplicationFailure($message, 'ApprovalTimeout', true));
            }
            if (!$this->approved) {
                $message = 'Transfer denied by a bank employee';
                throw Failures::plain(new ApplicationFailure($message, 'ApprovalDenied', true));
            }
        }

        // Withdraw
        self::setStep('Withdraw');
        $withdrawal = yield $this->activities->withdraw(BankRequest::from($input, $idempotencyKey));

        // Deposit, and undo the withdrawal if it fails for good
        self::setStep('Deposit');
        try {
            $deposit = yield $this->activities->deposit(BankRequest::to($input, $idempotencyKey));
        } catch (ActivityFailure $e) {
            if ($e->getPrevious() instanceof CanceledFailure) {
                throw $e;
            }
            yield $this->activities->undoWithdraw($withdrawal);
            throw Failures::plain(new ApplicationFailure(self::reason($e), 'DepositFailed', true));
        }

        // Send notification
        $result = ['withdrawalId' => $withdrawal['confirmationId'], 'depositId' => $deposit['confirmationId']];
        self::setStep('Send notification');
        yield $this->activities->sendNotification($result);
        return $result;
    }

    // A bank employee's decision arrives as a Signal. Helpers, including setStep, are below.
    private ?bool $approved = null; // null until a bank employee decides

    #[SignalMethod(name: 'approveTransfer')]
    public function approveTransfer(): void
    {
        $this->approved = true;
    }

    #[SignalMethod(name: 'denyTransfer')]
    public function denyTransfer(): void
    {
        $this->approved = false;
    }

    /**
     * Records the step in the Step Search Attribute, so it can be filtered on
     * in the Temporal UI.
     */
    private static function setStep(string $step): void
    {
        Workflow::upsertTypedSearchAttributes(SearchAttributeKey::forKeyword('Step')->valueSet($step));
    }

    /**
     * The bank's message inside an Activity failure, without the "activity
     * error" wrapping around it.
     */
    private static function reason(ActivityFailure $e): string
    {
        $cause = $e->getPrevious();
        return $cause instanceof ApplicationFailure ? $cause->getOriginalMessage() : $e->getMessage();
    }
}
