# Deploying the Banking Transfer Demo

This is for whoever hosts the demo for other people. It covers how the server keeps presenters apart, the limits that protect a public deployment, and two less common setups: mTLS on Linux and a Worker on AWS Lambda. To run the demo yourself, see the [README](README.md). To present it, see the [RUNBOOK](RUNBOOK.md). For a direct Kubernetes deploy, see [deploy/k8s/README.md](deploy/k8s/README.md).

## Sessions and Demo Workspaces

Each browser gets its own demo. Presenters who share a deployment don't see or reset each other's work.

- The server gives each browser an HttpOnly `banking_session` cookie with a random ID. It keeps that browser's scenario, transfers, events and pending approvals in memory. A cookie the server didn't create, or no longer remembers, gets a new session.
- A new session starts on **Happy Path**.
- A session idle for 30 minutes (`BANKING_SESSION_TTL`) is dropped, with its transfers and event streams. A server restart drops all sessions.
- Memory stays bounded. At 5,000 sessions (`BANKING_MAX_SESSIONS`), a new session pushes out the most idle one. Past 20 transfers (`BANKING_MAX_TRANSFERS_PER_SESSION`), a session forgets its oldest finished transfer. A transfer counts as finished once it ends or its Workflow's execution timeout passes.
- Reset and a scenario change close the session's event streams. Closing one tab doesn't end the session, because every tab in a browser shares the cookie.
- Workflow IDs look like `transfer-<task queue>-<session tag>-<transfer id>`. The transfer ID is a UUID. The session tag is a hash of the session ID, so the session ID never reaches Temporal.
- Each Workflow has a 5-minute execution timeout (`BANKING_WORKFLOW_EXECUTION_TIMEOUT`), so a stuck transfer doesn't stay Running.
- Activities report progress and approvals to `/api/internal/*` by Workflow ID. The server sends each report to the session that started the transfer. These routes are only on the internal port, 8001. Compose doesn't publish that port, except on `127.0.0.1` under `make ide`. The public port, 8000, has no `/api/internal` routes.
- Every listener on a transfer's event stream gets every event, and a reconnect replays them.

The demo works with the tmprl-demo.cloud catalog's Demo Workspaces. Each Demo Workspace has its own Temporal dev server, so its transfers don't mix with anyone else's. The catalog points the server and the Worker at it with `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_UI_URL` and `TEMPORAL_UI_NAMESPACE`. The catalog can delete the Worker, or scale it to zero, while the app stays up.

Every Activity has a 5-second start-to-close timeout and retries without limit, except when the bank rejects a request, which isn't retried. So if the Worker is missing, a transfer waits for it and carries on when it returns, as long as that happens within the 5-minute execution timeout.

The server also reads `TEMPORAL_TASK_QUEUE` (default `MoneyTransfer`) and puts the queue in the Workflow ID. This lets deployments share a Namespace on separate queues.

## Limits for public traffic

The public port guards a public deployment, and its Temporal usage, against abuse. Each limit is a server setting. The defaults leave plenty of room for a presenter clicking quickly.

| Setting | Default | What it limits |
|---|---|---|
| `BANKING_RATE_LIMIT_RPS`, `BANKING_RATE_LIMIT_BURST` | 20, 40 | Requests per second from one client IP, on any path. Over it: 429 with `Retry-After`. |
| `BANKING_TRANSFER_RATE_LIMIT_RPS`, `BANKING_TRANSFER_RATE_LIMIT_BURST` | 1, 5 | Transfer starts per second from one client IP. Over it: 429 with `Retry-After`. |
| `BANKING_MAX_BODY_BYTES` | 4096 | Request body size. Over it: 413. |
| `BANKING_MIN_TRANSFER_AMOUNT`, `BANKING_MAX_TRANSFER_AMOUNT` | 0.01, 1000000 | A transfer's amount. Outside it, an unknown account, or the same account twice: 422, and no Workflow starts. |
| `BANKING_MAX_OPEN_TRANSFERS_PER_SESSION` | 3 | Unfinished transfers per browser. Over it: 429 until one finishes. (`BANKING_MAX_TRANSFERS_PER_SESSION` limits how many transfers a session remembers, not how many it may start.) |
| `BANKING_MAX_OPEN_TRANSFERS` | 300 | Unfinished transfers on the server. Over it: 503 until one finishes. |
| `BANKING_MAX_BUG_WORKERS` | 10 | Browsers running Bug in Workflow at once. Each gets its own Task Queue and a small Worker in every Worker process. Over it: 429 until one is idle for the execution timeout plus 1 minute (6 minutes by default). |
| `BANKING_TRUSTED_PROXIES` | none | Comma-separated IPs or CIDRs whose `X-Forwarded-For` header is trusted. |

