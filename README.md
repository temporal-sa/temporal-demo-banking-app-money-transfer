# Banking Transfer Demo — Temporal Money Transfer

This demo shows how [Temporal](https://temporal.io) runs a money transfer with durable execution. You send money from a phone-style banking app. Next to it, you watch the Workflow run step by step and see the code for each step light up. Six scenarios show what Temporal does when things go right, when an API is down, when a person must approve, and when the code has a bug.

![App demo gif](./.images/app-demo.gif)

## Three ways to run it

1. **Hosted, on Temporal Cloud.** Open https://banking-app.tmprl-demo.cloud and sign in with Temporal SSO. You don't install anything.
2. **Local, in the browser.** Docker runs Temporal, the app and the Worker on your machine. Follow [Quick Start](#quick-start).
3. **Local, with the Worker in your IDE.** Docker runs Temporal and the app, and your IDE runs the Worker, so you can stop it at breakpoints. Use this to step through the code, or to fix the Bug in Workflow code by hand for the SA demo certification. Follow [Run the Worker in your IDE](#run-the-worker-in-your-ide).

To present the demo, once it's running, follow [RUNBOOK.md](RUNBOOK.md). To host it for other people, see [DEPLOYING.md](DEPLOYING.md).

## Quick Start

You need git, Docker with Compose, and `make`. Everything else runs in containers, including the Temporal server.

1. Clone the repository and go into its folder. Run every command in this README from this `temporal-demo-banking-app-money-transfer` folder.

   ```bash
   git clone https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer.git
   cd temporal-demo-banking-app-money-transfer
   ```

2. Start the demo. It runs the Python Worker. The first run builds the images, which takes a few minutes.

   ```bash
   make demo
   ```

3. Open the app at http://localhost:8000. The Temporal UI is at http://localhost:8233.
4. Check that it works: on the phone, press **Send money**, then **Review transfer**, then **Confirm transfer**. The form already has $100 filled in. In **Behind the scenes**, each step turns green, and the phone ends on **Transfer complete**.
5. To present it, follow [RUNBOOK.md](RUNBOOK.md).
6. To stop it, run `make down`.

### Options

Add these to `make demo`. You can combine them, for example `make demo WORKER=go ENCRYPT=1`.

| Option | What it does |
|---|---|
| `WORKER=go` | Runs the Worker in another language: `python` (the default), `go`, `typescript`, `java`, `dotnet`, `ruby`, `php` or `rust`. See [Every SDK](#every-sdk) |
| `ENCRYPT=1` | Encrypts the data the Worker sends to Temporal, and starts a codec server so the Temporal UI can show it. See [Payload Encryption](#payload-encryption) |
| `CLOUD_ENV=cloud.env` | Uses your Temporal Cloud Namespace in place of the local Temporal server. You need to create `cloud.env` first. See [Temporal Cloud](#temporal-cloud) |

Only one Worker should run at a time. `make demo` stops any Worker container from an earlier run. It doesn't stop a Worker you started in your IDE or a terminal, so stop that one yourself.

### Other commands

`make help` lists every command. Besides `make demo` and `make down`, you'll use these:

- `make worker` rebuilds and restarts only the Worker, for example after you change its code.
- `make logs` shows the logs and keeps following them.
- `make reset` ends every running transfer and clears the server's memory. It works only with the local Temporal server.

Give `make worker` and `make logs` the same `WORKER`, `ENCRYPT` and `CLOUD_ENV` you gave `make demo`, for example `make worker WORKER=go`. Without them, `make worker` starts a second Worker, in Python, against the local Temporal server.

## Run the Worker in your IDE

Docker runs Temporal, the app and the fake bank. Your IDE runs the Worker, so you can stop it at breakpoints and step through the Workflow and Activity code.

### 1. Get the code and install your language's tools

1. Open a terminal and clone the repository, if you haven't yet:

   ```bash
   git clone https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer.git
   ```

2. Go into the folder. Run every command in this section from here unless a step says otherwise:

   ```bash
   cd temporal-demo-banking-app-money-transfer
   ```

3. Install the tools for your language, then run its setup command from the `temporal-demo-banking-app-money-transfer` folder:

   | Language | Install | Then run |
   |---|---|---|
   | Java | JDK 25 and Gradle 9.9 or later | Nothing |
   | Go | Go 1.27 | Nothing |
   | Python | [uv](https://docs.astral.sh/uv/) | `uv sync --all-packages` |
   | TypeScript | Node 26 | `cd workflows/typescript && npm install && npm run build` |
   | .NET | .NET 11 | `cd workflows/dotnet && dotnet build` |
   | Ruby | Ruby 4.0 with Bundler | `cd workflows/ruby && bundle install && gem install debug` |
   | PHP | PHP 8.5 with Composer, the `pcntl` and `sockets` extensions, Xdebug, and RoadRunner 3.5 with `rr` on your `PATH` | `cd workflows/php && composer install --no-dev` |
   | Rust | Rust 1.101 and `protoc` | Nothing |

4. Open the code in your IDE:

   - **VS Code or Zed:** open the `temporal-demo-banking-app-money-transfer` folder.
   - **A JetBrains IDE:** open the folder for your language: `workflows/java` (as a Gradle project), `workflows/go`, `workflows/typescript`, `workflows/dotnet`, `workflows/ruby`, `workflows/php` or `workflows/rust`. For Python, open the `temporal-demo-banking-app-money-transfer` folder and choose the interpreter in `.venv`.
   - **Java in IntelliJ IDEA only:** go to **Settings > Build, Execution, Deployment > Build Tools > Gradle** and set **Distribution** to your Gradle install. The repository has no Gradle wrapper.

### 2. Start everything except the Worker

1. In the terminal, in the `temporal-demo-banking-app-money-transfer` folder, run this with your language in place of `java`:

   ```bash
   make ide WORKER=java
   ```

   To use encryption or Temporal Cloud, add `ENCRYPT=1` or `CLOUD_ENV=cloud.env`, as in [Options](#options).

2. Wait until it prints the lines below. Keep this terminal open: you need the last line in step 3.

   ```text
     Now start the java Worker with Debug in your IDE, from:
       workflows/java/src/main/java/banking/BankingWorker.java
     The Worker's environment variables are in ide.env.
     In a JetBrains IDE, paste this line into Environment variables:
       BANKING_BACKEND_URL=http://127.0.0.1:8001;TEMPORAL_DEBUG=true
   ```

   `make ide` also wrote those variables to `ide.env` in the `temporal-demo-banking-app-money-transfer` folder, for VS Code and PHP. If you run `make ide` again with other options, redo step 3.

### 3. Start the Worker with Debug

Your IDE must start the Worker with **Debug**. That's what makes breakpoints work. A Worker started any other way, such as `gradle run` in a terminal, runs every transfer but never stops at a breakpoint. If a Worker is already running in a terminal, stop it with Ctrl+C first, or it takes the transfers.

Here are the steps to start the Worker from your IDE.

**IntelliJ IDEA, GoLand, PyCharm, WebStorm, Rider, RubyMine or RustRover**

1. Open your language's file and click where the table says:

   | Language | File | Click |
   |---|---|---|
   | Java | `workflows/java/src/main/java/banking/BankingWorker.java` | The green arrow next to `public static void main` |
   | Go | `workflows/go/main.go` | The green arrow next to `func main()` |
   | Python | `workflows/python/src/banking_workflows/worker.py` | The green arrow next to `if __name__ == "__main__":` |
   | TypeScript | `workflows/typescript/package.json` | The green arrow next to the `start` script |
   | .NET | `workflows/dotnet/Program.cs` | The run menu at the top of the window. Choose **BankingWorker**, then **Edit Configurations** |
   | Ruby | `workflows/ruby/worker.rb` | Right-click the file in the Project view, then **More Run/Debug** |
   | Rust | `workflows/rust/src/main.rs` | The green arrow next to `async fn main()` |

2. Choose **Modify Run Configuration**. For .NET, the window is already open.
3. Click in **Environment variables**, paste the last line that `make ide` printed, and click **OK**.
4. Click the green arrow again (for .NET, the run menu) and choose **Debug**. The Debug window opens and shows the Worker's log.

**VS Code**

1. Install the debugger extension for your language: Extension Pack for Java, Go, Python Debugger, C#, VSCode rdbg Ruby Debugger or CodeLLDB (Rust). TypeScript needs none.
2. For Python, open the Command Palette, run **Python: Select Interpreter**, and choose the one in `.venv`.
3. In the `temporal-demo-banking-app-money-transfer` folder, create `.vscode/launch.json` with this content:

   ```json
   {
     "version": "0.2.0",
     "configurations": [
       { "name": "Java Worker", "type": "java", "request": "launch", "mainClass": "banking.BankingWorker",
         "cwd": "${workspaceFolder}/workflows/java", "envFile": "${workspaceFolder}/ide.env" },
       { "name": "Go Worker", "type": "go", "request": "launch", "mode": "auto",
         "program": "${workspaceFolder}/workflows/go", "envFile": "${workspaceFolder}/ide.env" },
       { "name": "Python Worker", "type": "debugpy", "request": "launch", "module": "banking_workflows.worker",
         "cwd": "${workspaceFolder}", "envFile": "${workspaceFolder}/ide.env" },
       { "name": "TypeScript Worker", "type": "node", "request": "launch",
         "program": "${workspaceFolder}/workflows/typescript/lib/worker.js", "cwd": "${workspaceFolder}/workflows/typescript",
         "envFile": "${workspaceFolder}/ide.env" },
       { "name": ".NET Worker", "type": "coreclr", "request": "launch",
         "program": "${workspaceFolder}/workflows/dotnet/bin/Debug/net11.0/BankingWorker.dll", "cwd": "${workspaceFolder}/workflows/dotnet",
         "envFile": "${workspaceFolder}/ide.env" },
       { "name": "Rust Worker", "type": "lldb", "request": "launch",
         "cargo": { "args": ["build", "--manifest-path", "workflows/rust/Cargo.toml", "--bin", "banking-worker"] },
         "cwd": "${workspaceFolder}/workflows/rust", "envFile": "${workspaceFolder}/ide.env" },
       { "name": "Ruby Worker", "type": "rdbg", "request": "launch", "script": "worker.rb",
         "cwd": "${workspaceFolder}/workflows/ruby",
         "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
       { "name": "PHP: listen for Xdebug", "type": "php", "request": "launch", "port": 9003 }
     ]
   }
   ```

4. For Ruby with `ENCRYPT=1` or `CLOUD_ENV=cloud.env`: the Ruby debugger can't read `ide.env`, so copy its other lines into the Ruby Worker's `env`.
5. Open **Run and Debug**, choose your Worker, and press F5. The Debug Console shows the Worker's log.

**Zed**

1. Open the `temporal-demo-banking-app-money-transfer` folder in Zed.
2. For Java, install the **Java** extension and uninstall **Java with Eclipse JDTLS** if you have it: with both, the debugger doesn't load. Then quit and reopen Zed. For Ruby, install the **Ruby** extension. Go, Python, TypeScript, Rust and PHP need nothing. Zed has no documented debugger for .NET: use Rider or VS Code for it.
3. For Python, check that the toolchain in the status bar is the one in `.venv`. If it isn't, click it and choose `.venv`.
   For Java, point Zed at your JDK 25, because Zed's Java language server won't start on an older JDK. Open Zed's settings (Cmd+, on macOS) and add this, with the path to your JDK 25. On macOS, `/usr/libexec/java_home -v 25` prints it:

   ```json
   "lsp": {
     "jdtls": {
       "settings": {
         "java_home": "/Library/Java/JavaVirtualMachines/temurin-25.jdk/Contents/Home"
       }
     }
   }
   ```

   Then quit and reopen Zed, open `workflows/java/src/main/java/banking/BankingWorker.java`, and wait until the status bar stops showing the project import. The debugger can't start the Worker before that.
4. In the `temporal-demo-banking-app-money-transfer` folder, create `.zed/debug.json` with this content:

   ```json
   [
     { "label": "Java Worker", "adapter": "Java", "request": "launch", "mainClass": "banking.BankingWorker",
       "cwd": "$ZED_WORKTREE_ROOT/workflows/java",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "Go Worker", "adapter": "Delve", "request": "launch", "mode": "debug",
       "program": "$ZED_WORKTREE_ROOT/workflows/go", "cwd": "$ZED_WORKTREE_ROOT/workflows/go",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "Python Worker", "adapter": "Debugpy", "request": "launch", "module": "banking_workflows.worker",
       "cwd": "$ZED_WORKTREE_ROOT",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "TypeScript Worker", "adapter": "JavaScript", "type": "node", "request": "launch",
       "program": "$ZED_WORKTREE_ROOT/workflows/typescript/lib/worker.js", "cwd": "$ZED_WORKTREE_ROOT/workflows/typescript",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "Ruby Worker", "adapter": "rdbg", "request": "launch", "script": "worker.rb",
       "cwd": "$ZED_WORKTREE_ROOT/workflows/ruby",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "Rust Worker", "adapter": "CodeLLDB", "request": "launch", "sourceLanguages": ["rust"],
       "build": { "command": "cargo", "args": ["build", "--bin", "banking-worker"], "cwd": "$ZED_WORKTREE_ROOT/workflows/rust" },
       "program": "$ZED_WORKTREE_ROOT/workflows/rust/target/debug/banking-worker", "cwd": "$ZED_WORKTREE_ROOT/workflows/rust",
       "env": { "BANKING_BACKEND_URL": "http://127.0.0.1:8001", "TEMPORAL_DEBUG": "true" } },
     { "label": "PHP: listen for Xdebug", "adapter": "Xdebug", "request": "launch", "port": 9003 }
   ]
   ```

5. If you used `ENCRYPT=1` or `CLOUD_ENV=cloud.env`: Zed can't read `ide.env`, so copy its other lines into your Worker's `env` in the same `"NAME": "value"` form.
6. Press F4 (or run **debugger: start** from the Command Palette), choose your Worker, and press Enter. The Debug panel opens at the bottom and shows the Worker's log.

**PHP, in PhpStorm, VS Code or Zed**

1. Start listening for Xdebug. In PhpStorm, choose **Run > Start Listening for PHP Debug Connections**. In VS Code, create the `launch.json` above, choose **PHP: listen for Xdebug** in **Run and Debug**, and press F5. In Zed, create the `debug.json` above, press F4, and choose **PHP: listen for Xdebug**.
2. In the terminal, in the `temporal-demo-banking-app-money-transfer` folder, start the Worker. RoadRunner starts the PHP processes, and Xdebug connects them to your IDE:

   ```bash
   cd workflows/php
   env $(cat ../../ide.env) XDEBUG_MODE=debug XDEBUG_SESSION=1 php serve.php
   ```

**Then, for every language:** look in the Worker's log for a line such as `Java worker started, listening on task queue: MoneyTransfer`. If it isn't there, read the error above it.

**After you change the code:** stop the Worker and start it again with **Debug**. For TypeScript, first run `npm run build` in `workflows/typescript`. For .NET in VS Code, first run `dotnet build` in `workflows/dotnet`.

### 4. Check that the Worker is connected

1. Open the app at http://localhost:8000.
2. On the phone, press **Send money**, then **Review transfer**, then **Confirm transfer**.
3. Watch **Behind the scenes**: each step turns green, and the phone ends on **Transfer complete**.

If the first step never starts, the Worker isn't running or can't reach Temporal: check the Worker's log. If a step keeps retrying, the Worker can't reach the fake bank: check that its environment variables match `ide.env`.

### 5. Set breakpoints and step through a transfer

You start each transfer from the app, as in step 4. The app asks Temporal to start the Workflow, and Temporal gives the work to the Worker running in your IDE. That's when your breakpoints fire.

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

Check that the button in the app's top-right corner reads **Scenario: Happy Path**. If it doesn't, click it and pick **Happy Path**. Bug in Workflow runs a different Workflow, so these breakpoints don't fire for it.

Send another transfer from the app, as in step 4:

1. Your IDE stops at the Workflow breakpoint. In the app, **Validate transfer** is green, and the Workflow is about to ask Temporal to run the withdrawal. In your IDE, look at `input` to see the transfer.
2. Continue. Temporal schedules the withdrawal, and your Worker picks it up.
3. Your IDE stops at the Activity breakpoint. This is ordinary code that calls the bank. Step through it to watch the call to the fake bank.
4. Continue. The Activity returns its confirmation to Temporal, and the Workflow goes on to the deposit and the notification.

Temporal's timeouts keep running while you're paused:

- **In Workflow code**, `make ide` gives each Workflow Task 2 minutes, the most Temporal allows (normally it's 10 seconds). If you stay paused longer, Temporal hands the task out again, and the Worker logs errors such as `UnableToAcquireLockException` and `Workflow task not found`. Continue, and the transfer still finishes.
- **Use Continue, not Step Over, on an Activity call in Workflow code.** Step Over waits for the Activity to finish, then stops on the next line in a later Workflow Task, sometimes without your IDE bringing it to the front. Left paused there, the transfer stalls and then times out.
- **After a timeout, the Worker replays the Workflow from the start**, so it stops again at breakpoints on steps the transfer already finished. Press Continue to get past them.
- **In an Activity**, each attempt has 5 seconds. If you stay paused longer, Temporal starts another attempt, and **Behind the scenes** shows it. Continue, and the transfer finishes.
- **Human-in-the-Loop** waits 30 seconds for an approval, and that wait keeps counting while you're paused.

Every other scenario works the same way with a different breakpoint. Each section of the [RUNBOOK walkthrough](RUNBOOK.md#the-walkthrough) says where, under **With the Worker in your IDE**.

### 6. Present the demo

Follow [RUNBOOK.md](RUNBOOK.md#the-walkthrough). Before each section, clear your breakpoints and set only the one the section names under **With the Worker in your IDE**, or every transfer stops at them.

### 7. Stop

Stop the Worker in your IDE. Then, in the `temporal-demo-banking-app-money-transfer` folder, run `make down`.

## The six scenarios

Click the **Scenario:** button in the app's top-right corner to pick one. The [RUNBOOK](RUNBOOK.md#the-walkthrough) walks through each.

| Scenario | What happens | Temporal feature |
|---|---|---|
| **Happy Path** | Validate, Withdraw, Deposit and Notify all succeed | Workflow orchestration |
| **Advanced Visibility** | The same transfer as Happy Path. In the Temporal UI, you find transfers by their current step with the `Step` Search Attribute | Search Attributes |
| **Human-in-the-Loop** | A transfer over $1,000 waits up to 30 seconds for a bank employee to approve or deny it | Signals, waiting with a timeout |
| **API Downtime** | The withdrawal fails 4 times, then succeeds on a retry | Retry policies with backoff |
| **Bug in Workflow** | A bug after the withdrawal stops the transfer until you deploy a fix. Then it finishes | Workflow Task retries, fixing a running Workflow |
| **Invalid Account** | The bank rejects the deposit, so the Workflow gives the money back | Non-retryable errors, compensation (saga) |

## Every SDK

The same Workflow is written in all eight languages that have a Temporal SDK. The app's **Workflow code** panel has a tab for each. Choose the Worker with `WORKER`. The default is `python`.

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

Every Worker has the same two Workflow Types:

- `AccountTransferWorkflow` runs five of the scenarios. Its code is the same for all five. The fake bank decides whether a step fails.
- `AccountTransferWorkflowRecoverableFailure` runs Bug in Workflow. It has a version 1 with the bug and a version 2 with the fix. Each browser gets its own Task Queue for it.

The server starts Workflows and sends Signals by name, so it works with any Worker. All Workers use the same `MoneyTransfer` Task Queue, the same `approveTransfer` and `denyTransfer` Signals, the same `Step` Search Attribute, and the same encryption format. So `ENCRYPT=1` works in every language, and one codec server decrypts them all.

Run one Worker at a time. They poll the same Task Queue, but their Activity names differ, so a second language would pick up tasks it can't run.

The hosted demo runs the Go Worker on Temporal Cloud, and the Python Worker has also been run against Temporal Cloud. The other Workers read the same Temporal Cloud settings but haven't been run against Temporal Cloud yet.

## Payload Encryption

Add `ENCRYPT=1` to encrypt Workflow and Activity data with AES-GCM:

```bash
make demo ENCRYPT=1
```

The Worker encrypts each payload before it goes to Temporal and decrypts it when it comes back. Temporal stores only the encrypted bytes. A codec server also starts on http://localhost:8081, so the Temporal UI can show the data.

In the Temporal UI at http://localhost:8233:

1. Open a transfer. Its Activity inputs and results show as `binary/encrypted`.
2. In the top-right corner of the Workflows page, select **Configure Codec Server**, set the endpoint to `http://localhost:8081`, and apply it.
3. The payloads now show as plain data. Your browser sends them to the codec server and shows the result, so the decrypted data never goes through Temporal.

A few things stay readable:

- The server doesn't encrypt, so the input it starts a Workflow with is plain JSON.
- Search Attribute values, such as `Step`, are never encrypted.
- The Worker reports progress to the server over plain HTTP on the internal port, 8001. That traffic doesn't go through Temporal.

## Temporal Cloud

To use your own Temporal Cloud Namespace in place of the local Temporal server:

1. Add a Search Attribute named `Step`, of type Keyword, to the Namespace. Without it, every transfer except Bug in Workflow stalls. The local Temporal server adds it for you, but Temporal Cloud doesn't.
2. Create `cloud.env` from the template, and fill in your Namespace, its address and your credentials:

   ```bash
   cp cloud.env.example cloud.env
   ```

   `cloud.env` supports two ways to sign in. Use one:

   | Method | Settings |
   |---|---|
   | **API key** (preferred) | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` |
   | **mTLS certificate** | `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_CERT_PATH`, `TEMPORAL_KEY_PATH` |

3. Start the demo with it. Add `ENCRYPT=1` to encrypt the data in Temporal Cloud too.

   ```bash
   make demo CLOUD_ENV=cloud.env
   ```

No local Temporal server starts. The Worker and the server connect to your Namespace. The app's **Temporal UI** button opens your Namespace in Temporal Cloud.

To connect the PHP Worker to Temporal Cloud outside Docker, start it with `php serve.php`, not `rr serve -c .rr.yaml`. `serve.php` adds RoadRunner's TLS settings when an API key or certificate is set.

### mTLS key permissions on Linux

If you use a certificate and the server or Worker stops at startup with "permission denied" on `/certs/client.key`, the containers can't read your key file. They don't run as root: the server and the Python, Go, Java, Ruby, PHP and Rust Workers run as user ID 10001, the TypeScript Worker as 1000, and the .NET Worker as 1654. Docker gives them your key file with the owner and permissions it has on your machine, so a key that belongs to you with mode `600` is unreadable to them.

To fix it:

1. Copy the key into a folder only you can open, and make the copy readable:

   ```bash
   mkdir -m 700 ~/.temporal-demo-certs
   install -m 644 /path/to/client.key ~/.temporal-demo-certs/client.key
   ```

2. In `cloud.env`, set `TEMPORAL_KEY_PATH` to the copy's full path, for example `TEMPORAL_KEY_PATH=/home/<you>/.temporal-demo-certs/client.key`. Compose doesn't expand `~` in this file.
3. Run `make demo CLOUD_ENV=cloud.env` again.

The copy is safe to make readable because only you can open its folder. On macOS, Docker Desktop and Colima usually hide this problem. If you see the same error there, use the same fix.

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

Step 5 of [Run the Worker in your IDE](#5-set-breakpoints-and-step-through-a-transfer) lists each language's transfer Workflow and Activities files. [RUNBOOK section 5](RUNBOOK.md#5-a-bug-pauses-the-transfer-until-you-deploy-a-fix-bug-in-workflow) lists the Bug in Workflow files.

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
├── Makefile               # make help lists the commands
├── RUNBOOK.md             # How to present the demo
├── DEPLOYING.md           # How to host it for other people
└── scripts/start.sh       # Launcher that also runs without Docker
```

## Development

```bash
make dev     # The demo plus a Vite dev server on :5173. The server rebuilds when a file under server/ changes
make test    # Every test suite, in Docker
```

In `make dev`, use the app on http://localhost:5173. The copy on :8000 is the one built into the server. Saving a file under `server/` rebuilds and restarts the server in a few seconds. That forgets every browser's session, and Vite reloads the app. The Worker doesn't reload: rebuild it with `make worker`, with the same `WORKER` you started with.

`make test` runs:

- `go vet` and `go test -race` on the server
- the tests of all eight Workers, with Ruff on Python, and `cargo fmt --check` and Clippy on Rust
- type-check, ESLint and build on the frontend

For the Go Worker, `make test` skips the tests that start a Temporal dev server. Run those with `go test ./...` in `workflows/go`, with the `temporal` CLI on your `PATH`.

The **Workflow code** panel's code lives in `frontend/src/data/workflowCode.ts`. It copies each Workflow file line for line, without the package line, imports and doc comments. Nothing generates it, so update it by hand whenever a Workflow file changes. Also update the code the docs quote: the RUNBOOK's **Show the code** notes, which link to line numbers, and the breakpoint table in step 5 of [Run the Worker in your IDE](#5-set-breakpoints-and-step-through-a-transfer).

### Without Docker

`./scripts/start.sh` starts the demo with Docker if you have it, and without Docker if you don't. It takes `--worker <language>`, `--encrypt` and `--cloud-env <path>`. It runs in the foreground: press Ctrl+C in its terminal to stop everything. Without Docker, open the app at http://localhost:5173, and you need:

- [Go](https://go.dev/dl/), [uv](https://docs.astral.sh/uv/) and [Node.js](https://nodejs.org/)
- the [Temporal CLI](https://docs.temporal.io/cli), unless you use `--cloud-env`
- the toolchain for your Worker's language, from [step 1](#1-get-the-code-and-install-your-languages-tools) of Run the Worker in your IDE

To start each part by hand instead, install the dependencies once, in the `temporal-demo-banking-app-money-transfer` folder:

```bash
uv sync --all-packages
(cd frontend && npm install)
```

Then open four terminals in that folder and run one command in each:

```bash
temporal server start-dev --search-attribute Step=Keyword                                # Temporal on :7233
(cd server && BANKING_INTERNAL_ADDR=127.0.0.1:8001 go run .)                             # The server: API on :8000, the fake bank on 127.0.0.1:8001
BANKING_BACKEND_URL=http://127.0.0.1:8001 uv run --package banking-demo-workflows worker  # The Python Worker
(cd frontend && npm run dev)                                                             # The app on :5173
```

`go run .` builds the server without the app inside, so open the app on :5173, where Vite serves it.

For encryption, add `BANKING_ENCRYPT=1` to the Worker's command, and run the codec server in a fifth terminal:

```bash
uv run --package banking-demo-workflows python -m banking_workflows.codec_server         # Codec server on :8081
```

## How the Workflow code was written

The Workflow and Activity code is written and reviewed with [Claude Code](https://claude.com/claude-code) and Temporal's [temporal-developer skill](https://github.com/temporalio/skill-temporal-developer). The skill gives Claude Temporal's best practices for each SDK: determinism, error handling and retries, the saga pattern, and replay testing. If you change the Workflows with an AI assistant, load that skill first.
