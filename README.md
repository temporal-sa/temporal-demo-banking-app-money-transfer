# Banking Transfer Demo — Temporal Money Transfer

This demo shows how [Temporal](https://temporal.io) runs a money transfer with durable execution. You send money from a phone-style banking app. Next to it, you watch the Workflow run step by step and see the code for each step light up. Six scenarios show what Temporal does when things go right, when an API is down, when a person must approve, and when the code has a bug.

![App demo gif](./.images/app-demo.gif)

## Three ways to run it

1. **Hosted, on Temporal Cloud.** The tmprl-demo.cloud catalog runs the app and the Go Worker against Temporal Cloud. Sign in with SSO and open the Banking demo. You don't install anything.
2. **Local, in the browser.** Run `make demo` and open http://localhost:8000. Temporal, the app and the Worker all run in Docker. Add `CLOUD_ENV=cloud.env` to use your own Temporal Cloud Namespace in place of the local server.
3. **Local, with the Worker in your IDE.** Run `make ide`, then start the Worker in your IDE's debugger. Use this to step through the code, or to fix the Bug in Workflow code by hand for the SA demo certification. [Run the Worker in your IDE](#run-the-worker-in-your-ide) walks you through it.

To present the demo in any of these, follow [RUNBOOK.md](RUNBOOK.md). It walks through each scenario and links to the code behind each step. To host it for other people, see [DEPLOYING.md](DEPLOYING.md): sessions, limits for public traffic, and a Worker on AWS Lambda.

## Quick Start

You need Docker with Compose, and `make`. Everything else runs in containers, including the Temporal dev server.

Clone the repository and go into its folder. Run every command below from this folder.

```bash
git clone https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer.git
cd temporal-demo-banking-app-money-transfer
```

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

## Run the Worker in your IDE

Run the Worker from your IDE to step through the Workflow and Activity code with a debugger, or to fix the Bug in Workflow code by hand for the SA demo certification. Docker runs Temporal, the app and the fake bank. Your IDE runs the Worker.

### 1. Get the code and install your toolchain

Clone the repository and go into its folder:

```bash
git clone https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer.git
cd temporal-demo-banking-app-money-transfer
```

Every path in these steps starts from this `temporal-demo-banking-app-money-transfer` folder.

Then install the toolchain for your language, and open the folder the table names in your IDE:

| Language | Install | Open this folder in your IDE |
|---|---|---|
| Java | JDK 27 and Gradle 9.9 or later. If your JDK is older, Gradle downloads JDK 27 for the build | `workflows/java`, as a Gradle project |
| Go | Go 1.27 | `workflows/go` |
| Python | [uv](https://docs.astral.sh/uv/). Then run `uv sync --all-packages` in the `temporal-demo-banking-app-money-transfer` folder. uv installs Python 3.15 | The `temporal-demo-banking-app-money-transfer` folder, with the interpreter in `.venv` |
| TypeScript | Node 26. Then run `npm install` in `workflows/typescript` | `workflows/typescript` |
| .NET | .NET 11 | `workflows/dotnet` |
| Ruby | Ruby 4.0 with Bundler. Then run `bundle install` in `workflows/ruby` | `workflows/ruby` |
| PHP | PHP 8.5 with Composer, the `pcntl` and `sockets` extensions, and RoadRunner 3.5 (`rr` on your `PATH`). Then run `composer install` in `workflows/php`. For breakpoints, also install Xdebug | `workflows/php` |
| Rust | Rust 1.101 and `protoc` | `workflows/rust` |

### 2. Start everything except the Worker

In a terminal, in the `temporal-demo-banking-app-money-transfer` folder from step 1, run this with your language in place of `java`:

```bash
make ide WORKER=java
```

This starts Temporal on `localhost:7233`, the Temporal UI on http://localhost:8233, the app on http://localhost:8000, and the fake bank on `127.0.0.1:8001`. It stops any Worker container, so only your IDE's Worker picks up transfers.

### 3. Start the Worker in your IDE's debugger

Your IDE must start the Worker with **Debug**. That's what makes breakpoints work. A Worker started any other way, such as `gradle run` in a terminal, runs every transfer but never stops at a breakpoint. Only one Worker should run: if one is already running in a terminal, stop it with Ctrl+C first, or it takes the transfers.

The Worker needs two environment variables:

| Variable | Value | Why |
|---|---|---|
| `BANKING_BACKEND_URL` | `http://127.0.0.1:8001` | The Activities call the fake bank at this address |
| `TEMPORAL_DEBUG` | `true` | Lets you pause in Workflow code. Without it, the SDK fails any Workflow Task that pauses for more than a second or two |

If you ran `make ide ENCRYPT=1`, also set `BANKING_ENCRYPT=1`. If you ran it with `CLOUD_ENV`, also set the `TEMPORAL_` settings from your env file. For mTLS, set `TEMPORAL_TLS_CLIENT_CERT_PATH` and `TEMPORAL_TLS_CLIENT_KEY_PATH`. The Python Worker also reads `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`.

**In IntelliJ IDEA, GoLand, PyCharm, Rider, RubyMine or RustRover:**

1. Open the file in the table below and click the green arrow next to the line it names.
2. Choose **Modify Run Configuration**. In **Environment variables**, enter `BANKING_BACKEND_URL=http://127.0.0.1:8001;TEMPORAL_DEBUG=true` and press **OK**.
3. Click the green arrow again and choose **Debug**. The Debug window opens and shows the Worker's log.

| Language | File | Line |
|---|---|---|
| Java | `workflows/java/src/main/java/banking/BankingWorker.java` | `public static void main` |
| Go | `workflows/go/main.go` | `func main()` |
| Python | `workflows/python/src/banking_workflows/worker.py` | `if __name__ == "__main__":` |
| TypeScript | `workflows/typescript/package.json`, after `npm run build` | the `start` script |
| .NET | `workflows/dotnet/Program.cs` | the first line. Rider also lists `BankingWorker` in its run menu |
| Ruby | `workflows/ruby/worker.rb` | right-click the file and choose **Debug 'worker'** |
| Rust | `workflows/rust/src/main.rs` | `async fn main()` |

**In VS Code**, open the `temporal-demo-banking-app-money-transfer` folder, and put this in `.vscode/launch.json`. Install your language's debugger extension, choose your Worker in **Run and Debug**, and press F5:

```json
{
  "version": "0.2.0",
  "configurations": [
    { "name": "Java Worker", "type": "java", "request": "launch", "mainClass": "banking.BankingWorker",
      "cwd": "${workspaceFolder}/workflows/java",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "Go Worker", "type": "go", "request": "launch", "mode": "auto",
      "program": "${workspaceFolder}/workflows/go",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "Python Worker", "type": "debugpy", "request": "launch", "module": "banking_workflows.worker",
      "cwd": "${workspaceFolder}",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "TypeScript Worker", "type": "node", "request": "launch",
      "program": "${workspaceFolder}/workflows/typescript/lib/worker.js", "cwd": "${workspaceFolder}/workflows/typescript",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": ".NET Worker", "type": "coreclr", "request": "launch",
      "program": "${workspaceFolder}/workflows/dotnet/bin/Debug/net11.0/BankingWorker.dll", "cwd": "${workspaceFolder}/workflows/dotnet",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "Ruby Worker", "type": "rdbg", "request": "launch", "script": "worker.rb",
      "cwd": "${workspaceFolder}/workflows/ruby",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "Rust Worker", "type": "lldb", "request": "launch",
      "cargo": { "args": ["build", "--manifest-path", "workflows/rust/Cargo.toml", "--bin", "banking-worker"] },
      "cwd": "${workspaceFolder}/workflows/rust",
      "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
    { "name": "PHP: listen for Xdebug", "type": "php", "request": "launch", "port": 9003 }
  ]
}
```

Before you press F5: for TypeScript, run `npm run build` in `workflows/typescript`. For .NET, run `dotnet build` in `workflows/dotnet`. Python uses the interpreter in `.venv`, so choose it with **Python: Select Interpreter**.

**PHP** runs its Workflow and Activity code in PHP processes that RoadRunner starts, so your IDE can't start them. Instead, have your IDE listen for Xdebug: in PhpStorm, choose **Run > Start Listening for PHP Debug Connections**; in VS Code, start **PHP: listen for Xdebug**. Then start the Worker from a terminal:

```bash
cd workflows/php
BANKING_BACKEND_URL=http://127.0.0.1:8001 XDEBUG_MODE=debug XDEBUG_SESSION=1 php serve.php
```

### 4. Check that the Worker is connected

Open the app at http://localhost:8000 and send a transfer: press **Send money**, then **Review transfer**, then **Confirm transfer**. The form already has $100 filled in. In **Behind the scenes**, each step turns green, and the phone ends on **Transfer complete**.

If the first step never starts, the Worker isn't running, or it isn't connected to Temporal. If a step keeps retrying, the Worker can't reach the fake bank: check `BANKING_BACKEND_URL`.

### 5. Set breakpoints and step through a transfer

You start the transfer from the app, as in step 4. The app asks Temporal to start the Workflow, and Temporal gives the work to the Worker running in your IDE. That's when your breakpoints fire.

Set two breakpoints: one where the Workflow asks for the withdrawal, and one inside the Activity that makes it.

| Language | Workflow breakpoint | Activity breakpoint |
|---|---|---|
| Java | `workflows/java/src/main/java/banking/AccountTransferWorkflowImpl.java`: `BankConfirmation withdrawal = activities.withdraw(...)` | `TransferActivitiesImpl.java`, same folder: the first line inside `public BankConfirmation withdraw(BankRequest request)` |
| Go | `workflows/go/transfer/workflow.go`: `workflow.ExecuteActivity(ctx, a.Withdraw, request)` | `workflows/go/transfer/activities.go`: the first line inside `func (a *Activities) Withdraw(...)` |
| Python | `workflows/python/src/banking_workflows/account_transfer_workflow.py`: `withdrawal = await execute_activity(TransferActivities.withdraw, ...)` | `workflows/python/src/banking_workflows/activities.py`: the first line inside `async def withdraw(self, request: BankRequest)` |
| TypeScript | `workflows/typescript/src/workflows.ts`: `const withdrawal = await activities.withdraw(...)` | `workflows/typescript/src/activities.ts`: the first line inside `async withdraw(request: BankRequest)` |
| .NET | `workflows/dotnet/AccountTransferWorkflow.workflow.cs`: `var withdrawal = await ExecuteActivity(a => a.WithdrawAsync(...))` | `workflows/dotnet/TransferActivities.cs`: the first line inside `public async Task<BankConfirmation> WithdrawAsync(BankRequest request)` |
| Ruby | `workflows/ruby/lib/banking/account_transfer_workflow.rb`: `withdrawal = execute_activity(Activities::Withdraw, ...)` | `workflows/ruby/lib/banking/activities.rb`: the first line inside `def execute(request)` in `class Withdraw < Base` |
| PHP | `workflows/php/src/AccountTransferWorkflow.php`: `$withdrawal = yield $this->activities->withdraw(...)` | `workflows/php/src/TransferActivities.php`: the first line inside `public function withdraw(array $request)` |
| Rust | `workflows/rust/src/workflow.rs`: `let withdrawal = execute_activity(ctx, Activities::withdraw, request).await?` | `workflows/rust/src/activities.rs`: the first line inside `pub async fn withdraw(...)` |

Then send another transfer from the app, as in step 4:

1. Your IDE stops at the Workflow breakpoint. **Validate transfer** is green, and the Workflow is about to ask Temporal to run the withdrawal. Look at `input` to see the transfer.
2. Continue. Temporal schedules the withdrawal, and your Worker picks it up.
3. Your IDE stops at the Activity breakpoint. This is ordinary code that calls the bank. Step through it to watch the call to the fake bank.
4. Continue. The Activity returns its confirmation to Temporal, and the Workflow goes on to the deposit and the notification.

Temporal keeps its timeouts running while you're paused:

- **In Workflow code**, Temporal gives each Workflow Task 10 seconds. If you stay paused longer, Temporal hands the task out again. When you continue, the Worker replays the Workflow from its history and stops at your breakpoint again. The transfer still finishes.
- **In an Activity**, each attempt has 5 seconds, its Start-to-Close timeout. If you stay paused longer, Temporal starts another attempt, and **Behind the scenes** shows it. Continue, and the transfer finishes.
- **Human-in-the-Loop** waits 30 seconds for an approval, and that wait keeps counting while you're paused.

The other files are in the same folders. The Bug in Workflow code is in the files that RUNBOOK section 5 lists.

### 6. Present the demo from your IDE

Clear your breakpoints, or every transfer stops at them. Then follow [RUNBOOK.md](RUNBOOK.md#the-walkthrough) from section 1. Every section works with the Worker in your IDE. In section 8, stop the Worker in your IDE and start it again, in place of the Docker commands. Section 5 shows how to fix the Bug in Workflow code by hand, which is what the SA demo certification asks for.

### 7. Stop

Stop the Worker in your IDE, then run `make down` in the `temporal-demo-banking-app-money-transfer` folder.

## The six scenarios

Click the **Scenario:** button in the top-right corner to pick one. The [RUNBOOK](RUNBOOK.md) walks through each.

| Scenario | What happens | Temporal feature |
|---|---|---|
| **Happy Path** | Validate, Withdraw, Deposit and Notify all succeed | Workflow orchestration |
| **Advanced Visibility** | The same transfer as Happy Path. In the Temporal UI, you find transfers by their current step with the `Step` Search Attribute | Search Attributes |
| **Human-in-the-Loop** | A transfer over $1,000 waits up to 30 seconds for a bank employee to approve or deny it | Signals, waiting with a timeout |
| **API Downtime** | The withdrawal fails 4 times, then succeeds on a retry | Retry policies with backoff |
| **Bug in Workflow** | A bug after the withdrawal stops the transfer until you deploy a fix. Then it finishes | Workflow Task retries, fixing a running Workflow |
| **Invalid Account** | The bank rejects the deposit, so the Workflow gives the money back | Non-retryable errors, compensation (saga) |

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

If you use mTLS and the Worker stops with "Permission denied" on `/certs/client.key`, see [mTLS key permissions on Linux](DEPLOYING.md#mtls-key-permissions-on-linux).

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

Each Worker keeps its code in three files: the transfer Workflow, the Bug in Workflow Workflow (v1 and v2), and the Activities. Step 5 of [Run the Worker in your IDE](#run-the-worker-in-your-ide) lists the transfer Workflow and Activities files for every language. RUNBOOK section 5 lists the Bug in Workflow files.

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
├── RUNBOOK.md             # How to present the demo
├── DEPLOYING.md           # How to host it for other people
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

The code panel's code lives in `frontend/src/data/workflowCode.ts`. It copies each Workflow file line for line, without the package line, imports and doc comments. Nothing generates it, so update it by hand whenever a Workflow file changes. The RUNBOOK's "Show the code" notes link to line numbers and quote code, and step 5 of [Run the Worker in your IDE](#run-the-worker-in-your-ide) quotes the withdrawal lines, so update those too.

In `make dev`, saving a file under `server/` rebuilds and restarts the server in a few seconds. That forgets every browser's session, and Vite reloads the app. Use the app on :5173. The copy on :8000 is the one built into the server. The Worker doesn't reload: restart the Python Worker with `docker compose restart worker-python`, and rebuild the others with `make worker WORKER=<language>`.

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

`./scripts/start.sh --worker <language>` picks the Worker. Without Docker, it needs that language's toolchain, which step 1 of [Run the Worker in your IDE](#1-get-the-code-and-install-your-toolchain) lists.

## How the Workflow code was written

The Workflow and Activity code is written and reviewed with [Claude Code](https://claude.com/claude-code) and Temporal's [temporal-developer skill](https://github.com/temporalio/skill-temporal-developer). The skill gives Claude Temporal's best practices for each SDK: determinism, error handling and retries, the saga pattern, and replay testing. If you change the Workflows with an AI assistant, load that skill first.
