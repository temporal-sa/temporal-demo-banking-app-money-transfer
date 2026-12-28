"""The Workflow and Activity inputs and outputs, and the settings and the
Activity helpers both Workflows share.

The field names are the JSON names the app's server and the other languages'
Workers use, so they are camelCase.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import timedelta
from typing import Any, Awaitable, TypeVar

from temporalio import workflow
from temporalio.types import MethodAsyncNoParam, MethodAsyncSingleParam

# The Task Queue used when TEMPORAL_TASK_QUEUE is not set.
TASK_QUEUE = "MoneyTransfer"

A = TypeVar("A")
T = TypeVar("T")

# This demo uses Temporal's default Retry Policy. To adjust retries, set a RetryPolicy.
# See https://docs.temporal.io/encyclopedia/retry-policies
START_TO_CLOSE = timedelta(seconds=5)


def execute_activity(fn: MethodAsyncSingleParam[Any, A, T], arg: A) -> Awaitable[T]:
    """Runs an Activity from a Workflow with the options every Activity uses."""
    return workflow.execute_activity_method(fn, arg, start_to_close_timeout=START_TO_CLOSE)


def execute_activity_no_arg(fn: MethodAsyncNoParam[Any, T]) -> Awaitable[T]:
    """Runs an Activity that takes no argument, with the same options."""
    return workflow.execute_activity_method(fn, start_to_close_timeout=START_TO_CLOSE)


@dataclass
class TransferInput:
    """What the app sends to start a transfer."""

    amount: float
    fromAccount: str
    toAccount: str


@dataclass
class BankRequest:
    """A withdraw or deposit at the bank. The idempotency key lets the bank
    spot a retried call."""

    account: str
    amount: float
    idempotencyKey: str

    @classmethod
    def withdrawal(cls, input: TransferInput, key: str) -> BankRequest:
        """The withdrawal from the sender's account."""
        return cls(account=input.fromAccount, amount=input.amount, idempotencyKey=key)

    @classmethod
    def deposit(cls, input: TransferInput, key: str) -> BankRequest:
        """The deposit into the receiver's account."""
        return cls(account=input.toAccount, amount=input.amount, idempotencyKey=key)


@dataclass
class BankConfirmation:
    """The bank's record of a withdraw, deposit or undo."""

    confirmationId: str


@dataclass
class TransferResult:
    """What a finished transfer returns: the bank's confirmation for each side."""

    withdrawalId: str
    depositId: str
