"""The bank's withdraw and deposit API. In this demo, the app's server plays
the bank."""

from __future__ import annotations

import json
from typing import Any

import aiohttp

from banking_workflows.backend import HttpSession
from banking_workflows.models import BankRequest

# BANK_TIMEOUT bounds one call to the bank, in seconds. The fake bank takes
# about a second. With a callback to the API before and after it (up to
# CALLBACK_TIMEOUT each), a hung bank still fails the Activity inside its 5 s
# StartToClose timeout, so the Activity reports the failure itself.
BANK_TIMEOUT = 2.5


class BankError(Exception):
    """The bank refusing a call. A 5xx, such as an outage, is worth retrying;
    a 4xx, such as an invalid account, will fail again."""

    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message

    @property
    def retryable(self) -> bool:
        """Whether the same call may work later: an outage, a timeout or a
        rate limit."""
        return self.status >= 500 or self.status in (408, 429)


class BankClient:
    """Calls the bank at base_url. With no URL, every call fails as an outage."""

    def __init__(self, base_url: str) -> None:
        self.base_url = base_url.rstrip("/")
        self._http = HttpSession(BANK_TIMEOUT)

    async def withdraw(self, transfer_id: str, request: BankRequest, attempt: int) -> str:
        """Takes the amount out of the request's account and returns the
        bank's confirmation ID."""
        return await self._call(
            "withdraw",
            transfer_id,
            {
                "account": request.account,
                "amount": request.amount,
                "idempotency_key": request.idempotencyKey,
                "attempt": attempt,
            },
        )

    async def deposit(self, transfer_id: str, request: BankRequest, attempt: int) -> str:
        """Puts the amount in the request's account and returns the bank's
        confirmation ID."""
        return await self._call(
            "deposit",
            transfer_id,
            {
                "account": request.account,
                "amount": request.amount,
                "idempotency_key": request.idempotencyKey,
                "attempt": attempt,
            },
        )

    async def undo_withdraw(self, transfer_id: str, withdrawal_id: str, attempt: int) -> str:
        """Reverses the withdrawal with this confirmation ID and returns the
        bank's confirmation ID for the reversal."""
        # The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
        return await self._call(
            "undo-withdraw",
            transfer_id,
            {"withdrawal_id": withdrawal_id, "idempotency_key": withdrawal_id, "attempt": attempt},
        )

    async def close(self) -> None:
        await self._http.close()

    async def _call(self, operation: str, transfer_id: str, body: dict[str, Any]) -> str:
        if not self.base_url:
            raise BankError(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached")
        url = f"{self.base_url}/api/internal/bank/{operation}/{transfer_id}"
        try:
            async with self._http.get().post(url, json=body) as response:
                status = response.status
                data = await response.read()
        except TimeoutError:
            raise BankError(503, "The bank can't be reached: the call timed out") from None
        except aiohttp.ClientError as err:
            raise BankError(503, f"The bank can't be reached: {err}") from None

        # The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
        try:
            reply = json.loads(data)
        except ValueError:
            reply = {}
        if not isinstance(reply, dict):
            reply = {}
        if status >= 400:
            raise BankError(status, reply.get("detail") or f"The bank refused the {operation}")
        confirmation_id = reply.get("confirmation_id")
        if not confirmation_id:
            # Without the ID, a later undo couldn't name the withdrawal.
            raise BankError(502, "The bank's reply had no confirmation ID")
        return confirmation_id
