"""Test helpers: a fake API and bank on a free port, and a wait loop."""

from __future__ import annotations

import asyncio
import json
import re
import time
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field

from aiohttp import web

from banking_workflows.models import TransferInput

SMALL = TransferInput(amount=100, fromAccount="ACC-001", toAccount="ACC-002")
LARGE = TransferInput(amount=1_500, fromAccount="ACC-001", toAccount="ACC-002")


@dataclass
class Callback:
    method: str
    path: str
    body: str


# Returns (status, body), or None to never answer.
Handler = Callable[[Callback], "tuple[int, str] | None"]


@dataclass
class FakeServer:
    """An HTTP server on a free port that keeps every request and answers with
    its handler."""

    handler: Handler
    url: str = ""
    calls: list[Callback] = field(default_factory=list)
    _runner: web.AppRunner | None = None

    async def start(self) -> FakeServer:
        async def handle(request: web.Request) -> web.Response:
            call = Callback(request.method, request.path, await request.text())
            self.calls.append(call)
            reply = self.handler(call)
            if reply is None:
                await asyncio.Event().wait()  # Hangs until the client gives up.
            status, body = reply  # type: ignore[misc]
            return web.Response(status=status, text=body, content_type="application/json")

        app = web.Application()
        app.router.add_route("*", "/{tail:.*}", handle)
        self._runner = web.AppRunner(app, shutdown_timeout=0.1, handle_signals=False)
        await self._runner.setup()
        site = web.TCPSite(self._runner, "127.0.0.1", 0)
        await site.start()
        port = site._server.sockets[0].getsockname()[1]  # type: ignore[union-attr]
        self.url = f"http://127.0.0.1:{port}"
        return self

    async def close(self) -> None:
        if self._runner is not None:
            await self._runner.cleanup()


def fake_api(deposit_fails: bool = False) -> FakeServer:
    """A stand-in for the app's server: it plays the bank, failing deposits
    with 422 when deposit_fails is set, and answers every other call with 200."""

    def handler(call: Callback) -> tuple[int, str]:
        if deposit_fails and call.path.startswith("/api/internal/bank/deposit/"):
            return 422, '{"detail":"Account is invalid"}'
        if call.path.startswith("/api/internal/bank/"):
            return 200, '{"status":"ok","confirmation_id":"CONF-1"}'
        return 200, '{"ok":true}'

    return FakeServer(handler)


async def wait_for(
    what: str, check: Callable[[], bool | Awaitable[bool]], timeout: float = 30
) -> None:
    """Waits until check returns True, or fails after timeout seconds."""
    deadline = time.monotonic() + timeout
    while True:
        result = check()
        if not isinstance(result, bool):
            result = await result
        if result:
            return
        if time.monotonic() > deadline:
            raise AssertionError(f"Timed out waiting for {what}")
        await asyncio.sleep(0.1)


def steps_run(calls: list[Callback]) -> dict[str, int]:
    """The step events and bank calls in a list of callbacks, counted: what a
    step that ran again would repeat."""
    ran: dict[str, int] = {}
    for call in calls:
        if call.path == "/api/internal/events":
            event = json.loads(call.body)
            if event["status"] == "running":
                ran[event["step"]] = ran.get(event["step"], 0) + 1
        bank = re.match(r"^/api/internal/bank/([^/]+)/", call.path)
        if bank:
            key = f"bank {bank.group(1)}"
            ran[key] = ran.get(key, 0) + 1
    return ran
