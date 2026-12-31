"""Workflow tests on Temporal's time-skipping test server, and replay tests of
saved histories."""

from __future__ import annotations

import asyncio
import json
import uuid
from collections.abc import AsyncIterator
from pathlib import Path

import pytest
import pytest_asyncio
from helpers import LARGE, SMALL, fake_api, wait_for
from temporalio import activity
from temporalio.api.enums.v1 import EventType, IndexedValueType
from temporalio.api.operatorservice.v1 import AddSearchAttributesRequest
from temporalio.client import (
    WorkflowExecutionStatus,
    WorkflowFailureError,
    WorkflowHistory,
)
from temporalio.exceptions import ApplicationError, CancelledError
from temporalio.testing import WorkflowEnvironment
from temporalio.worker import Replayer, Worker

from banking_workflows.account_transfer_workflow import AccountTransferWorkflow
from banking_workflows.activities import TransferActivities
from banking_workflows.backend import BackendClient
from banking_workflows.bank import BankClient
from banking_workflows.bug_workflow import (
    BUG_WORKFLOW_TYPE,
    AccountTransferWorkflowRecoverableFailure,
    AccountTransferWorkflowRecoverableFailureFixed,
)
from banking_workflows.models import (
    BankConfirmation,
    BankRequest,
    TransferInput,
    TransferResult,
)

HISTORIES = Path(__file__).parent.parent / "testdata" / "histories"


class FakeActivities:
    """Stands in for the Activities: records which ran, in order, and what
    they were given."""

    def __init__(self, deposit_fails: bool = False, deposit_hangs: bool = False) -> None:
        self.deposit_fails = deposit_fails
        self.deposit_hangs = deposit_hangs
        self.calls: list[str] = []
        self.keys: list[str] = []
        self.undone = ""

    def all(self) -> list:
        return [
            self.validate,
            self.withdraw,
            self.deposit,
            self.undo_withdraw,
            self.send_notification,
            self.register_approval,
            self.remove_approval,
        ]

    @activity.defn(name="validate")
    async def validate(self, input: TransferInput) -> None:
        self.calls.append("validate")

    @activity.defn(name="withdraw")
    async def withdraw(self, request: BankRequest) -> BankConfirmation:
        self.calls.append("withdraw")
        self.keys.append(request.idempotencyKey)
        return BankConfirmation(confirmationId="CONF-W")

    @activity.defn(name="deposit")
    async def deposit(self, request: BankRequest) -> BankConfirmation:
        self.calls.append("deposit")
        self.keys.append(request.idempotencyKey)
        # Heartbeats until the Activity is cancelled.
        while self.deposit_hangs:
            activity.heartbeat()
            await asyncio.sleep(0.1)
        if self.deposit_fails:
            raise ApplicationError("Account is invalid", type="BankRejected", non_retryable=True)
        return BankConfirmation(confirmationId="CONF-D")

    @activity.defn(name="undo_withdraw")
    async def undo_withdraw(self, withdrawal: BankConfirmation) -> BankConfirmation:
        self.calls.append("undo_withdraw")
        self.undone = withdrawal.confirmationId
        return BankConfirmation(confirmationId="CONF-U")

    @activity.defn(name="send_notification")
    async def send_notification(self, result: TransferResult) -> None:
        self.calls.append("send_notification")

    @activity.defn(name="register_approval")
    async def register_approval(self, input: TransferInput) -> None:
        self.calls.append("register_approval")

    @activity.defn(name="remove_approval")
    async def remove_approval(self) -> None:
        self.calls.append("remove_approval")


@pytest_asyncio.fixture
async def env() -> AsyncIterator[WorkflowEnvironment]:
    async with await WorkflowEnvironment.start_time_skipping() as env:
        # The Workflow sets the Step Search Attribute; the server must know it.
        await env.client.operator_service.add_search_attributes(
            AddSearchAttributesRequest(
                namespace=env.client.namespace,
                search_attributes={"Step": IndexedValueType.INDEXED_VALUE_TYPE_KEYWORD},
            )
        )
        yield env


def worker(env: WorkflowEnvironment, activities: list, workflow: type = AccountTransferWorkflow) -> Worker:
    """A Worker for workflow and activities on a fresh Task Queue."""
    return Worker(
        env.client,
        task_queue=f"test-{uuid.uuid4()}",
        workflows=[workflow],
        activities=activities,
    )


