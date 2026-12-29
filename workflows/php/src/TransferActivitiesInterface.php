<?php

declare(strict_types=1);

namespace Banking;

use Temporal\Activity\ActivityInterface;
use Temporal\Activity\ActivityMethod;

/**
 * The money transfer Activities, as the Workflows call them. The Activity
 * Types have the same names as in the Go Worker.
 *
 * Inputs and results are arrays with the same JSON field names as the other
 * Workers: a transfer is {amount, fromAccount, toAccount}, a bank request is
 * {account, amount, idempotencyKey}, a bank confirmation is {confirmationId}
 * and a result is {withdrawalId, depositId}. An amount can be a whole number
 * or have decimals, as JSON sends it.
 */
#[ActivityInterface(prefix: '')]
interface TransferActivitiesInterface
{
    /** Checks the transfer. */
    #[ActivityMethod(name: 'Validate')]
    public function validate(array $input): void;

    /** Takes the money out of the sending account. Returns the bank's confirmation. */
    #[ActivityMethod(name: 'Withdraw')]
    public function withdraw(array $request): array;

    /** Puts the money in the receiving account. Returns the bank's confirmation. */
    #[ActivityMethod(name: 'Deposit')]
    public function deposit(array $request): array;

    /** Reverses a withdrawal, given the bank's confirmation for it. */
    #[ActivityMethod(name: 'UndoWithdraw')]
    public function undoWithdraw(array $withdrawal): array;

    /** Tells the customer the transfer finished. */
    #[ActivityMethod(name: 'SendNotification')]
    public function sendNotification(array $result): void;

    /** Puts the transfer on the Bank Operations tab. */
    #[ActivityMethod(name: 'RegisterApproval')]
    public function registerApproval(array $input): void;

    /** Takes the transfer off the Bank Operations tab after a timeout. */
    #[ActivityMethod(name: 'RemoveApproval')]
    public function removeApproval(): void;
}
