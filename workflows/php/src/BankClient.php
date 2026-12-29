<?php

declare(strict_types=1);

namespace Banking;

use Symfony\Contracts\HttpClient\Exception\TransportExceptionInterface;

/**
 * The bank refusing a call. A 5xx, such as an outage, is worth retrying; a
 * 4xx, such as an invalid account, will fail again.
 */
final class BankError extends \RuntimeException
{
    public function __construct(public readonly int $status, string $message)
    {
        parent::__construct($message);
    }

    /** Whether the same call may work later: an outage, a timeout or a rate limit. */
    public function retryable(): bool
    {
        return $this->status >= 500 || $this->status === 408 || $this->status === 429;
    }
}

/**
 * Calls the bank's withdraw and deposit API. In this demo, the app's server
 * plays the bank. With no URL, every call fails as an outage.
 */
final class BankClient
{
    /**
     * Bounds one call to the bank, in seconds. The fake bank takes about a
     * second. With a callback to the API before and after it (up to
     * BackendClient::CALLBACK_TIMEOUT each), a hung bank still fails the
     * Activity inside its 5 s StartToClose timeout, so the Activity reports
     * the failure itself.
     */
    public const BANK_TIMEOUT = 2.5;

    private readonly string $baseUrl;
    private readonly HttpClient $http;

    public function __construct(string $baseUrl)
    {
        $this->baseUrl = \rtrim($baseUrl, '/');
        $this->http = new HttpClient($this->baseUrl, self::BANK_TIMEOUT);
    }

    /** Takes the amount out of the request's account and returns the bank's confirmation ID. */
    public function withdraw(string $transferId, array $request, int $attempt): string
    {
        return $this->call('withdraw', $transferId, [
            'account' => $request['account'],
            'amount' => $request['amount'],
            'idempotency_key' => $request['idempotencyKey'],
            'attempt' => $attempt,
        ]);
    }

    /** Puts the amount in the request's account and returns the bank's confirmation ID. */
    public function deposit(string $transferId, array $request, int $attempt): string
    {
        return $this->call('deposit', $transferId, [
            'account' => $request['account'],
            'amount' => $request['amount'],
            'idempotency_key' => $request['idempotencyKey'],
            'attempt' => $attempt,
        ]);
    }

    /**
     * Reverses the withdrawal with this confirmation ID and returns the bank's
     * confirmation ID for the reversal.
     */
    public function undoWithdraw(string $transferId, string $withdrawalId, int $attempt): string
    {
        // The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
        return $this->call('undo-withdraw', $transferId, [
            'withdrawal_id' => $withdrawalId,
            'idempotency_key' => $withdrawalId,
            'attempt' => $attempt,
        ]);
    }

    private function call(string $operation, string $transferId, array $body): string
    {
        if ($this->baseUrl === '') {
            throw new BankError(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached");
        }
        try {
            [$status, $data] = $this->http->request('POST', "/api/internal/bank/{$operation}/{$transferId}", $body);
        } catch (TransportExceptionInterface $e) {
            throw new BankError(503, "The bank can't be reached: " . $e->getMessage());
        }

        // The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
        $reply = \json_decode($data, true);
        $reply = \is_array($reply) ? $reply : [];
        if ($status >= 400) {
            $message = \is_string($reply['detail'] ?? null) ? $reply['detail'] : '';
            throw new BankError($status, $message !== '' ? $message : "The bank refused the {$operation}");
        }
        $confirmationId = \is_string($reply['confirmation_id'] ?? null) ? $reply['confirmation_id'] : '';
        if ($confirmationId === '') {
            // Without the ID, a later undo couldn't name the withdrawal.
            throw new BankError(502, "The bank's reply had no confirmation ID");
        }
        return $confirmationId;
    }
}
