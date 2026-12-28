<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\Failures;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;
use Temporal\DataConverter\DataConverter;
use Temporal\Exception\Failure\ApplicationFailure;
use Temporal\Exception\Failure\FailureConverter;

/** The failure that Temporal receives for an ApplicationFailure. */
final class FailuresTest extends TestCase
{
    #[DataProvider('failures')]
    public function testSendsThePlainMessageWithTheTypeAndNonRetryable(string $type, bool $nonRetryable): void
    {
        $e = Failures::plain(new ApplicationFailure('Account is invalid', $type, $nonRetryable));

        // What the SDK sends when the Workflow or Activity throws $e.
        $sent = FailureConverter::mapExceptionToFailure($e, DataConverter::createDefault());

        self::assertSame('Account is invalid', $sent->getMessage());
        self::assertSame($type, $sent->getApplicationFailureInfo()->getType());
        self::assertSame($nonRetryable, $sent->getApplicationFailureInfo()->getNonRetryable());
        self::assertSame($type, $e->getType());
        self::assertSame($nonRetryable, $e->isNonRetryable());
    }

    public static function failures(): array
    {
        return ['not retried' => ['DepositFailed', true], 'retried' => ['BankUnavailable', false]];
    }

    public function testWithoutItTheSdkAddsTheTypeAndFlags(): void
    {
        // If an SDK update stops adding them, Failures::plain is no longer needed.
        $sent = FailureConverter::mapExceptionToFailure(
            new ApplicationFailure('Account is invalid', 'DepositFailed', true),
            DataConverter::createDefault(),
        );

        self::assertSame("DepositFailed: Account is invalid\n\nnonRetryable=true", $sent->getMessage());
    }
}
