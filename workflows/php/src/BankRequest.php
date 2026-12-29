<?php

declare(strict_types=1);

namespace Banking;

/**
 * Builds the {account, amount, idempotencyKey} request that the withdraw and
 * deposit Activities take, from the transfer input.
 */
final class BankRequest
{
    /** The withdrawal from the sending account. */
    public static function from(array $input, string $idempotencyKey): array
    {
        return self::of($input['fromAccount'], $input, $idempotencyKey);
    }

    /** The deposit into the receiving account. */
    public static function to(array $input, string $idempotencyKey): array
    {
        return self::of($input['toAccount'], $input, $idempotencyKey);
    }

    private static function of(string $account, array $input, string $idempotencyKey): array
    {
        return ['account' => $account, 'amount' => $input['amount'], 'idempotencyKey' => $idempotencyKey];
    }
}
