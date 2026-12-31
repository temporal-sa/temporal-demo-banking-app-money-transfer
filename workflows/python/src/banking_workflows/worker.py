"""Runs the money transfer Workflows and Activities."""

from __future__ import annotations

import asyncio
import dataclasses
import logging
import os
import signal
from datetime import timedelta

import temporalio.converter
from temporalio.client import Client, ClientConnectConfig, TLSConfig
from temporalio.worker import Worker, WorkerConfig

from banking_workflows.account_transfer_workflow import AccountTransferWorkflow
from banking_workflows.activities import TransferActivities
from banking_workflows.backend import BackendClient
from banking_workflows.bank import BankClient
from banking_workflows.bug_workers import BugWorkerManager
from banking_workflows.models import TASK_QUEUE

_TRUE_ENV_VALUES = {"1", "true", "yes", "on"}

# How long in-flight Activities get to finish on shutdown. Under Docker's
# 10-second stop grace period, with time left to close the clients.
SHUTDOWN_TIMEOUT = timedelta(seconds=8)


def _env_enabled(name: str) -> bool:
    return os.getenv(name, "").lower() in _TRUE_ENV_VALUES


def _first_env(*names: str) -> str:
    for name in names:
        value = os.getenv(name, "")
        if value:
            return value
    return ""


def build_data_converter() -> temporalio.converter.DataConverter:
    data_converter = temporalio.converter.default()
    if _env_enabled("BANKING_ENCRYPT"):
        from banking_workflows.codec import EncryptionCodec

        print("Encrypting payloads")
        data_converter = dataclasses.replace(data_converter, payload_codec=EncryptionCodec())
    return data_converter


def build_client_connect_config(
    *, default_address: str = "127.0.0.1:7233", default_namespace: str = "default"
) -> ClientConnectConfig:
    address = os.getenv("TEMPORAL_ADDRESS", default_address)
    namespace = os.getenv("TEMPORAL_NAMESPACE", default_namespace)
    tls_cert_path = _first_env("TEMPORAL_CERT_PATH", "TEMPORAL_TLS_CLIENT_CERT_PATH")
    tls_key_path = _first_env("TEMPORAL_KEY_PATH", "TEMPORAL_TLS_CLIENT_KEY_PATH")
    api_key = os.getenv("TEMPORAL_API_KEY", "")

    kwargs: ClientConnectConfig = {
        "target_host": address,
        "namespace": namespace,
        "data_converter": build_data_converter(),
    }

    # Prefer API key auth
    if api_key:
        print("Using API key auth")
        print(f"  Address:   {address}")
        print(f"  Namespace: {namespace}")
        kwargs["api_key"] = api_key
        kwargs["tls"] = True
    # Fallback to mTLS
    elif tls_cert_path and tls_key_path:
        print("Using mTLS auth")
        print(f"  Address:   {address}")
        print(f"  Namespace: {namespace}")
        print(f"  Cert:      {tls_cert_path}")
        print(f"  Key:       {tls_key_path}")
        with open(tls_cert_path, "rb") as f:
            cert = f.read()
        with open(tls_key_path, "rb") as f:
            key = f.read()
        kwargs["tls"] = TLSConfig(client_cert=cert, client_private_key=key)

    return kwargs


def build_activities() -> tuple[TransferActivities, BackendClient]:
    """The Activities, with clients for the API and the bank at BANKING_BACKEND_URL."""
    backend_url = os.getenv("BANKING_BACKEND_URL", "")
    backend = BackendClient(backend_url)
    return TransferActivities(backend, BankClient(backend_url)), backend


def build_worker_config(activities: TransferActivities) -> WorkerConfig:
    """The main Worker: every scenario but Bug in Workflow, on the shared queue.
    The caller closes the activities' clients when the Worker stops."""
    return {
        "task_queue": os.getenv("TEMPORAL_TASK_QUEUE") or TASK_QUEUE,
        "workflows": [AccountTransferWorkflow],
        "activities": activities.all(),
    }


async def build_client() -> Client:
    return await Client.connect(**build_client_connect_config())


async def run_worker(client: Client | None = None) -> None:
    if client is None:
        client = await build_client()

    activities, backend = build_activities()
    worker_config = build_worker_config(activities)
    worker = Worker(client, **worker_config, graceful_shutdown_timeout=SHUTDOWN_TIMEOUT)

    # On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and
    # give in-flight Activities up to graceful_shutdown_timeout to finish.
    # The main Worker and the Bug in Workflow Workers stop at the same time,
    # so the whole shutdown fits in Docker's 10-second stop grace period.
    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        try:
            loop.add_signal_handler(sig, stop.set)
        except NotImplementedError:  # Windows: Ctrl-C raises KeyboardInterrupt instead.
            pass

    running = asyncio.create_task(worker.run())
    # If the main Worker fails, stop the Bug in Workflow Workers as well.
    running.add_done_callback(lambda _: stop.set())
    print(f"Python worker started, listening on task queue: {worker_config['task_queue']}")

    # Bug in Workflow runs on each browser's own queue, with its own Worker.
    # run returns once stop is set, after stopping those Workers.
    bug_workers = asyncio.create_task(BugWorkerManager(client, activities, backend).run(stop))
    await stop.wait()

    async def stop_main_worker() -> None:
        if not running.done():
            await worker.shutdown()

    try:
        await asyncio.gather(stop_main_worker(), bug_workers)
        await running
    finally:
        await backend.close()
        await activities.bank.close()


def main() -> None:
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s | %(levelname)s | %(filename)s:%(lineno)s | %(message)s",
    )
    asyncio.run(run_worker())


if __name__ == "__main__":
    main()
