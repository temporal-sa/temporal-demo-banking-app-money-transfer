# Banking Transfer Demo — Temporal Money Transfer

A live, interactive demo showing how [Temporal](https://temporal.io) handles money transfers with durable execution. Send money through an iPhone-style banking app, watch the behind-the-scenes workflow execute in real time, and explore six different scenarios — from happy path to API downtime to human-in-the-loop approval.

![App demo gif](./.images/app-demo.gif)

## Quick Start

**Prerequisites:** Docker with Compose, and `make`. Everything else, including the Temporal dev server, runs in containers.

```bash
make demo                                  # Local Temporal dev server
make demo ENCRYPT=1                        # Local + payload encryption
make demo CLOUD_ENV=cloud.env              # Temporal Cloud
make demo CLOUD_ENV=cloud.env ENCRYPT=1    # Cloud + encryption
make demo WORKER=go                        # Run the Worker in another SDK
make ide WORKER=java                       # Everything but the Worker, which you run from your IDE
make down                                  # Stop it
```

Open http://localhost:8000 once it's running. Temporal UI at http://localhost:8233. `make help` lists the other targets: `dev` for an edit loop, with a Vite dev server on :5173 and a server that rebuilds on save, `worker` to rebuild the Worker alone, `reset` to terminate running transfers and clear the server's state, `test`, and `logs`.

`./scripts/start.sh` is another launcher, with `--encrypt`, `--cloud-env <path>` and `--worker <language>`. It uses Docker when Docker is installed, and otherwise runs everything on the host. For a local Temporal server it always needs the [Temporal CLI](https://docs.temporal.io/cli). Without Docker it also needs [Go](https://go.dev/dl/), [uv](https://docs.astral.sh/uv/) and [Node.js](https://nodejs.org/).

To present the demo, follow [RUNBOOK.md](RUNBOOK.md): the walkthrough section by section, and where in the code each part happens.

## The Demo

### 1. Send a transfer (Happy Path)

Browse your accounts, pick a sender and recipient, enter an amount, and confirm. The behind-the-scenes panel shows each workflow activity executing. The code panel on the right shows the actual workflow code lighting up in real time. Drag the dividers between the three panels to resize them (double-click a divider to reset it), or fold a panel away with the button in its corner. The tabs under the code panel switch SDK language.

### 2. Explore the six scenarios

Click the **Scenario:** button in the top-right corner to switch scenarios:

| Scenario | What Happens | Key Temporal Feature |
|---|---|---|
| **Happy Path** | Validate, Withdraw, Deposit, Notify — all succeed | Basic workflow orchestration |
| **Advanced Visibility** | Same transfer as Happy Path; find transfers by their current step in the Temporal UI with the `Step` Search Attribute every transfer sets | Search attributes, observability |
| **Human-in-the-Loop** | Transfers over $1,000 wait up to 30 seconds for a bank employee to approve or deny | Signals, wait_condition, timeout |
| **API Downtime** | Withdraw fails 4 times, retries with backoff, then succeeds | Retry policies, exponential backoff |
| **Bug in Workflow** | A bug after the withdrawal pauses the transfer until you deploy a fix | Workflow Task retries, fixing running Workflows |
| **Invalid Account** | The deposit is rejected for good, and the withdrawal is reversed | Non-retryable errors, saga compensation |

### 3. Bank operations tab

Switch to the **Bank operations** tab to act as a bank employee. When running the Human-in-the-Loop scenario, pending transfers appear here for approval or denial. You can also press **Approve** or **Deny** in the **Waiting for approval** banner in the behind-the-scenes panel without leaving the customer app. If no one approves within 30 seconds, the workflow fails with `ApprovalTimeout`.

### 4. Inspect real workflows

The Temporal UI at http://localhost:8233 shows actual workflow executions with full event history.

## Every SDK

The same Workflow is implemented in all eight languages with a Temporal SDK, and the code panel has a tab for each. Pick the Worker with `WORKER`, which defaults to `python`:

```bash
make demo WORKER=typescript
make worker WORKER=typescript    # Rebuild and restart it alone
```

| Language | `WORKER=` | SDK |
|---|---|---|
| Python | `python` | `temporalio` |
| Go | `go` | `go.temporal.io/sdk` |
| TypeScript | `typescript` | `@temporalio/*` |
| Java | `java` | `io.temporal:temporal-sdk` |
| .NET | `dotnet` | `Temporalio` |
| Ruby | `ruby` | `temporalio` |
| PHP | `php` | `temporal/sdk` on RoadRunner |
| Rust | `rust` | `temporalio-sdk` |

Every Worker has the same two Workflow Types. `AccountTransferWorkflow` runs five scenarios: the code is the same for each, and the fake bank decides whether a step fails. `AccountTransferWorkflowRecoverableFailure` runs Bug in Workflow, on a Task Queue per browser, with a v1 that has the bug and a v2 that has the fix.

The server starts Workflows and sends Signals by name, so it works with any of them. They share the `MoneyTransfer` Task Queue, the `approveTransfer` and `denyTransfer` Signals, the `Step` Search Attribute, the step events and the codec format, so `ENCRYPT=1` works with every language and one codec server decrypts them all. Run one Worker at a time: they poll the same queue and their Activity names differ, so a second language would pick up tasks it can't run.

With `CLOUD_ENV`, the Workers read the same address, Namespace, API key and certificate settings, but only the Python Worker has been run against Temporal Cloud. The PHP Worker starts with `php serve.php`, which adds RoadRunner's TLS settings when an API key or client certificate is set; run it that way, not with `rr serve -c .rr.yaml`, to connect to Temporal Cloud from your IDE.

The catalog runs the Go Worker. The AWS Lambda image below is Python only.

## Payload Encryption

Launch with `ENCRYPT=1` to enable AES-GCM encryption on all workflow and activity payloads:

```bash
make demo ENCRYPT=1
```

This starts the worker with an encryption codec and a codec server on http://localhost:8081. The worker encrypts all payloads before they reach the Temporal server and decrypts them when they come back — the Temporal server never sees plaintext data.

**What you'll see in the Temporal UI:**
- All activity inputs/outputs show as `binary/encrypted` — unreadable
- To decrypt, click the 3D glasses icon in the Temporal UI and set the codec endpoint to `http://localhost:8081`
- Payloads are decrypted client-side in your browser — nothing goes back through the Temporal server

The server does not use the codec. It starts workflows and sends signals to Temporal, so a Workflow's start input stays readable; the Activity inputs and results are encrypted by the worker. The worker reports progress back to the server over plain HTTP on its internal port, 8001, outside of Temporal's data path.

## Temporal Cloud

To connect to Temporal Cloud instead of a local dev server:

```bash
cp cloud.env.example cloud.env
# Edit cloud.env with your namespace, address, and auth credentials
make demo CLOUD_ENV=cloud.env
```

The env file supports two authentication methods:

| Method | Variables |
|---|---|
| **API Key** (preferred) | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` |
| **mTLS certificates** | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_CERT_PATH`, `TEMPORAL_KEY_PATH` |

With `CLOUD_ENV`, no local Temporal server is started. The worker and the server connect directly to your Cloud namespace. Combine with `ENCRYPT=1` for encrypted payloads on Cloud.

**mTLS key file permissions on Linux.** The containers do not run as root. The server and the Python, Go, Java, Ruby, PHP and Rust Workers run as UID 10001, the TypeScript Worker as UID 1000 and the .NET Worker as UID 1654. Docker mounts `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH` into the containers with their host owner and mode. A key with mode `600` owned by your own user can't be read by those UIDs, and the Worker and the server stop at startup with a Permission denied error on `/certs/client.key`. To fix it, make a copy of the key for the demo that other users can read, inside a folder only you can open, and point `TEMPORAL_KEY_PATH` at the copy:

```bash
mkdir -m 700 ~/.temporal-demo-certs
install -m 644 /path/to/client.key ~/.temporal-demo-certs/client.key
```

Docker opens the folder on the host as root, so the folder's `700` mode doesn't stop the containers from reading the file. The other option is to run the containers as your own user and keep the key at mode `600`: add a Compose override file that sets `user: "<your uid>:<your gid>"` on the server and Worker services, with the numbers that `id -u` and `id -g` print. On macOS, Docker Desktop and Colima share files from your Mac in a way that can hide this problem; if you see the same error there, use the same fix.

## AWS Lambda Worker Container

The normal worker remains available through `uv run --package banking-demo-workflows worker` and `docker/worker-python.Dockerfile`. For Temporal Serverless Workers on AWS Lambda, build the Lambda-specific image:

```bash
docker build -f docker/worker-python-lambda.Dockerfile -t banking-demo-lambda-worker .
```

The image uses the AWS Lambda Python runtime and exposes this handler:

```text
banking_workflows.lambda_worker.lambda_handler
```

Set these Lambda environment variables when deploying the image:

| Variable | Purpose |
|---|---|
| `TEMPORAL_ADDRESS` | Temporal Cloud address, including port |
| `TEMPORAL_NAMESPACE` | Temporal namespace |
| `TEMPORAL_API_KEY` | API key auth, preferred for Lambda |
| `TEMPORAL_TASK_QUEUE` | Defaults to `MoneyTransfer` |
| `TEMPORAL_WORKER_DEPLOYMENT_NAME` | Worker Deployment name, defaults to `banking-transfer-demo` |
| `TEMPORAL_WORKER_BUILD_ID` | Worker Deployment Version build ID; must match the version registered in Temporal |
| `TEMPORAL_WORKER_VERSIONING_BEHAVIOR` | `PINNED` by default; can be `AUTO_UPGRADE` |
| `BANKING_BACKEND_URL` | The server's internal port, 8001, as the Lambda reaches it, for UI events and approvals. Keep that port off the internet |
| `BANKING_ENCRYPT` | Set to `1` to keep payload encryption enabled |

For mTLS, the handler also supports the existing `TEMPORAL_CERT_PATH` / `TEMPORAL_KEY_PATH` variables and the SDK names `TEMPORAL_TLS_CLIENT_CERT_PATH` / `TEMPORAL_TLS_CLIENT_KEY_PATH`, as long as the cert and key files are available inside the Lambda runtime.

When creating the Temporal Worker Deployment Version, use the same deployment name, build ID, task queue, and Lambda function ARN that you deployed in AWS.

## Architecture

```
Browser (React + Vite + Tailwind)
    | REST + SSE, port 8000
Go server (server/)
    |-- The built SPA, embedded in the binary
    |-- Browser sessions (scenario, transfers, events per browser)
    |-- Internal API on port 8001 (Worker events and approvals, by Workflow ID)
    +-- Temporal client (starts workflows, sends signals)
           |
Temporal Dev Server (container, local profile)
           |
Worker in any SDK [encrypts/decrypts payloads when ENCRYPT=1]
    |-- The transfer Workflow and the Bug in Workflow Workflow
    +-- Activities -> the server's internal API on 8001

Codec Server (optional, ENCRYPT=1 only)
    |-- POST /encode — encrypts payloads
    +-- POST /decode — decrypts payloads for Temporal UI
```

The Python Worker has two Workflows:
- **`AccountTransferWorkflow`** in `account_transfer_workflow.py`, for five scenarios on the `MoneyTransfer` queue
- **Bug in Workflow** in `bug_workflow.py`: a v1 class with the bug and a v2 class with the fix, under one Workflow Type. `bug_workers.py` runs each on a small Worker per browser queue.

The Workers in the other SDKs split the code the same way.

## Transfer Flow

1. **Validate** — check accounts exist and amount is valid
2. **[Approval]** — wait up to 30 seconds for a bank employee's Signal (transfers over 1,000 only), before any money moves
3. **Withdraw** — remove funds from source account (retries on API Downtime)
4. **Deposit** — add funds to destination account
5. **Notify** — send success notification

**Compensation (saga pattern):** If the deposit fails for good, the workflow reverses the withdrawal automatically. No manual intervention needed.

## Sessions and crashable workspaces

Each browser gets its own demo, so presenters sharing a deployment don't see or reset each other's work:

- The server sets an HttpOnly `banking_session` cookie holding a random ID it minted. It keeps that browser's scenario, transfers, events and pending approvals in memory. A cookie the server didn't mint, or doesn't remember, gets a new session.
- A new session starts on **Happy Path**. A background sweep drops a session idle for 30 minutes (`BANKING_SESSION_TTL`) with its transfers and event streams, and a server restart drops them all. Memory stays bounded under a flood: at 5,000 sessions (`BANKING_MAX_SESSIONS`) a new one evicts the most idle, and past 20 transfers (`BANKING_MAX_TRANSFERS_PER_SESSION`) a session drops its oldest finished transfer; a running one is never dropped. Reset and a scenario change also close the session's streams. There's no close-tab beacon: every tab of a browser shares the cookie, so one tab closing mustn't wipe the others.
- Workflow IDs are `transfer-<task queue>-<session tag>-<transfer id>`. The transfer ID is a UUID. The session tag is a hash of the session ID, so the ID itself never reaches Temporal. Each Workflow has a 5-minute execution timeout (`BANKING_WORKFLOW_EXECUTION_TIMEOUT`), so a stuck transfer doesn't stay Running.
- Activities report progress and approvals to `/api/internal/*` by Workflow ID, and the server routes each report to the session that started the transfer. Those routes are served only on the internal port, 8001, which Compose doesn't publish; the public port, 8000, has no `/api/internal` routes. Every listener on a transfer's event stream gets every event, and a reconnect replays them.

The demo supports the tmprl-demo.cloud catalog's crashable workspaces. Each crashable workspace runs on its own Temporal dev server, which the catalog points the server and the Worker at with `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE` and `TEMPORAL_UI_URL`, so its transfers don't mix with anyone else's. The catalog can delete the Worker, or scale it to zero, while the app stays up. The server still honours `TEMPORAL_TASK_QUEUE` (default `MoneyTransfer`) and puts the queue in the Workflow ID, for deployments that share a Namespace on separate queues. Every Activity has a 5-second start-to-close timeout and unlimited retries, so a transfer waits out a missing Worker and carries on when one returns.

## Limits for public traffic

The public port protects a public deployment, and its Temporal usage, from abuse. Every limit is an environment setting on the server; the defaults leave a presenter clicking quickly through transfers well inside them.

| Setting | Default | What it limits |
|---|---|---|
| `BANKING_RATE_LIMIT_RPS`, `BANKING_RATE_LIMIT_BURST` | 20, 40 | Requests per second per client IP, any path. Over it: 429 with `Retry-After`. |
| `BANKING_TRANSFER_RATE_LIMIT_RPS`, `BANKING_TRANSFER_RATE_LIMIT_BURST` | 1, 5 | Transfer starts per second per client IP. Over it: 429 with `Retry-After`. |
| `BANKING_MAX_BODY_BYTES` | 4096 | Request body size. Over it: 413. |
| `BANKING_MIN_TRANSFER_AMOUNT`, `BANKING_MAX_TRANSFER_AMOUNT` | 0.01, 1000000 | A transfer's amount. Outside it, an unknown account or the same account twice: 422, and no Workflow starts. |
| `BANKING_MAX_OPEN_TRANSFERS_PER_SESSION` | 3 | Unfinished transfers per browser. Over it: 429 until one finishes. (`BANKING_MAX_TRANSFERS_PER_SESSION` bounds the transfers a session remembers, not the ones it may start.) |
| `BANKING_MAX_OPEN_TRANSFERS` | 300 | Unfinished transfers on the server. Over it: 503 until one finishes. |
| `BANKING_MAX_BUG_WORKERS` | 10 | Browsers running Bug in Workflow at once. Each one gets its own Task Queue and its own small Worker in every Worker process. Over it: 429 until one goes idle for 6 minutes. |
| `BANKING_TRUSTED_PROXIES` | none | Comma-separated IPs or CIDRs whose `X-Forwarded-For` is believed. |

A transfer stays open until an update ends it or its Workflow's execution timeout passes; a reset doesn't free its place, since its Workflow keeps running. At that deadline the server also ends the transfer's event stream with `transfer_complete` and `final_status` `timed_out`, unless an update ended it first. A denial ends the stream at once, but the transfer stays open until the Worker reports the approval window closed. The app sends no CORS headers, and refuses a cross-origin POST (403).

The client IP is the TCP peer unless that peer is a trusted proxy; then it is the rightmost `X-Forwarded-For` entry, the address that connected to the proxy. On tmprl-demo.cloud, TLS ends at the NLB, Traefik gets the client's address by proxy protocol and overwrites any `X-Forwarded-For` an internet client sends, so set `BANKING_TRUSTED_PROXIES` to the cluster's pod or VPC range there. Leave it unset locally: a host `curl` arrives from the Docker bridge, and trusting that would let it choose its own IP.

## Project Structure

```
├── frontend/              # React 19 + Vite + TypeScript + Tailwind 4
│   └── src/components/    # AccountsList, TransferTracker, BankOperations, etc.
├── server/                # Go server: the SPA, the browser API and the Workers' callbacks
├── workflows/
│   ├── python/            # Python worker: the transfer Workflow, the Bug in Workflow code, Activities and tests
│   │   └── src/banking_workflows/
│   │       ├── codec.py           # AES-GCM PayloadCodec (used when ENCRYPT=1)
│   │       └── codec_server.py    # HTTP codec server for Temporal UI decryption
│   ├── go/                # Go worker
│   ├── typescript/        # TypeScript worker
│   ├── java/              # Java worker
│   ├── dotnet/            # .NET worker
│   ├── ruby/              # Ruby worker
│   ├── php/               # PHP worker, run by RoadRunner
│   └── rust/              # Rust worker
├── docker/                # Dockerfiles (with test stages)
├── docker-compose.yml     # Dev server (local profile), backend (the Go server), worker, codec-server (encrypt profile)
├── docker-compose.dev.yml # make dev: the Vite dev server, the server's rebuild on save, Worker source mounts
├── docker-compose.ide.yml # make ide: publishes the server's Worker callback port on 127.0.0.1:8001
├── deploy/k8s/            # Direct Kubernetes deploy of the server and the Python Worker
├── Makefile               # make help lists the targets
└── scripts/start.sh       # Launcher for running without Docker
```

## Development

```bash
make dev     # The stack plus a Vite dev server on :5173; the server rebuilds when a file under server/ changes
make test    # go vet and go test -race on the server; the tests of all eight Workers, with Ruff on Python and rustfmt (cargo fmt --check) and Clippy on Rust; type-check, ESLint and build the frontend
```

For the Go Worker, `make test` skips the tests that start a Temporal dev server; run those with `go test ./...` in `workflows/go`, with the `temporal` CLI on your `PATH`. `make worker WORKER=<language>` compiles one in its image. The code panel in `frontend/src/data/workflowCode.ts` copies each Workflow file line for line, without the package line, imports and doc comments. It is kept by hand, so update it whenever a Workflow file changes.

In `make dev`, a save under `server/` rebuilds and restarts the server in a few seconds, which forgets every browser's session, and Vite reloads the app. Use the app on :5173: the copy on :8000 is the one built into the server. The Worker doesn't reload. Restart the Python Worker after an edit with `docker compose restart worker-python`, and rebuild the others with `make worker WORKER=<language>`.

### Walk through the code in your IDE

Each language keeps its Workflow and Activity code in these files:

| Language | Transfer Workflow | Bug in Workflow Workflow | Activities |
|---|---|---|---|
| Java | `workflows/java/src/main/java/banking/AccountTransferWorkflowImpl.java` | `AccountTransferWorkflowRecoverableFailureImpl.java` (v1) and `AccountTransferWorkflowRecoverableFailureFixedImpl.java` (v2), same folder | `TransferActivitiesImpl.java`, same folder |
| Go | `workflows/go/transfer/workflow.go` | `workflows/go/transfer/bugworkflow.go` | `workflows/go/transfer/activities.go` |
| Python | `workflows/python/src/banking_workflows/account_transfer_workflow.py` | `workflows/python/src/banking_workflows/bug_workflow.py` | `workflows/python/src/banking_workflows/activities.py` |
| TypeScript | `workflows/typescript/src/workflows.ts` | `workflows/typescript/src/bugWorkflow.ts` | `workflows/typescript/src/activities.ts` |
| .NET | `workflows/dotnet/AccountTransferWorkflow.workflow.cs` | `workflows/dotnet/BugWorkflow.workflow.cs` | `workflows/dotnet/TransferActivities.cs` |
| Ruby | `workflows/ruby/lib/banking/account_transfer_workflow.rb` | `workflows/ruby/lib/banking/bug_workflow.rb` | `workflows/ruby/lib/banking/activities.rb` |
| PHP | `workflows/php/src/AccountTransferWorkflow.php` | `workflows/php/src/BugWorkflow.php` | `workflows/php/src/TransferActivities.php` |
| Rust | `workflows/rust/src/workflow.rs` | `workflows/rust/src/bug_workflow.rs` | `workflows/rust/src/activities.rs` |

To step through this code, or to fix the Bug in Workflow code by hand as the SA demo certification does, run the Worker from your IDE and everything else in Docker:

```bash
make ide WORKER=java     # Temporal, the app and the fake bank; no Worker container
```

`make ide` stops any Worker container, starts the rest, and publishes the server's Worker callback port on `127.0.0.1:8001` only. Then start the Worker from your IDE with one environment variable, `BANKING_BACKEND_URL=http://127.0.0.1:8001`. Every Worker connects to Temporal at `localhost:7233` by default. Add `BANKING_ENCRYPT=1` if you ran `make ide ENCRYPT=1`, and the `TEMPORAL_` settings from your env file if you ran it with `CLOUD_ENV`. For mTLS, set `TEMPORAL_TLS_CLIENT_CERT_PATH` and `TEMPORAL_TLS_CLIENT_KEY_PATH` to your cert and key files; only the Python Worker also reads `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`.

| Worker | Run this in your IDE | Or from a terminal, with `BANKING_BACKEND_URL` set |
|---|---|---|
| Java | main class `banking.BankingWorker` (Gradle project in `workflows/java`) | `cd workflows/java && gradle run` |
| Go | `workflows/go/main.go` | `cd workflows/go && go run .` |
| Python | module `banking_workflows.worker` (uv project at the repository root) | `uv run --package banking-demo-workflows worker` |
| TypeScript | `workflows/typescript/src/worker.ts`, after `npm install` and `npm run build` | `cd workflows/typescript && npm install && npm run build && npm start` |
| .NET | `workflows/dotnet/BankingWorker.csproj` | `cd workflows/dotnet && dotnet run` |
| Ruby | `workflows/ruby/worker.rb`, after `bundle install`. Needs Ruby 4.0 | `cd workflows/ruby && bundle install && bundle exec ruby worker.rb` |
| PHP | RoadRunner runs `worker.php`: run `php serve.php` in `workflows/php`, after `composer install`. It starts `rr serve -c .rr.yaml` with the connection settings for a local server or Temporal Cloud. `rr` must be on your `PATH`, because `serve.php` starts it and Bug in Workflow starts one more `rr` per queue | `cd workflows/php && composer install && php serve.php` |
| Rust | `workflows/rust/src/main.rs` (Cargo project) | `cd workflows/rust && cargo run --release` |

Each needs that language's toolchain; see the versions under [Without Docker](#without-docker). Run one Worker at a time. Stop the stack with `make down`.

### Without Docker

```bash
# Install dependencies
uv sync --all-packages && cd frontend && npm install

# Run individual services
temporal server start-dev --search-attribute Step=Keyword                                # Temporal on :7233
cd server && BANKING_INTERNAL_ADDR=127.0.0.1:8001 go run .                               # The server: API on :8000, Worker callbacks on 127.0.0.1:8001 only
BANKING_BACKEND_URL=http://127.0.0.1:8001 uv run --package banking-demo-workflows worker  # Python worker
cd frontend && npm run dev                                                               # Vite on :5173, proxying /api to :8000

# With encryption
BANKING_ENCRYPT=1 BANKING_BACKEND_URL=http://127.0.0.1:8001 uv run --package banking-demo-workflows worker
uv run --package banking-demo-workflows python -m banking_workflows.codec_server         # Codec server on :8081
```

`go run .` builds the server without the app inside, so it answers the API and Vite serves the app. `./scripts/start.sh --worker <language>` picks the Worker. Without Docker that needs the language's own toolchain: Go 1.27, Python 3.15 (uv installs it), Node 26, JDK 27 with Gradle 9.9 or later, .NET 11, Ruby 4.0 with Bundler, PHP 8.5 with Composer and RoadRunner 3.5 (with the `pcntl` and `sockets` extensions), or Rust 1.101 with `protoc`.

## Settings

Click the **Scenario:** button in the top-right corner to configure:
- **Scenario**: Happy Path, Advanced Visibility, Human-in-the-Loop, API Downtime, Bug in Workflow, Invalid Account
- **Presentation**: Simple shows each step's service and attempt count. Detailed, the default, shows each step's result instead of the service, plus any error message

## How the Workflow code was written

The Workflow and Activity code is written and reviewed with [Claude Code](https://claude.com/claude-code) and Temporal's [temporal-developer skill](https://github.com/temporalio/skill-temporal-developer), which gives Claude Temporal's best practices for each SDK: determinism, error handling and retries, the saga pattern, and replay testing. If you change the Workflows with an AI assistant, load that skill first.
