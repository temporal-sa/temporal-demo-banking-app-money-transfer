<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\BackendClient;
use Banking\BankClient;
use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;
use Psr\Log\NullLogger;
use Temporal\DataConverter\DataConverter;
use Temporal\Exception\Failure\ApplicationFailure;
use Temporal\Exception\Failure\FailureConverter;

/** Activity and bank client tests against a fake API and bank. */
final class ActivitiesTest extends TestCase
{
    /** The StartToClose timeout the Workflow gives each Activity, in seconds. */
    private const ACTIVITY_TIMEOUT = 5.0;
    private const DEPOSIT = ['account' => 'ACC-002', 'amount' => 100, 'idempotencyKey' => 'key-1'];

    /** @var list<FakeServer> */
    private array $servers = [];

    protected function tearDown(): void
    {
        foreach ($this->servers as $server) {
            $server->stop();
        }
    }

    private function server(array $rules = []): FakeServer
    {
        return $this->servers[] = new FakeServer($rules);
    }

    /** A bank that answers every bank call with this status and body, and every other call with 200. */
    private function bankReplying(int $status, string $body): FakeServer
    {
        return $this->server(['bank' => [['status' => $status, 'body' => $body]]]);
    }

    private function activitiesFor(string $url, ?\Psr\Log\LoggerInterface $logger = null): TestActivities
    {
        return new TestActivities(new BackendClient($url, $logger ?? new NullLogger()), new BankClient($url));
    }

    /** The ApplicationFailure the call failed with. */
    private static function failureOf(callable $call): ApplicationFailure
    {
        try {
            $call();
        } catch (ApplicationFailure $e) {
            return $e;
        }
        self::fail('The Activity did not fail');
    }

    public function testReturnsTheBanksConfirmationIdForADeposit(): void
    {
        $bank = $this->bankReplying(200, '{"status":"ok","confirmation_id":"CONF-D"}');

        self::assertSame(['confirmationId' => 'CONF-D'], $this->activitiesFor($bank->url)->deposit(self::DEPOSIT));

        $call = $bank->bankCalls()[0];
        self::assertSame('/api/internal/bank/deposit/' . TestActivities::WORKFLOW_ID, $call['path']);
        self::assertSame(
            ['account' => 'ACC-002', 'amount' => 100, 'idempotency_key' => 'key-1', 'attempt' => 1],
            \json_decode($call['body'], true),
        );
    }

    /** A whole amount and an amount with decimals both go to the bank as they came. */
    #[DataProvider('amounts')]
    public function testSendsWholeAndDecimalAmounts(int|float $amount, string $detail): void
    {
        $api = $this->server();

        $this->activitiesFor($api->url)->withdraw(['account' => 'ACC-001', 'amount' => $amount, 'idempotencyKey' => 'k']);

        self::assertSame($amount, \json_decode($api->bankCalls()[0]['body'], true)['amount']);
        $completed = \array_values(\array_filter(
            \array_map(static fn(array $c): array => \json_decode($c['body'], true), $api->calls()),
            static fn(array $body): bool => ($body['status'] ?? '') === 'completed',
        ));
        self::assertStringStartsWith($detail, $completed[0]['detail']);
    }

    public static function amounts(): array
    {
        return ['whole' => [100, 'Withdrawn $100.00'], 'decimal' => [100.5, 'Withdrawn $100.50']];
    }

    public function testSendsTheWithdrawalsConfirmationIdWithAnUndo(): void
    {
        $bank = $this->bankReplying(200, '{"status":"ok","confirmation_id":"CONF-U"}');

        $this->activitiesFor($bank->url)->undoWithdraw(['confirmationId' => 'CONF-W']);

        $call = $bank->bankCalls()[0];
        self::assertSame('/api/internal/bank/undo-withdraw/' . TestActivities::WORKFLOW_ID, $call['path']);
        $sent = \json_decode($call['body'], true);
        self::assertSame('CONF-W', $sent['withdrawal_id']);
        self::assertSame('CONF-W', $sent['idempotency_key']);
    }

    public function testRetriesABankOutage(): void
    {
        $bank = $this->bankReplying(503, '{"detail":"Bank API unavailable"}');

        $failure = self::failureOf(fn() => $this->activitiesFor($bank->url)->deposit(self::DEPOSIT));

        self::assertFalse($failure->isNonRetryable());
        self::assertSame('BankUnavailable', $failure->getType());
        self::assertSame('Bank API unavailable', $failure->getOriginalMessage());
    }

    public function testDoesntRetryAnInvalidAccount(): void
    {
        $bank = $this->bankReplying(422, '{"detail":"Account is invalid"}');

        $failure = self::failureOf(fn() => $this->activitiesFor($bank->url)->deposit(self::DEPOSIT));

        self::assertTrue($failure->isNonRetryable());
        self::assertSame('BankRejected', $failure->getType());
        self::assertSame('Account is invalid', $failure->getOriginalMessage());
        // What Temporal receives: the bank's words only.
        self::assertSame(
            'Account is invalid',
            FailureConverter::mapExceptionToFailure($failure, DataConverter::createDefault())->getMessage(),
        );
    }

