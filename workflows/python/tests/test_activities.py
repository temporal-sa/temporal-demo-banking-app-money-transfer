"""Activity and bank client tests against a fake API and bank."""

from __future__ import annotations

import dataclasses
import json
import logging
import time
from collections.abc import AsyncIterator, Awaitable, Callable

import pytest
import pytest_asyncio
from helpers import SMALL, Callback, FakeServer
from temporalio.exceptions import ApplicationError
from temporalio.testing import ActivityEnvironment

from banking_workflows.activities import TransferActivities
from banking_workflows.backend import BackendClient
from banking_workflows.bank import BankClient
from banking_workflows.models import BankConfirmation, BankRequest

# The StartToClose timeout the Workflow gives each Activity, in seconds.
ACTIVITY_TIMEOUT = 5
WORKFLOW_ID = "transfer-1"

DEPOSIT = BankRequest(account="ACC-002", amount=100, idempotencyKey="key-1")


@pytest_asyncio.fixture
async def servers() -> AsyncIterator[Callable[[Callable[[Callback], tuple[int, str] | None]], Awaitable[FakeServer]]]:
    """Starts fake servers, and closes them after the test."""
    started: list[FakeServer] = []
    clients: list[BackendClient | BankClient] = []

    async def start(handler):
        server = await FakeServer(handler).start()
        started.append(server)
        return server

    start.clients = clients  # type: ignore[attr-defined]
    yield start
    for client in clients:
        await client.close()
    for server in started:
        await server.close()


def bank_replying(status: int, body: str):
    """A bank that answers every bank call with status and body, and every other call with 200."""

    def handler(call: Callback) -> tuple[int, str]:
        if call.path.startswith("/api/internal/bank/"):
            return status, body
        return 200, '{"ok":true}'

    return handler


def hanging(hangs: Callable[[str], bool]):
    """A server that never answers the calls for which hangs returns True."""

    def handler(call: Callback) -> tuple[int, str] | None:
        return None if hangs(call.path) else (200, '{"ok":true}')

    return handler


def activities_for(servers, url: str, logger: logging.Logger | None = None) -> TransferActivities:
    backend, bank = BackendClient(url, logger), BankClient(url)
    servers.clients.extend([backend, bank])
    return TransferActivities(backend, bank)


async def run(fn, *args):
    env = ActivityEnvironment()
    env.info = dataclasses.replace(ActivityEnvironment.default_info(), workflow_id=WORKFLOW_ID, attempt=1)
    return await env.run(fn, *args)


async def failure_of(result: Awaitable[object]) -> ApplicationError:
    """The ApplicationError an Activity failed with."""
    with pytest.raises(ApplicationError) as raised:
        await result
    return raised.value


def bank_call(server: FakeServer) -> Callback:
    return next(c for c in server.calls if c.path.startswith("/api/internal/bank/"))


async def test_returns_the_banks_confirmation_id_for_a_deposit(servers) -> None:
    bank = await servers(bank_replying(200, '{"status":"ok","confirmation_id":"CONF-D"}'))

    assert await run(activities_for(servers, bank.url).deposit, DEPOSIT) == BankConfirmation("CONF-D")

    call = bank_call(bank)
    assert call.path == f"/api/internal/bank/deposit/{WORKFLOW_ID}"
    assert json.loads(call.body) == {"account": "ACC-002", "amount": 100, "idempotency_key": "key-1", "attempt": 1}


async def test_sends_the_withdrawals_confirmation_id_with_an_undo(servers) -> None:
    bank = await servers(bank_replying(200, '{"status":"ok","confirmation_id":"CONF-U"}'))

    await run(activities_for(servers, bank.url).undo_withdraw, BankConfirmation("CONF-W"))

    call = bank_call(bank)
    assert call.path == f"/api/internal/bank/undo-withdraw/{WORKFLOW_ID}"
    sent = json.loads(call.body)
    assert sent["withdrawal_id"] == "CONF-W"
    assert sent["idempotency_key"] == "CONF-W"


