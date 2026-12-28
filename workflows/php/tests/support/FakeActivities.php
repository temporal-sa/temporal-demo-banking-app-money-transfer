<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\Failures;
use Banking\TransferActivitiesInterface;
use Temporal\Activity;
use Temporal\Exception\Failure\ApplicationFailure;

/**
 * Stands in for the Activities, under the same Activity Types, without any
 * HTTP. The tests read which ones ran, in order and with what input, from the
 * Workflow's history.
 *
 * The receiving account picks what the deposit does:
 * - ACC-999: the bank rejects it, as the fake bank does;
 * - ACC-HANG: it heartbeats until the Activity is cancelled;
 * - any other: it works.
 */
final class FakeActivities implements TransferActivitiesInterface
{
    public const INVALID_ACCOUNT = 'ACC-999';
    public const HANGING_ACCOUNT = 'ACC-HANG';

    public function validate(array $input): void {}

    public function withdraw(array $request): array
    {
        return ['confirmationId' => 'CONF-W'];
    }

    public function deposit(array $request): array
    {
        if ($request['account'] === self::HANGING_ACCOUNT) {
            // Activity::heartbeat throws once the Activity is cancelled.
            $deadline = \microtime(true) + 30;
            while (\microtime(true) < $deadline) {
                Activity::heartbeat('waiting');
                \usleep(100_000);
            }
        }
        if ($request['account'] === self::INVALID_ACCOUNT) {
            // As TransferActivities does, so the Workflow gets the bank's words.
            throw Failures::plain(new ApplicationFailure('Account is invalid', 'BankRejected', true));
        }
        return ['confirmationId' => 'CONF-D'];
    }

    public function undoWithdraw(array $withdrawal): array
    {
        return ['confirmationId' => 'CONF-U'];
    }

    public function sendNotification(array $result): void {}

    public function registerApproval(array $input): void {}

    public function removeApproval(): void {}
}