    public function testFailsByTheStatusWhenTheReplyIsntJson(): void
    {
        $bank = $this->bankReplying(502, '<html>Bad Gateway</html>');

        $failure = self::failureOf(fn() => $this->activitiesFor($bank->url)->withdraw(self::DEPOSIT));

        self::assertFalse($failure->isNonRetryable());
        self::assertSame('The bank refused the withdraw', $failure->getOriginalMessage());
    }

    public function testRetriesARequestTimeoutAndARateLimit(): void
    {
        foreach ([408, 429] as $status) {
            $bank = $this->bankReplying($status, '{"detail":"Slow down"}');

            $failure = self::failureOf(fn() => $this->activitiesFor($bank->url)->withdraw(self::DEPOSIT));

            self::assertFalse($failure->isNonRetryable(), (string) $status);
        }
    }

    public function testRetriesASuccessWithoutAConfirmationId(): void
    {
        $bank = $this->bankReplying(200, '{"status":"ok"}');

        $failure = self::failureOf(fn() => $this->activitiesFor($bank->url)->withdraw(self::DEPOSIT));

        self::assertFalse($failure->isNonRetryable());
        self::assertSame("The bank's reply had no confirmation ID", $failure->getOriginalMessage());
    }

    public function testRetriesWhenTheBackendUrlIsntSet(): void
    {
        $failure = self::failureOf(fn() => $this->activitiesFor('')->withdraw(self::DEPOSIT));

        self::assertFalse($failure->isNonRetryable());
    }

    public function testReadsAtMost1MbOfAReplyAndStillWorksAfter(): void
    {
        $huge = '{"confirmation_id":"' . \str_repeat('x', 2 << 20) . '"}';
        $bank = $this->server(['bank' => [
            ['status' => 200, 'body' => $huge],
            ['status' => 200, 'body' => '{"status":"ok","confirmation_id":"CONF-2"}'],
        ]]);
        $activities = $this->activitiesFor($bank->url);

        // The cut-off reply isn't JSON, so it has no confirmation ID: retryable.
        $failure = self::failureOf(fn() => $activities->withdraw(self::DEPOSIT));
        self::assertFalse($failure->isNonRetryable());
        self::assertSame(['confirmationId' => 'CONF-2'], $activities->withdraw(self::DEPOSIT));
    }

    public function testReusesConnections(): void
    {
        $api = $this->server();
        $activities = $this->activitiesFor($api->url);

        for ($i = 0; $i < 3; ++$i) {
            $activities->withdraw(self::DEPOSIT);
        }

        // Two clients (API and bank), each reusing one connection.
        $calls = $api->calls();
        self::assertCount(9, $calls);
        self::assertCount(2, \array_unique(\array_column($calls, 'port')));
    }

    public function testLogsAnErrorStatusFromTheApiAndStillSucceeds(): void
    {
        $api = $this->server(['api' => ['status' => 503, 'body' => '{"detail":"Unknown session"}']]);
        $logger = new ArrayLogger();

        $this->activitiesFor($api->url, $logger)->registerApproval(['fromAccount' => 'A', 'toAccount' => 'B', 'amount' => 5000]);

        $log = \implode("\n", $logger->lines);
        foreach (['status=503', 'path=/api/internal/events', 'path=/api/internal/pending-approvals/' . TestActivities::WORKFLOW_ID] as $want) {
            self::assertStringContainsString($want, $log);
        }
    }

    public function testDoesntLetAHungApiTimeOutTheActivity(): void
    {
        $api = $this->server(['api' => 'hang', 'bank' => ['hang']]);
        $backend = new BackendClient($api->url, new NullLogger());

        $started = \microtime(true);
        $backend->emit(TestActivities::WORKFLOW_ID, 'validate', 'running');
        self::assertLessThan(2, \microtime(true) - $started, 'a callback to a hung API took too long');

        // Validate makes two callbacks around a second of work, and must still
        // finish inside its StartToClose timeout so a retry doesn't replay its
        // UI events.
        $started = \microtime(true);
        $this->activitiesFor($api->url)->validate(['fromAccount' => 'A', 'toAccount' => 'B', 'amount' => 1]);
        self::assertLessThan(self::ACTIVITY_TIMEOUT, \microtime(true) - $started);
    }

    public function testFailsTheCallToAHungBankInsideTheActivityTimeout(): void
    {
        $api = $this->server(['bank' => ['hang']]);

        $started = \microtime(true);
        $failure = self::failureOf(fn() => $this->activitiesFor($api->url)->withdraw(self::DEPOSIT));

        self::assertLessThan(self::ACTIVITY_TIMEOUT, \microtime(true) - $started);
        self::assertFalse($failure->isNonRetryable(), 'a hung bank failed the withdrawal for good');
    }

    public function testFailsTheCallInsideTheActivityTimeoutWhenTheApiAndTheBankBothHang(): void
    {
        // The API and the bank are one server in this demo, so they slow down together.
        $api = $this->server(['api' => 'hang', 'bank' => ['hang']]);

        $started = \microtime(true);
        $failure = self::failureOf(fn() => $this->activitiesFor($api->url)->withdraw(self::DEPOSIT));

        self::assertLessThan(self::ACTIVITY_TIMEOUT, \microtime(true) - $started);
        self::assertFalse($failure->isNonRetryable(), 'a hung server failed the withdrawal for good');
    }
}
