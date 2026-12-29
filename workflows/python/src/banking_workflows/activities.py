"""The money transfer Activities. They call the bank, and report each step to
the app's server so the browser can show it."""

from __future__ import annotations

import asyncio
from collections.abc import Callable
from typing import Any

from temporalio import activity
from temporalio.exceptions import ApplicationError

from banking_workflows.backend import BackendClient
from banking_workflows.bank import BankClient, BankError
from banking_workflows.models import BankConfirmation, BankRequest, TransferInput, TransferResult

# The attempt count the browser shows next to a retrying step. Activities
# themselves have no attempt limit.
EVENT_MAX_ATTEMPTS = 10


def workflow_id() -> str:
    """The transfer's Workflow ID, which every callback to the API carries."""
    workflow_id = activity.info().workflow_id
    if not workflow_id:
        raise ApplicationError(
            "These Activities run only from a transfer Workflow", non_retryable=True
        )
    return workflow_id


class TransferActivities:
    """The Activities, with the API and bank clients they use injected when
    the Worker starts."""

    def __init__(self, backend: BackendClient, bank: BankClient) -> None:
        self.backend = backend
        self.bank = bank

    def all(self) -> list[Callable[..., Any]]:
        """Every Activity, to register on a Worker."""
        return [
            self.validate,
            self.withdraw,
            self.deposit,
            self.undo_withdraw,
            self.send_notification,
            self.register_approval,
            self.remove_approval,
        ]

    @activity.defn
    async def validate(self, input: TransferInput) -> None:
        """Checks the transfer."""
        id = workflow_id()
        await self.backend.emit(id, "validate", "running")
        await asyncio.sleep(1)
        await self.backend.emit(
            id, "validate", "completed",
            detail=f"Validated: {input.fromAccount} -> {input.toAccount}",
        )

    @activity.defn
    async def withdraw(self, request: BankRequest) -> BankConfirmation:
        """Takes the money out of the sending account."""
        id, attempt = workflow_id(), activity.info().attempt
        await self.backend.emit(
            id, "withdraw", "running", attempt=attempt, max_attempts=EVENT_MAX_ATTEMPTS
        )
        try:
            confirmation_id = await self.bank.withdraw(id, request, attempt)
        except BankError as err:
            raise await self._failed(id, "withdraw", attempt, err) from None
        await self.backend.emit(
            id, "withdraw", "completed",
            detail=f"Withdrawn ${request.amount:.2f} ({confirmation_id})",
        )
        return BankConfirmation(confirmationId=confirmation_id)

    @activity.defn
    async def deposit(self, request: BankRequest) -> BankConfirmation:
        """Puts the money in the receiving account."""
        id, attempt = workflow_id(), activity.info().attempt
        await self.backend.emit(
            id, "deposit", "running", attempt=attempt, max_attempts=EVENT_MAX_ATTEMPTS
        )
        try:
            confirmation_id = await self.bank.deposit(id, request, attempt)
        except BankError as err:
            raise await self._failed(id, "deposit", attempt, err) from None
        await self.backend.emit(
            id, "deposit", "completed",
            detail=f"Deposited ${request.amount:.2f} ({confirmation_id})",
        )
        return BankConfirmation(confirmationId=confirmation_id)

    @activity.defn
    async def undo_withdraw(self, withdrawal: BankConfirmation) -> BankConfirmation:
        """Reverses a withdrawal, given the bank's confirmation for it."""
        id, attempt = workflow_id(), activity.info().attempt
        await self.backend.emit(id, "undo_withdraw", "running")
        try:
            confirmation_id = await self.bank.undo_withdraw(
                id, withdrawal.confirmationId, attempt
            )
        except BankError as err:
            raise await self._failed(id, "undo_withdraw", attempt, err) from None
        await self.backend.emit(
            id, "undo_withdraw", "completed",
            detail=f"Withdrawal {withdrawal.confirmationId} reversed ({confirmation_id})",
        )
        return BankConfirmation(confirmationId=confirmation_id)

    @activity.defn
    async def send_notification(self, result: TransferResult) -> None:
        """Tells the customer the transfer finished."""
        await asyncio.sleep(1)
        await self.backend.emit(
            workflow_id(), "send_notification_success", "completed",
            detail=f"Customer notified: Transfer completed successfully! Confirmation {result.depositId}",
        )

    @activity.defn
    async def register_approval(self, input: TransferInput) -> None:
        """Puts the transfer on the Bank Operations tab."""
        id = workflow_id()
        await self.backend.emit(
            id, "approval_wait", "running", detail="Awaiting bank employee approval..."
        )
        await self.backend.register_approval(id, input)

    @activity.defn
    async def remove_approval(self) -> None:
        """Takes the transfer off the Bank Operations tab after a timeout."""
        id = workflow_id()
        await self.backend.remove_approval(id)
        await self.backend.emit(
            id, "approval_wait", "failed",
            detail="Approval timed out — transfer denied automatically",
        )

    async def _failed(self, id: str, step: str, attempt: int, err: BankError) -> ApplicationError:
        """Reports the bank's refusal to the browser and turns it into an
        Activity failure. Temporal retries a 5xx, such as an outage, and
        doesn't retry a 4xx, such as an invalid account, so the Workflow can
        undo what's done."""
        if not err.retryable:
            await self.backend.emit(id, step, "failed", error=err.message)
            return ApplicationError(err.message, type="BankRejected", non_retryable=True)
        await self.backend.emit(
            id, step, "retrying",
            attempt=attempt, max_attempts=EVENT_MAX_ATTEMPTS, error=err.message,
        )
        return ApplicationError(err.message, type="BankUnavailable")