async def start(env: WorkflowEnvironment, w: Worker, input: TransferInput, workflow_id: str = ""):
    return await env.client.start_workflow(
        "AccountTransferWorkflow",
        input,
        id=workflow_id or f"transfer-{uuid.uuid4()}",
        task_queue=w.task_queue,
        result_type=TransferResult,
    )


async def failure_of(handle) -> ApplicationError:
    """The ApplicationError a Workflow failed with."""
    with pytest.raises(WorkflowFailureError) as raised:
        await handle.result()
    cause = raised.value.cause
    assert isinstance(cause, ApplicationError), f"want an ApplicationError, got {cause!r}"
    return cause


async def test_runs_each_step_in_order(env: WorkflowEnvironment) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all()) as w:
        result = await (await start(env, w, SMALL)).result()

    assert result == TransferResult(withdrawalId="CONF-W", depositId="CONF-D")
    assert fake.calls == ["validate", "withdraw", "deposit", "send_notification"]


async def test_waits_for_approval_on_a_large_transfer_before_it_withdraws(env: WorkflowEnvironment) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all()) as w:
        handle = await start(env, w, LARGE)
        await wait_for("the approval to be registered", lambda: "register_approval" in fake.calls)
        assert fake.calls == ["validate", "register_approval"], "Activities run while waiting"
        await handle.signal("approveTransfer")
        await handle.result()

    assert fake.calls == ["validate", "register_approval", "withdraw", "deposit", "send_notification"]


async def test_fails_an_approval_timeout_before_any_money_moves(env: WorkflowEnvironment) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all()) as w:
        failure = await failure_of(await start(env, w, LARGE))

    assert failure.type == "ApprovalTimeout"
    assert fake.calls == ["validate", "register_approval", "remove_approval"]


async def test_fails_a_denied_transfer_at_once_before_any_money_moves(env: WorkflowEnvironment) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all()) as w:
        handle = await start(env, w, LARGE)
        await wait_for("the approval to be registered", lambda: "register_approval" in fake.calls)
        await handle.signal("denyTransfer")
        failure = await failure_of(handle)

    assert failure.type == "ApprovalDenied"
    # No remove_approval call: the transfer ended on the denial, not on the timeout.
    assert fake.calls == ["validate", "register_approval"]


async def test_undoes_the_withdrawal_when_the_deposit_fails(env: WorkflowEnvironment) -> None:
    fake = FakeActivities(deposit_fails=True)
    async with worker(env, fake.all()) as w:
        failure = await failure_of(await start(env, w, SMALL))

    assert failure.type == "DepositFailed"
    assert failure.message == "Account is invalid"
    assert fake.calls == ["validate", "withdraw", "deposit", "undo_withdraw"]
    assert fake.undone == "CONF-W", "the undo was given the withdrawal's confirmation"


async def test_doesnt_undo_the_withdrawal_when_the_transfer_is_cancelled_during_the_deposit(
    env: WorkflowEnvironment,
) -> None:
    fake = FakeActivities(deposit_hangs=True)
    async with worker(env, fake.all()) as w:
        handle = await start(env, w, SMALL)
        await wait_for("the deposit to start", lambda: "deposit" in fake.calls)
        await handle.cancel()
        with pytest.raises(WorkflowFailureError) as raised:
            await handle.result()
        assert isinstance(raised.value.cause, CancelledError)
        assert (await handle.describe()).status == WorkflowExecutionStatus.CANCELED

    # A cancellation isn't a deposit failure, so nothing is undone.
    assert "undo_withdraw" not in fake.calls


async def test_gives_the_withdrawal_and_the_deposit_the_same_idempotency_key(env: WorkflowEnvironment) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all()) as w:
        await (await start(env, w, SMALL)).result()

    assert len(fake.keys) == 2
    assert fake.keys[0], "the key is not empty"
    assert fake.keys[0] == fake.keys[1]


