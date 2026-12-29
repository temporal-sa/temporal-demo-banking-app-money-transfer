"""The Bug in Workflow scenario's Workers, one per browser."""

from __future__ import annotations

import asyncio
import logging
import os
import socket
from dataclasses import dataclass
from datetime import timedelta
from typing import Protocol

from temporalio.client import Client
from temporalio.worker import PollerBehaviorSimpleMaximum, Worker

from banking_workflows.activities import TransferActivities
from banking_workflows.backend import BugQueue
from banking_workflows.bug_workflow import (
    AccountTransferWorkflowRecoverableFailure,
    AccountTransferWorkflowRecoverableFailureFixed,
)

# The Bug in Workflow code versions: v1 has the bug, v2 has the fix.
BUG_VERSION = "v1"
FIXED_VERSION = "v2"

# How often the manager asks the API which queues to run, in seconds.
SYNC_INTERVAL = 2.0


class BugControl(Protocol):
    """The API, as the manager uses it."""

    async def bug_queues(self) -> list[BugQueue]: ...

    async def report_worker(self, task_queue: str, identity: str, version: str, state: str) -> None: ...


@dataclass
class _Running:
    version: str
    identity: str
    worker: Worker
    task: asyncio.Task[None] | None = None


class BugWorkerManager:
    """Runs the Bug in Workflow scenario's Workers: one per browser, each on
    that browser's own Task Queue, so "Deploy code fix" in one browser changes
    only that browser's Worker.

    Every couple of seconds it asks the API which queues to run and with which
    version of the code. For a new queue it starts a Worker. When a queue's
    version changes, it stops the old Worker before it starts the new one, so
    the two versions never poll the same queue at once. When a queue drops off
    the list, it stops its Worker. The main Worker, on the shared queue, isn't
    touched.
    """

    def __init__(
        self,
        client: Client,
        activities: TransferActivities,
        control: BugControl,
        logger: logging.Logger | None = None,
    ) -> None:
        self.client = client
        self.activities = activities
        self.control = control
        self.logger = logger or logging.getLogger(__name__)
        self._running: dict[str, _Running] = {}
        # Syncs and the final stop run one at a time.
        self._lock = asyncio.Lock()

    async def run(self, stop: asyncio.Event) -> None:
        """Checks the API every two seconds until stop is set, then stops
        every Worker it started."""
        try:
            while not stop.is_set():
                try:
                    await self.sync()
                except Exception as err:  # noqa: BLE001
                    # The API may be restarting; the next check tries again.
                    if not stop.is_set():
                        self.logger.warning("Bug in Workflow Workers: couldn't check the API: %r", err)
                try:
                    await asyncio.wait_for(stop.wait(), SYNC_INTERVAL)
                except TimeoutError:
                    pass
        finally:
            await self.stop_all()

    async def sync(self) -> None:
        """Makes one check: starts, swaps and stops Workers to match the API's list."""
        async with self._lock:
            queues = await self.control.bug_queues()
            wanted = {q.task_queue: q.version for q in queues}
            for queue, running in list(self._running.items()):
                if wanted.get(queue) != running.version:
                    await self._stop(queue)
            for queue, version in wanted.items():
                if queue in self._running:
                    continue
                try:
                    await self._start(queue, version)
                except Exception:
                    self.logger.exception("Bug in Workflow: couldn't start a Worker on %s", queue)

    def versions(self) -> dict[str, str]:
        """The queues with a Worker now, and each one's version."""
        return {queue: r.version for queue, r in self._running.items()}

    async def stop_all(self) -> None:
        """Stops every Worker it started, all at once, so a shutdown takes no
        longer than the slowest one."""
        async with self._lock:
            await asyncio.gather(*(self._stop(queue) for queue in list(self._running)))

    async def _start(self, queue: str, version: str) -> None:
        fixed = version == FIXED_VERSION
        identity = ("v2-fixed@" if fixed else "v1-bug@") + process_name()
        # Few slots and pollers: one browser's transfers need little, and each
        # of these Workers holds open long polls to Temporal, up to
        # BANKING_MAX_BUG_WORKERS of them per process.
        worker = Worker(
            self.client,
            task_queue=queue,
            identity=identity,
            workflows=[
                AccountTransferWorkflowRecoverableFailureFixed
                if fixed
                else AccountTransferWorkflowRecoverableFailure
            ],
            activities=self.activities.all(),
            max_concurrent_workflow_tasks=2,
            max_concurrent_activities=5,
            workflow_task_poller_behavior=PollerBehaviorSimpleMaximum(maximum=2),
            activity_task_poller_behavior=PollerBehaviorSimpleMaximum(maximum=1),
            max_cached_workflows=10,
            graceful_shutdown_timeout=timedelta(seconds=5),
        )
        running = _Running(version=version, identity=identity, worker=worker)
        running.task = asyncio.create_task(self._run_worker(queue, running))
        self._running[queue] = running
        await self.control.report_worker(queue, identity, version, "started")
        self.logger.info("Bug in Workflow: started Worker %s on %s", identity, queue)

    async def _run_worker(self, queue: str, running: _Running) -> None:
        try:
            await running.worker.run()
        except Exception:
            self.logger.exception(
                "Bug in Workflow: Worker %s on %s failed", running.identity, queue
            )
            # The next check starts a new one. _stop reports the Workers it
            # stops, so report only one that failed while still listed.
            if self._running.get(queue) is running:
                del self._running[queue]
                await self.control.report_worker(queue, running.identity, running.version, "stopped")

    async def _stop(self, queue: str) -> None:
        running = self._running.pop(queue, None)
        if running is None:
            return
        if running.task is not None and not running.task.done():
            # shutdown() waits for run() to stop polling and for in-flight
            # Activities, up to graceful_shutdown_timeout.
            await running.worker.shutdown()
            await running.task
        await self.control.report_worker(queue, running.identity, running.version, "stopped")
        self.logger.info("Bug in Workflow: stopped Worker %s on %s", running.identity, queue)


def process_name() -> str:
    """pid@host, as the SDK's own default Worker identity has it."""
    return f"{os.getpid()}@{socket.gethostname()}"
