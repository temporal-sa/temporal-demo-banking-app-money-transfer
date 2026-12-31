<?php

declare(strict_types=1);

namespace Banking;

use Temporal\Activity;
use Temporal\Exception\Failure\ApplicationFailure;

/**
 * The money transfer Activities. They call the bank, and report each step to
 * the app's server so the browser can show it.
 *
 * The Worker registers one instance, so every Activity in a worker process
 * shares the same API and bank clients and their open connections.
 */
class TransferActivities implements TransferActivitiesInterface
{
    /**
     * The attempt count the browser shows next to a retrying step. Activities
     * themselves have no attempt limit.
     */
    public const EVENT_MAX_ATTEMPTS = 10;

    public function __construct(
        private readonly BackendClient $backend,
        private readonly BankClient $bank,
    ) {}

    public function validate(array $input): void
    {
        $id = $this->workflowId();
        $this->backend->emit($id, 'validate', 'running');
        $this->pause(1);
        $this->backend->emit(
            $id,
            'validate',
            'completed',
            detail: "Validated: {$input['fromAccount']} -> {$input['toAccount']}",
        );
    }

    public function withdraw(array $request): array
    {
        $id = $this->workflowId();
        $attempt = $this->attempt();
        $this->backend->emit($id, 'withdraw', 'running', $attempt, self::EVENT_MAX_ATTEMPTS);
        try {
            $confirmationId = $this->bank->withdraw($id, $request, $attempt);
        } catch (BankError $e) {
            throw $this->failed($id, 'withdraw', $attempt, $e);
        }
        $this->backend->emit(
            $id,
            'withdraw',
            'completed',
            detail: \sprintf('Withdrawn $%.2f (%s)', $request['amount'], $confirmationId),
        );
        return ['confirmationId' => $confirmationId];
    }

    public function deposit(array $request): array
    {
        $id = $this->workflowId();
        $attempt = $this->attempt();
        $this->backend->emit($id, 'deposit', 'running', $attempt, self::EVENT_MAX_ATTEMPTS);
        try {
            $confirmationId = $this->bank->deposit($id, $request, $attempt);
        } catch (BankError $e) {
            throw $this->failed($id, 'deposit', $attempt, $e);
        }
        $this->backend->emit(
            $id,
            'deposit',
            'completed',
            detail: \sprintf('Deposited $%.2f (%s)', $request['amount'], $confirmationId),
        );
        return ['confirmationId' => $confirmationId];
    }

    public function undoWithdraw(array $withdrawal): array
    {
        $id = $this->workflowId();
        $attempt = $this->attempt();
        $withdrawalId = (string) $withdrawal['confirmationId'];
        $this->backend->emit($id, 'undo_withdraw', 'running');
        try {
            $confirmationId = $this->bank->undoWithdraw($id, $withdrawalId, $attempt);
        } catch (BankError $e) {
            throw $this->failed($id, 'undo_withdraw', $attempt, $e);
        }
        $this->backend->emit(
            $id,
            'undo_withdraw',
            'completed',
            detail: "Withdrawal {$withdrawalId} reversed ({$confirmationId})",
        );
        return ['confirmationId' => $confirmationId];
    }

    public function sendNotification(array $result): void
    {
        $this->pause(1);
        $this->backend->emit(
            $this->workflowId(),
            'send_notification_success',
            'completed',
            detail: "Customer notified: Transfer completed successfully! Confirmation {$result['depositId']}",
        );
    }

    public function registerApproval(array $input): void
    {
        $id = $this->workflowId();
        $this->backend->emit($id, 'approval_wait', 'running', detail: 'Awaiting bank employee approval...');
        $this->backend->registerApproval($id, $input);
    }

    public function removeApproval(): void
    {
        $id = $this->workflowId();
        $this->backend->removeApproval($id);
        $this->backend->emit(
            $id,
            'approval_wait',
            'failed',
            detail: 'Approval timed out — transfer denied automatically',
        );
    }

    /** The transfer's Workflow ID, which every callback to the API carries. */
    protected function workflowId(): string
    {
        $id = (string) Activity::getInfo()->workflowExecution?->getID();
        if ($id === '') {
            throw Failures::plain(
                new ApplicationFailure('These Activities run only from a transfer Workflow', 'NoWorkflow', true),
            );
        }
        return $id;
    }

    protected function attempt(): int
    {
        return Activity::getInfo()->attempt;
    }

    /**
     * Stands in for work that takes a while. A Workflow cancel doesn't reach
     * these Activities, because they don't heartbeat.
     */
    protected function pause(int $seconds): void
    {
        \sleep($seconds);
    }

    /**
     * Reports the bank's refusal to the browser and turns it into an Activity
     * failure. Temporal retries a 5xx, such as an outage, and doesn't retry a
     * 4xx, such as an invalid account, so the Workflow can undo what's done.
     */
    private function failed(string $id, string $step, int $attempt, BankError $e): ApplicationFailure
    {
        if (!$e->retryable()) {
            $this->backend->emit($id, $step, 'failed', error: $e->getMessage());
            return Failures::plain(new ApplicationFailure($e->getMessage(), 'BankRejected', true));
        }
        $this->backend->emit($id, $step, 'retrying', $attempt, self::EVENT_MAX_ATTEMPTS, $e->getMessage());
        return Failures::plain(new ApplicationFailure($e->getMessage(), 'BankUnavailable', false));
    }
}
