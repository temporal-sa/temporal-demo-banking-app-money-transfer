"""Calls from the Worker to the app's server: step updates, approvals and
Bug in Workflow Worker reports."""

from __future__ import annotations

import asyncio
import logging
from dataclasses import dataclass
from datetime import datetime
from typing import Any

import aiohttp

from banking_workflows.models import TransferInput

# How many keep-alive connections the Worker holds open to the API.
MAX_CONNECTIONS_PER_HOST = 64

# CALLBACK_TIMEOUT bounds one call to the API, in seconds, connection and body
# included. An Activity makes up to two callbacks around about a second of
# work, so this keeps a slow API well inside the Activities' 5 s StartToClose
# timeout. Timing out there would retry the Activity and replay its UI events.
CALLBACK_TIMEOUT = 1.0


def now() -> str:
    """The local time with its offset, to the second, as Go's RFC 3339."""
    return datetime.now().astimezone().isoformat(timespec="seconds")


class HttpSession:
    """One aiohttp session per event loop, created on first use. A session
    only works on the loop that created it, and a Lambda Worker may run each
    invocation on a new loop."""

    def __init__(self, timeout: float) -> None:
        self._timeout = aiohttp.ClientTimeout(total=timeout)
        self._session: aiohttp.ClientSession | None = None
        self._loop: asyncio.AbstractEventLoop | None = None

    def get(self) -> aiohttp.ClientSession:
        loop = asyncio.get_running_loop()
        if self._session is None or self._session.closed or self._loop is not loop:
            self._session = aiohttp.ClientSession(
                timeout=self._timeout,
                connector=aiohttp.TCPConnector(limit_per_host=MAX_CONNECTIONS_PER_HOST),
            )
            self._loop = loop
        return self._session

    async def close(self) -> None:
        if self._session is not None and self._loop is asyncio.get_running_loop():
            await self._session.close()
        self._session = None


@dataclass
class BugQueue:
    """One Bug in Workflow queue to run, as the API lists it."""

    task_queue: str
    version: str


class BackendClient:
    """Pushes step updates, approvals and Bug in Workflow Worker reports to the
    API, and asks it which Bug in Workflow queues to run. Every push is best
    effort: a missed UI update shouldn't fail the Activity. With no URL, calls
    do nothing."""

    def __init__(self, base_url: str, logger: logging.Logger | None = None) -> None:
        self.base_url = base_url.rstrip("/")
        self.logger = logger or logging.getLogger(__name__)
        self._http = HttpSession(CALLBACK_TIMEOUT)

    async def emit(
        self,
        workflow_id: str,
        step: str,
        status: str,
        *,
        attempt: int = 1,
        max_attempts: int = 1,
        error: str = "",
        detail: str = "",
    ) -> None:
        """Sends a step update for the browser."""
        event: dict[str, Any] = {
            "workflow_id": workflow_id,
            "step": step,
            "status": status,
            "attempt": attempt,
            "max_attempts": max_attempts,
            "detail": detail,
            "timestamp": now(),
        }
        if error:
            event["error"] = error
        await self._send("POST", "/api/internal/events", event)

    async def register_approval(self, workflow_id: str, input: TransferInput) -> None:
        """Adds a pending approval."""
        await self._send(
            "POST",
            f"/api/internal/pending-approvals/{workflow_id}",
            {
                "from_account": input.fromAccount,
                "to_account": input.toAccount,
                "amount": input.amount,
                "created_at": now(),
            },
        )

    async def remove_approval(self, workflow_id: str) -> None:
        """Drops a pending approval."""
        await self._send("DELETE", f"/api/internal/pending-approvals/{workflow_id}", None)

    async def bug_queues(self) -> list[BugQueue]:
        """Lists the Bug in Workflow queues to run, and with which version of
        the code."""
        if not self.base_url:
            return []
        path = "/api/internal/bug-queues"
        async with self._http.get().get(self.base_url + path) as response:
            if response.status != 200:
                raise RuntimeError(f"GET {path}: {response.status}")
            body = await response.json()
        return [BugQueue(task_queue=q["task_queue"], version=q["version"]) for q in body]

    async def report_worker(self, task_queue: str, identity: str, version: str, state: str) -> None:
        """Tells the API a Bug in Workflow Worker started or stopped, so the
        browser can show it."""
        await self._send(
            "POST",
            "/api/internal/bug-workers",
            {"task_queue": task_queue, "identity": identity, "version": version, "state": state},
        )

    async def close(self) -> None:
        await self._http.close()

    async def _send(self, method: str, path: str, body: Any) -> None:
        if not self.base_url:
            return
        try:
            async with self._http.get().request(method, self.base_url + path, json=body) as response:
                # Read to the end so the connection goes back to the pool.
                await response.read()
                if not 200 <= response.status <= 299:
                    self.logger.warning(
                        "API callback was rejected: method=%s path=%s status=%d",
                        method,
                        path,
                        response.status,
                    )
        except Exception as err:  # noqa: BLE001 - best effort. A cancellation still stops the call.
            self.logger.warning(
                "API callback failed: method=%s path=%s error=%s", method, path, repr(err)
            )
