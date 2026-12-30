# Banking Transfer Demo — Temporal Money Transfer

This demo shows how [Temporal](https://temporal.io) runs a money transfer with durable execution. You send money from a phone-style banking app. Next to it, you watch the Workflow run step by step and see the code for each step light up. Six scenarios show what Temporal does when things go right, when an API is down, when a person must approve, and when the code has a bug.

![App demo gif](./.images/app-demo.gif)

## Three ways to run it

1. **Hosted, on Temporal Cloud.** The tmprl-demo.cloud catalog runs the app and the Go Worker against Temporal Cloud. Sign in with SSO and open the Banking demo. You don't install anything.
2. **Local, in the browser.** Run `make demo` and open http://localhost:8000. Temporal, the app and the Worker all run in Docker. Add `CLOUD_ENV=cloud.env` to use your own Temporal Cloud Namespace in place of the local server.
3. **Local, with the Worker in your IDE.** Run `make ide`, then start the Worker from your IDE. Use this to step through the code, or to fix the Bug in Workflow code by hand for the SA demo certification.

To present the demo in any of these, follow [RUNBOOK.md](RUNBOOK.md). It walks through each scenario and links to the code behind each step.

## Quick Start

You need Docker with Compose, and `make`. Everything else runs in containers, including the Temporal dev server.

```bash
make demo                                  # Local Temporal dev server
make demo ENCRYPT=1                        # Local, with payload encryption
make demo CLOUD_ENV=cloud.env              # Your Temporal Cloud Namespace
make demo CLOUD_ENV=cloud.env ENCRYPT=1    # Temporal Cloud, with encryption
make demo WORKER=go                        # A Worker in another language
make ide WORKER=java                       # Everything except the Worker, which you run from your IDE
make down                                  # Stop it all
```

Once it's up, open the app at http://localhost:8000 and the Temporal UI at http://localhost:8233.

Only one Worker runs at a time. `make demo` stops any Worker container from an earlier run before it starts the new one.

`make help` lists every target. The ones you'll use most:

- `make dev` runs a Vite dev server on :5173 and rebuilds the server when you save a file.
- `make worker` rebuilds and restarts only the Worker.
- `make reset` ends every running transfer and clears the server's state.
- `make logs` follows the logs.
- `make test` runs every test suite.

`./scripts/start.sh` also starts the demo. It takes `--encrypt`, `--cloud-env <path>` and `--worker <language>`. It uses Docker if you have it. Without Docker, it runs everything on your machine and needs [Go](https://go.dev/dl/), [uv](https://docs.astral.sh/uv/) and [Node.js](https://nodejs.org/). For a local Temporal server it always needs the [Temporal CLI](https://docs.temporal.io/cli).

## The Demo

### 1. Send a transfer

Pick a sender and a recipient, enter an amount, and confirm. The middle panel shows each step of the transfer as it runs. The right panel shows the Workflow code, and the line that is running lights up. The tabs under the code switch languages.

You can drag the dividers between the panels to resize them. Double-click a divider to reset it. The button in a panel's corner folds it away.

### 2. Try the six scenarios

Click the **Scenario:** button in the top-right corner to pick a scenario.

| Scenario | What happens | Temporal feature |
|---|---|---|
| **Happy Path** | Validate, Withdraw, Deposit and Notify all succeed | Workflow orchestration |
| **Advanced Visibility** | The same transfer as Happy Path. In the Temporal UI, you find transfers by their current step with the `Step` Search Attribute | Search Attributes |
| **Human-in-the-Loop** | A transfer over $1,000 waits up to 30 seconds for a bank employee to approve or deny it | Signals, waiting with a timeout |
| **API Downtime** | The withdrawal fails 4 times, then succeeds on a retry | Retry policies with backoff |
| **Bug in Workflow** | A bug after the withdrawal stops the transfer until you deploy a fix. Then it finishes | Workflow Task retries, fixing a running Workflow |
| **Invalid Account** | The bank rejects the deposit, so the Workflow gives the money back | Non-retryable errors, compensation (saga) |

### 3. Approve as the bank

The **Bank operations** tab is the bank employee's view. In Human-in-the-Loop, transfers waiting for approval show up there. You can also press **Approve** or **Deny** in the **Waiting for approval** banner in the middle panel. If nobody answers within 30 seconds, the transfer fails with `ApprovalTimeout` before any money moves.

### 4. Look at the real Workflows

The Temporal UI at http://localhost:8233 shows every transfer and its full Event History.

### Settings

The **Scenario:** button also sets the presentation mode. **Detailed**, the default, shows each step's result and any error message. **Simple** shows each step's service and attempt count.

## Every SDK

The same Workflow is written in all eight languages that have a Temporal SDK. The code panel has a tab for each. Choose the Worker with `WORKER`. The default is `python`.

```bash
make demo WORKER=typescript
make worker WORKER=typescript    # Rebuild and restart only this Worker
```

| Language | `WORKER=` | Package (registry) |
|---|---|---|
| Python | `python` | `temporalio` (PyPI) |
| Go | `go` | `go.temporal.io/sdk` (Go module) |
| TypeScript | `typescript` | `@temporalio/*` (npm) |
| Java | `java` | `io.temporal:temporal-sdk` (Maven Central) |
| .NET | `dotnet` | `Temporalio` (NuGet) |
| Ruby | `ruby` | `temporalio` (RubyGems) |
| PHP | `php` | `temporal/sdk` (Packagist), run by RoadRunner |
| Rust | `rust` | `temporalio-sdk` (crates.io) |

Each registry has its own naming style, which is why the capitals differ.

Every Worker has the same two Workflow Types:

- `AccountTransferWorkflow` runs five of the scenarios. Its code is the same for all five. The fake bank decides whether a step fails.
- `AccountTransferWorkflowRecoverableFailure` runs Bug in Workflow. It has a v1 with the bug and a v2 with the fix. Each browser gets its own Task Queue for it.

The server starts Workflows and sends Signals by name, so it works with any Worker. All Workers use the same `MoneyTransfer` Task Queue, the same `approveTransfer` and `denyTransfer` Signals, the same `Step` Search Attribute, and the same encryption format. So `ENCRYPT=1` works in every language, and one codec server decrypts them all.

Run one Worker at a time. They poll the same Task Queue, but their Activity names differ, so a second language would pick up tasks it can't run.

With `CLOUD_ENV`, every Worker reads the same address, Namespace, API key and certificate settings. The hosted demo runs the Go Worker on Temporal Cloud, and the Python Worker has also been run against Temporal Cloud. The other Workers haven't been run against Temporal Cloud yet.

To connect the PHP Worker to Temporal Cloud, start it with `php serve.php`, not `rr serve -c .rr.yaml`. `serve.php` adds RoadRunner's TLS settings when an API key or client certificate is set.

## Payload Encryption

Add `ENCRYPT=1` to encrypt Workflow and Activity data with AES-GCM:

```bash
make demo ENCRYPT=1
```

The Worker encrypts each payload before it goes to Temporal and decrypts it when it comes back. Temporal stores only the encrypted bytes. A codec server also starts on http://localhost:8081, so the Temporal UI can show the data.

In the Temporal UI:

- Activity inputs and results show as `binary/encrypted`.
- To read them, click the 3D glasses icon and set the codec endpoint to `http://localhost:8081`.
- Your browser sends the payloads to the codec server and shows the result. The decrypted data never goes through Temporal.

A few things stay readable:

- The server doesn't encrypt, so the input it starts a Workflow with is plain JSON.
- Search Attribute values, such as `Step`, are never encrypted.
- The Worker reports progress to the server over plain HTTP on the internal port, 8001. That traffic doesn't go through Temporal.

## Temporal Cloud

To use your own Temporal Cloud Namespace in place of the local server:

```bash
cp cloud.env.example cloud.env
# Fill in your Namespace, address and credentials
make demo CLOUD_ENV=cloud.env
```

`cloud.env` supports two ways to sign in:

| Method | Settings |
|---|---|
| **API key** (preferred) | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` |
| **mTLS certificate** | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_CERT_PATH`, `TEMPORAL_KEY_PATH` |

With `CLOUD_ENV`, no local Temporal server starts. The Worker and the server connect to your Namespace. Add `ENCRYPT=1` to encrypt the data there too.

First add a `Step` Search Attribute, of type Keyword, to the Namespace. Without it, every transfer except Bug in Workflow stalls. The local dev server adds it for you.

**mTLS key permissions on Linux.** The containers don't run as root. The server and the Python, Go, Java, Ruby, PHP and Rust Workers run as UID 10001. The TypeScript Worker runs as UID 1000, and the .NET Worker as UID 1654. Docker mounts your cert and key files with their owner and mode from your machine. If your key has mode `600` and belongs to you, the containers can't read it. The Worker and the server then stop at startup with a "Permission denied" error on `/certs/client.key`.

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

## Architecture

```
Browser (React + Vite + Tailwind)
    | REST + SSE, port 8000
Go server (server/)
    |-- The built app, inside the binary
    |-- Browser sessions (scenario, transfers and events per browser)
    |-- Internal API on port 8001 (Worker progress and approvals, by Workflow ID)
    +-- Temporal client (starts Workflows, sends Signals)
           |
Temporal (local dev server container, or Temporal Cloud)
           |
Worker in any of the eight languages [encrypts and decrypts payloads with ENCRYPT=1]
    |-- The transfer Workflow and the Bug in Workflow Workflow
    +-- Activities -> the fake bank on the server's internal API, port 8001

Codec server (ENCRYPT=1 only)
    |-- POST /encode
    +-- POST /decode, for the Temporal UI
```

Each Worker keeps its code in three files: the transfer Workflow, the Bug in Workflow Workflow (v1 and v2), and the Activities. [Walk through the code in your IDE](#walk-through-the-code-in-your-ide) lists them for every language.

## Transfer Flow

1. **Validate**: check that both accounts exist and the amount is valid.
2. **Approval**: transfers over $1,000 only. Wait up to 30 seconds for a bank employee's Signal, before any money moves.
3. **Withdraw**: take the money from the sender. In API Downtime, this retries until it works.
4. **Deposit**: add the money to the recipient.
5. **Notify**: send a success notice.

**Compensation (saga).** If the bank rejects the deposit, the Workflow puts the money back in the sender's account. Nobody has to step in.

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

## Project Structure

```
├── frontend/              # React 19 + Vite + TypeScript + Tailwind 4
│   └── src/components/    # AccountsList, TransferTracker, BankOperations, and more
├── server/                # Go server: the app, the browser API, the fake bank and the Workers' callbacks
├── workflows/
│   ├── python/            # Python Worker, plus the codec and the codec server
│   │   └── src/banking_workflows/
│   │       ├── codec.py           # AES-GCM payload codec (ENCRYPT=1)
│   │       └── codec_server.py    # Codec server for the Temporal UI
│   ├── go/                # Go Worker
│   ├── typescript/        # TypeScript Worker
│   ├── java/              # Java Worker
│   ├── dotnet/            # .NET Worker
│   ├── ruby/              # Ruby Worker
│   ├── php/               # PHP Worker, run by RoadRunner
│   └── rust/              # Rust Worker
├── docker/                # Dockerfiles, with test stages
├── docker-compose.yml     # Temporal dev server (local profile), the server, the Workers, the codec server (encrypt profile)
├── docker-compose.dev.yml # make dev: Vite dev server, server rebuild on save, Worker source mounts
├── docker-compose.ide.yml # make ide: publishes the server's port 8001 on 127.0.0.1
├── deploy/k8s/            # Kubernetes deploy of the server and the Python Worker
├── Makefile               # make help lists the targets
└── scripts/start.sh       # Launcher that also runs without Docker
```

## Development

```bash
make dev     # The stack plus a Vite dev server on :5173. The server rebuilds when a file under server/ changes
make test    # Every test suite, in Docker
```

`make test` runs:

- `go vet` and `go test -race` on the server
- the tests of all eight Workers, with Ruff on Python, and `cargo fmt --check` and Clippy on Rust
- type-check, ESLint and build on the frontend

For the Go Worker, `make test` skips the tests that start a Temporal dev server. Run those with `go test ./...` in `workflows/go`, with the `temporal` CLI on your `PATH`.

The code panel's code lives in `frontend/src/data/workflowCode.ts`. It copies each Workflow file line for line, without the package line, imports and doc comments. Nothing generates it, so update it by hand whenever a Workflow file changes.

In `make dev`, saving a file under `server/` rebuilds and restarts the server in a few seconds. That forgets every browser's session, and Vite reloads the app. Use the app on :5173. The copy on :8000 is the one built into the server. The Worker doesn't reload: restart the Python Worker with `docker compose restart worker-python`, and rebuild the others with `make worker WORKER=<language>`.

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

To step through this code, or to fix the Bug in Workflow code by hand for the SA demo certification, run the Worker from your IDE and everything else in Docker:

```bash
make ide WORKER=java     # Temporal, the app and the fake bank, with no Worker container
```

`make ide` stops any Worker container and starts the rest. It publishes the server's port 8001 on `127.0.0.1` only, so your Worker can reach it.

Then start the Worker from your IDE with one environment variable: `BANKING_BACKEND_URL=http://127.0.0.1:8001`. Every Worker connects to Temporal at `localhost:7233` by default.

- If you ran `make ide ENCRYPT=1`, also set `BANKING_ENCRYPT=1`.
- If you ran it with `CLOUD_ENV`, also set the `TEMPORAL_` settings from your env file.
- For mTLS, set `TEMPORAL_TLS_CLIENT_CERT_PATH` and `TEMPORAL_TLS_CLIENT_KEY_PATH`. Only the Python Worker also reads `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`.

| Worker | Run this in your IDE | Or from a terminal, with `BANKING_BACKEND_URL` set |
|---|---|---|
| Java | Main class `banking.BankingWorker`, in the Gradle project in `workflows/java`. If your JDK is older than 27, Gradle downloads JDK 27 for the build | `cd workflows/java && gradle run` |
| Go | `workflows/go/main.go` | `cd workflows/go && go run .` |
| Python | Module `banking_workflows.worker`, in the uv project at the repository root | `uv run --package banking-demo-workflows worker` |
| TypeScript | `workflows/typescript/src/worker.ts`, after `npm install` and `npm run build` | `cd workflows/typescript && npm install && npm run build && npm start` |
| .NET | `workflows/dotnet/BankingWorker.csproj` | `cd workflows/dotnet && dotnet run` |
| Ruby | `workflows/ruby/worker.rb`, after `bundle install`. Needs Ruby 4.0 | `cd workflows/ruby && bundle install && bundle exec ruby worker.rb` |
| PHP | Run `php serve.php` in `workflows/php`, after `composer install`. It starts RoadRunner (`rr serve -c .rr.yaml`), which runs `worker.php`, with the settings for a local server or Temporal Cloud. `rr` must be on your `PATH`, because Bug in Workflow starts one more `rr` per queue | `cd workflows/php && composer install && php serve.php` |
| Rust | `workflows/rust/src/main.rs`, in the Cargo project | `cd workflows/rust && cargo run --release` |

Each needs that language's toolchain. The versions are under [Without Docker](#without-docker). Run one Worker at a time, and stop the stack with `make down`.

### Without Docker

```bash
# Install dependencies
uv sync --all-packages && cd frontend && npm install

# Run each service
temporal server start-dev --search-attribute Step=Keyword                                # Temporal on :7233
cd server && BANKING_INTERNAL_ADDR=127.0.0.1:8001 go run .                               # The server: API on :8000, Worker callbacks on 127.0.0.1:8001 only
BANKING_BACKEND_URL=http://127.0.0.1:8001 uv run --package banking-demo-workflows worker  # Python Worker
cd frontend && npm run dev                                                               # Vite on :5173, sending /api to :8000

# With encryption
BANKING_ENCRYPT=1 BANKING_BACKEND_URL=http://127.0.0.1:8001 uv run --package banking-demo-workflows worker
uv run --package banking-demo-workflows python -m banking_workflows.codec_server         # Codec server on :8081
```

`go run .` builds the server without the app inside. It answers the API, and Vite serves the app.

`./scripts/start.sh --worker <language>` picks the Worker. Without Docker, it needs that language's toolchain:

- Go 1.27
- Python 3.15 (uv installs it)
- Node 26
- JDK 27 with Gradle 9.9 or later
- .NET 11
- Ruby 4.0 with Bundler
- PHP 8.5 with Composer, RoadRunner 3.5, and the `pcntl` and `sockets` extensions
- Rust 1.101 with `protoc`

## How the Workflow code was written

The Workflow and Activity code is written and reviewed with [Claude Code](https://claude.com/claude-code) and Temporal's [temporal-developer skill](https://github.com/temporalio/skill-temporal-developer). The skill gives Claude Temporal's best practices for each SDK: determinism, error handling and retries, the saga pattern, and replay testing. If you change the Workflows with an AI assistant, load that skill first.
