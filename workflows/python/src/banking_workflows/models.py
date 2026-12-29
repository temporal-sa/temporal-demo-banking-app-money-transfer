"""The Workflow and Activity inputs and outputs, and the Task Queue setting.

The field names are the JSON names the app's server and the other languages'
Workers use, so they are camelCase.
"""

from __future__ import annotations

from dataclasses import dataclass

# The Task Queue used when TEMPORAL_TASK_QUEUE is not set.
TASK_QUEUE = "MoneyTransfer"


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