# Between them these cases run every Activity for real: a happy path, an
# approval that times out, and a deposit that fails and is undone.
@pytest.mark.parametrize(
    "name,input,deposit_fails",
    [("happy", SMALL, False), ("timeout", LARGE, False), ("rejected", SMALL, True)],
)
async def test_sends_the_workflow_id_with_every_callback(
    env: WorkflowEnvironment, name: str, input: TransferInput, deposit_fails: bool
) -> None:
    workflow_id = f"transfer-7f3a-{name}"
    api = await fake_api(deposit_fails).start()
    backend, bank = BackendClient(api.url), BankClient(api.url)
    try:
        activities = TransferActivities(backend, bank)
        async with worker(env, activities.all()) as w:
            handle = await start(env, w, input, workflow_id)
            try:
                await handle.result()
            except WorkflowFailureError:
                pass
    finally:
        await backend.close()
        await bank.close()
        await api.close()

    seen: dict[str, int] = {}
    for call in api.calls:
        if call.method == "POST" and call.path == "/api/internal/events":
            key = "event"
            event = json.loads(call.body)
            assert event["workflow_id"] == workflow_id, f"{event['step']}/{event['status']} event"
        elif call.path.startswith("/api/internal/pending-approvals/"):
            key = f"{call.method} approval"
            assert call.path == f"/api/internal/pending-approvals/{workflow_id}"
        elif call.path.startswith("/api/internal/bank/"):
            key = "bank"
            assert call.path.endswith(f"/{workflow_id}"), f"bank call {call.path}"
        else:
            raise AssertionError(f"unexpected callback {call.method} {call.path}")
        seen[key] = seen.get(key, 0) + 1

    assert seen.get("event"), "the Workflow sent events"
    if name == "timeout":
        assert seen.get("POST approval") == 1, "one approval registered"
        assert seen.get("DELETE approval") == 1, "one approval removed"
    if name == "rejected":
        assert seen.get("bank") == 3, "a withdraw, a deposit and an undo at the bank"


async def test_bug_stops_the_transfer_after_the_withdrawal_and_the_fix_replays_it(
    env: WorkflowEnvironment,
) -> None:
    fake = FakeActivities()
    async with worker(env, fake.all(), AccountTransferWorkflowRecoverableFailure) as w:
        handle = await env.client.start_workflow(
            BUG_WORKFLOW_TYPE, SMALL, id=f"transfer-{uuid.uuid4()}", task_queue=w.task_queue
        )

        async def task_failed() -> bool:
            history = await handle.fetch_history()
            return any(e.event_type == EventType.EVENT_TYPE_WORKFLOW_TASK_FAILED for e in history.events)

        # A plain Python exception fails the Workflow Task, not the Workflow.
        await wait_for("the Workflow Task to fail", task_failed)
        assert (await handle.describe()).status == WorkflowExecutionStatus.RUNNING
        history = await handle.fetch_history()
        await handle.terminate("test done")

    assert fake.calls == ["validate", "withdraw"]
    failed = next(e for e in history.events if e.event_type == EventType.EVENT_TYPE_WORKFLOW_TASK_FAILED)
    assert failed.workflow_task_failed_event_attributes.failure.message == "Simulated bug - fix me!"
    # Version 2 makes the same commands as version 1 up to the bug, so it can
    # carry on with the stuck transfer.
    await Replayer(workflows=[AccountTransferWorkflowRecoverableFailureFixed]).replay_workflow(history)


def saved_history(name: str) -> WorkflowHistory:
    return WorkflowHistory.from_json(name, json.loads((HISTORIES / f"{name}.json").read_text()))


# Replays real transfer histories through the current code: a happy path, API
# Downtime, an approved and a timed-out approval, and Invalid Account. A change
# that would break transfers already running fails here. After a deliberate
# change to the Workflow, record new ones: run each scenario with
# `make demo WORKER=python`, then
# `temporal workflow show -w <workflow_id> -o json > testdata/histories/<name>.json`.
@pytest.mark.parametrize("name", ["happy", "downtime", "approved", "timeout", "invalid"])
async def test_replays_the_saved_history(name: str) -> None:
    await Replayer(workflows=[AccountTransferWorkflow]).replay_workflow(saved_history(name))


# bug-stuck.json is a Bug in Workflow transfer recorded while stuck on the bug:
# validate and withdraw done, its Workflow Task failing. "Deploy code fix"
# depends on version 2 replaying it.
async def test_replays_a_saved_transfer_stuck_on_the_bug_with_the_fix() -> None:
    await Replayer(workflows=[AccountTransferWorkflowRecoverableFailureFixed]).replay_workflow(
        saved_history("bug-stuck")
    )
