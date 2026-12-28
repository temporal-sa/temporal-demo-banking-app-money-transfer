"""The money transfer Workflow that every scenario but Bug in Workflow runs."""

from __future__ import annotations

import asyncio
from datetime import timedelta

from temporalio import workflow
from temporalio.common import SearchAttributeKey
from temporalio.exceptions import ActivityError, ApplicationError, is_cancelled_exception

with workflow.unsafe.imports_passed_through():
    from banking_workflows.activities import TransferActivities
    # execute_activity() runs each Activity with the START_TO_CLOSE timeout. Retries use
    # Temporal's default Retry Policy; see models.py.
    from banking_workflows.models import (
        BankRequest,
        TransferInput,
        TransferResult,
        execute_activity,
        execute_activity_no_arg,
    )

APPROVAL_LIMIT = 1_000
APPROVAL_SECONDS = 30

STEP = SearchAttributeKey.for_keyword("Step")


@workflow.defn
class AccountTransferWorkflow:
    """Moves money from one account to another. Every scenario but Bug in
    Workflow runs it: the bank decides whether a step fails."""

    # A bank employee's decision arrives as a Signal
    def __init__(self) -> None:
        self.decided = False
        self.approved = False

    @workflow.signal(name="approveTransfer")
    def approve_transfer(self) -> None:
        self.decided, self.approved = True, True

    @workflow.signal(name="denyTransfer")
    def deny_transfer(self) -> None:
        self.decided, self.approved = True, False

    @workflow.run
    async def run(self, input: TransferInput) -> TransferResult:
        idempotency_key = str(workflow.uuid4())

        # Validate
        set_step("Validate")
        await execute_activity(TransferActivities.validate, input)

        # Large transfers wait for a bank employee's approval, before any money moves
        if input.amount > APPROVAL_LIMIT:
            set_step("Approval")
            await execute_activity(TransferActivities.register_approval, input)
            try:
                await workflow.wait_condition(
                    lambda: self.decided, timeout=timedelta(seconds=APPROVAL_SECONDS)
                )
            except asyncio.TimeoutError:
                await execute_activity_no_arg(TransferActivities.remove_approval)
                raise ApplicationError(
                    f"Approval not received within {APPROVAL_SECONDS} seconds",
                    type="ApprovalTimeout",
                    non_retryable=True,
                )
            if not self.approved:
                raise ApplicationError(
                    "Transfer denied by a bank employee", type="ApprovalDenied", non_retryable=True
                )

        # Withdraw
        set_step("Withdraw")
        withdrawal = await execute_activity(
            TransferActivities.withdraw, BankRequest.withdrawal(input, idempotency_key)
        )

        # Deposit, and undo the withdrawal if it fails for good
        set_step("Deposit")
        try:
            deposit = await execute_activity(
                TransferActivities.deposit, BankRequest.deposit(input, idempotency_key)
            )
        except ActivityError as err:
            if is_cancelled_exception(err):
                raise
            await execute_activity(TransferActivities.undo_withdraw, withdrawal)
            raise ApplicationError(reason(err), type="DepositFailed", non_retryable=True)

        # Send notification
        result = TransferResult(
            withdrawalId=withdrawal.confirmationId, depositId=deposit.confirmationId
        )
        set_step("Send notification")
        await execute_activity(TransferActivities.send_notification, result)
        return result


def set_step(step: str) -> None:
    """Records the step in the Step Search Attribute, so it can be filtered on
    in the Temporal UI."""
    workflow.upsert_search_attributes([STEP.value_set(step)])


def reason(err: ActivityError) -> str:
    """The bank's message inside an Activity failure, without the "Activity
    task failed" wrapping."""
    if isinstance(err.cause, ApplicationError):
        return err.cause.message
    return str(err)