async def test_retries_a_bank_outage(servers) -> None:
    bank = await servers(bank_replying(503, '{"detail":"Bank API unavailable"}'))

    failure = await failure_of(run(activities_for(servers, bank.url).deposit, DEPOSIT))

    assert not failure.non_retryable
    assert failure.type == "BankUnavailable"
    assert failure.message == "Bank API unavailable"


async def test_doesnt_retry_an_invalid_account(servers) -> None:
    bank = await servers(bank_replying(422, '{"detail":"Account is invalid"}'))

    failure = await failure_of(run(activities_for(servers, bank.url).deposit, DEPOSIT))

    assert failure.non_retryable
    assert failure.type == "BankRejected"
    assert failure.message == "Account is invalid"


async def test_fails_by_the_status_when_the_reply_isnt_json(servers) -> None:
    bank = await servers(bank_replying(502, "<html>Bad Gateway</html>"))

    failure = await failure_of(run(activities_for(servers, bank.url).withdraw, DEPOSIT))

    assert not failure.non_retryable
    assert failure.message == "The bank refused the withdraw"


async def test_retries_a_request_timeout_and_a_rate_limit(servers) -> None:
    for status in (408, 429):
        bank = await servers(bank_replying(status, '{"detail":"Slow down"}'))

        failure = await failure_of(run(activities_for(servers, bank.url).withdraw, DEPOSIT))

        assert not failure.non_retryable, status


async def test_retries_a_success_without_a_confirmation_id(servers) -> None:
    bank = await servers(bank_replying(200, '{"status":"ok"}'))

    failure = await failure_of(run(activities_for(servers, bank.url).withdraw, DEPOSIT))

    assert not failure.non_retryable
    assert failure.message == "The bank's reply had no confirmation ID"


async def test_retries_when_the_backend_url_isnt_set() -> None:
    failure = await failure_of(run(TransferActivities(BackendClient(""), BankClient("")).withdraw, DEPOSIT))

    assert not failure.non_retryable


async def test_logs_an_error_status_from_the_api_and_still_succeeds(servers, caplog) -> None:
    api = await servers(lambda call: (503, '{"detail":"Unknown session"}'))

    with caplog.at_level(logging.WARNING):
        await run(activities_for(servers, api.url).register_approval, SMALL)

    logs = caplog.text
    for want in ["status=503", "path=/api/internal/events", f"path=/api/internal/pending-approvals/{WORKFLOW_ID}"]:
        assert want in logs, f"logs don't mention {want}:\n{logs}"


async def test_doesnt_let_a_hung_api_time_out_the_activity(servers) -> None:
    api = await servers(hanging(lambda path: True))
    backend = BackendClient(api.url, logging.getLogger("quiet"))
    servers.clients.append(backend)

    started = time.monotonic()
    await backend.emit(WORKFLOW_ID, "validate", "running")
    assert time.monotonic() - started < 2, "a callback to a hung API took too long"

    # Validate makes two callbacks around a second of work, and must still
    # finish inside its StartToClose timeout so a retry doesn't replay its UI
    # events.
    started = time.monotonic()
    bank = BankClient(api.url)
    servers.clients.append(bank)
    await run(TransferActivities(backend, bank).validate, SMALL)
    assert time.monotonic() - started < ACTIVITY_TIMEOUT


async def test_fails_the_call_to_a_hung_bank_inside_the_activity_timeout(servers) -> None:
    api = await servers(hanging(lambda path: path.startswith("/api/internal/bank/")))

    started = time.monotonic()
    failure = await failure_of(run(activities_for(servers, api.url).withdraw, DEPOSIT))

    assert time.monotonic() - started < ACTIVITY_TIMEOUT
    assert not failure.non_retryable, "a hung bank failed the withdrawal for good"


async def test_fails_the_call_inside_the_activity_timeout_when_the_api_and_the_bank_both_hang(servers) -> None:
    # The API and the bank are one server in this demo, so they slow down together.
    api = await servers(hanging(lambda path: True))

    started = time.monotonic()
    failure = await failure_of(run(activities_for(servers, api.url, logging.getLogger("quiet")).withdraw, DEPOSIT))

    assert time.monotonic() - started < ACTIVITY_TIMEOUT
    assert not failure.non_retryable, "a hung server failed the withdrawal for good"
