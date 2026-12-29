"""Bug in Workflow Worker manager tests. The Workers need a real server: a
Temporal dev server, which the test environment downloads the first time."""

from __future__ import annotations

import asyncio
import uuid
from collections.abc import AsyncIterator

import pytest_asyncio
from helpers import SMALL, FakeServer, fake_api, steps_run, wait_for
from temporalio.api.enums.v1 import EventType
from temporalio.client import WorkflowExecutionStatus
from temporalio.testing import WorkflowEnvironment

from banking_workflows.activities import TransferActivities
from banking_workflows.backend import BackendClient, BugQueue
from banking_workflows.bank import BankClient
from banking_workflows.bug_workers import BUG_VERSION, FIXED_VERSION, BugWorkerManager
from banking_workflows.bug_workflow import BUG_WORKFLOW_TYPE
from banking_workflows.models import TransferResult


class FakeControl:
    """The API's Bug in Workflow list, set by the test, and the Worker reports
    it was sent."""

    def __init__(self) -> None:
        self.queues: list[BugQueue] = []
        self.reports: list[str] = []

    def set(self, *queues: BugQueue) -> None:
        self.queues = list(queues)

    async def bug_queues(self) -> list[BugQueue]:
        return list(self.queues)

    async def report_worker(self, task_queue: str, identity: str, version: str, state: str) -> None:
        self.reports.append(f"{task_queue} {identity.split('@')[0]} {state}")


def q(task_queue: str, version: str) -> BugQueue:
    return BugQueue(task_queue=task_queue, version=version)


class Setup:
    def __init__(self, env: WorkflowEnvironment, api: FakeServer) -> None:
        self.env = env
        self.api = api
        self.control = FakeControl()
        self.backend, self.bank = BackendClient(api.url), BankClient(api.url)
        self.manager = BugWorkerManager(
            env.client, TransferActivities(self.backend, self.bank), self.control
        )


@pytest_asyncio.fixture
async def setup() -> AsyncIterator[Setup]:
    async with await WorkflowEnvironment.start_local() as env:
        api = await fake_api().start()
        s = Setup(env, api)
        try:
            yield s
        finally:
            await s.manager.stop_all()
            await s.backend.close()
            await s.bank.close()
            await api.close()


async def test_finishes_the_stuck_transfer_once_the_fixed_worker_is_deployed(setup: Setup) -> None:
    queue = f"bug-alice-{uuid.uuid4()}"
    setup.control.set(q(queue, BUG_VERSION))
    await setup.manager.sync()

    handle = await setup.env.client.start_workflow(
        BUG_WORKFLOW_TYPE,
        SMALL,
        id=f"transfer-{uuid.uuid4()}",
        task_queue=queue,
        result_type=TransferResult,
    )

    async def stuck() -> bool:
        history = await handle.fetch_history()
        return any(e.event_type == EventType.EVENT_TYPE_WORKFLOW_TASK_FAILED for e in history.events)

    # Stuck on the bug after the withdrawal: Running, its Workflow Task failing.
    await wait_for("the transfer to get stuck on the bug", stuck)
    assert (await handle.describe()).status == WorkflowExecutionStatus.RUNNING

    setup.control.set(q(queue, FIXED_VERSION))
    await setup.manager.sync()
    result = await asyncio.wait_for(handle.result(), 60)

    assert result.withdrawalId and result.depositId, f"result {result} has both confirmations"
    # The fixed Worker replayed validate and withdraw from history: neither ran again.
    assert steps_run(setup.api.calls) == {
        "validate": 1,
        "withdraw": 1,
        "deposit": 1,
        "bank withdraw": 1,
        "bank deposit": 1,
    }
    # The old Worker stopped before the new one started.
    assert setup.control.reports == [
        f"{queue} v1-bug started",
        f"{queue} v1-bug stopped",
        f"{queue} v2-fixed started",
    ]


async def test_leaves_another_browsers_worker_alone_when_one_browser_deploys(setup: Setup) -> None:
    setup.control.set(q("bug-alice", BUG_VERSION), q("bug-bob", BUG_VERSION))
    await setup.manager.sync()

    setup.control.set(q("bug-alice", FIXED_VERSION), q("bug-bob", BUG_VERSION))
    await setup.manager.sync()

    assert setup.manager.versions() == {"bug-alice": FIXED_VERSION, "bug-bob": BUG_VERSION}
    bob = [r for r in setup.control.reports if r.startswith("bug-bob")]
    assert bob == ["bug-bob v1-bug started"], "bob's Worker started once and never stopped"


async def test_stops_the_worker_of_a_queue_that_drops_off_the_list(setup: Setup) -> None:
    setup.control.set(q("bug-alice", BUG_VERSION))
    await setup.manager.sync()

    setup.control.set()
    await setup.manager.sync()

    assert setup.manager.versions() == {}
    assert setup.control.reports[-1] == "bug-alice v1-bug stopped"


async def test_stops_every_worker_when_run_is_stopped(setup: Setup) -> None:
    setup.control.set(q("bug-alice", BUG_VERSION))
    stop = asyncio.Event()
    running = asyncio.create_task(setup.manager.run(stop))
    await wait_for("run to start the Worker", lambda: len(setup.manager.versions()) > 0, 10)

    stop.set()
    await running

    assert setup.manager.versions() == {}
    assert setup.control.reports[-1] == "bug-alice v1-bug stopped"


async def test_keeps_checking_when_the_api_fails(setup: Setup) -> None:
    calls = 0

    async def failing() -> list[BugQueue]:
        nonlocal calls
        calls += 1
        raise RuntimeError("API restarting")

    setup.control.bug_queues = failing  # type: ignore[method-assign]
    stop = asyncio.Event()
    running = asyncio.create_task(setup.manager.run(stop))
    await wait_for("a second check", lambda: calls >= 2, 10)
    stop.set()
    await running

    assert setup.manager.versions() == {}