A transfer stays open until it ends or its Workflow's execution timeout passes. A reset doesn't free its place, because its Workflow keeps running. At the timeout, the server ends the transfer's event stream with `transfer_complete` and `final_status` `timed_out`, if nothing ended it first. A denial ends the stream and frees the transfer's place at once.

The app sends no CORS headers and refuses a cross-origin POST with 403.

The client IP is the address that opened the connection, unless that address is a trusted proxy. Then it's the last `X-Forwarded-For` entry, which is the address that connected to the proxy. Behind a proxy, set `BANKING_TRUSTED_PROXIES` to the proxy's address range. Leave it unset locally: a `curl` from your machine arrives from the Docker network, and trusting that would let it pick its own IP.

## mTLS key permissions on Linux

The containers don't run as root. The server and the Python, Go, Java, Ruby, PHP and Rust Workers run as UID 10001. The TypeScript Worker runs as UID 1000, and the .NET Worker as UID 1654. Docker mounts your cert and key files with their owner and mode from your machine. If your key has mode `600` and belongs to you, the containers can't read it. The Worker and the server then stop at startup with a "Permission denied" error on `/certs/client.key`.

To fix it, copy the key into a folder only you can open, give the copy mode `644`, and point `TEMPORAL_KEY_PATH` at the copy:

```bash
mkdir -m 700 ~/.temporal-demo-certs
install -m 644 /path/to/client.key ~/.temporal-demo-certs/client.key
```

Docker opens the folder as root, so the folder's `700` mode doesn't block the containers. Or keep the key at `600` and run the containers as your own user: add a Compose override file that sets `user: "<uid>:<gid>"` on the server and Worker services, using the numbers from `id -u` and `id -g`. On macOS, Docker Desktop and Colima can hide this problem. If you see the same error there, use the same fix.

## AWS Lambda Worker

The Python Worker also comes as an image for Temporal Serverless Workers on AWS Lambda. It runs five scenarios. It doesn't run Bug in Workflow, which needs a long-running Worker per browser.

```bash
docker build -f docker/worker-python-lambda.Dockerfile -t banking-demo-lambda-worker .
```

The image uses the AWS Lambda Python runtime. Its handler is:

```text
banking_workflows.lambda_worker.lambda_handler
```

Set these environment variables on the Lambda function:

| Variable | Purpose |
|---|---|
| `TEMPORAL_ADDRESS` | Temporal Cloud address, with the port |
| `TEMPORAL_NAMESPACE` | Temporal Namespace |
| `TEMPORAL_API_KEY` | API key. Preferred for Lambda |
| `TEMPORAL_TASK_QUEUE` | Default `MoneyTransfer` |
| `TEMPORAL_WORKER_DEPLOYMENT_NAME` | Worker Deployment name. Default `banking-transfer-demo` |
| `TEMPORAL_WORKER_BUILD_ID` | Worker Deployment Version build ID. It must match the version registered in Temporal |
| `TEMPORAL_WORKER_VERSIONING_BEHAVIOR` | `PINNED` by default, or `AUTO_UPGRADE` |
| `BANKING_BACKEND_URL` | The server's internal port, 8001, as the Lambda reaches it. The Worker reports progress and approvals there. Keep this port off the internet |
| `BANKING_ENCRYPT` | `1` to keep payload encryption on |

For mTLS, the handler reads `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`, or the SDK's names `TEMPORAL_TLS_CLIENT_CERT_PATH` and `TEMPORAL_TLS_CLIENT_KEY_PATH`. The files must be inside the Lambda runtime.

When you create the Worker Deployment Version in Temporal, use the same deployment name, build ID, Task Queue and Lambda function ARN that you deployed in AWS.
