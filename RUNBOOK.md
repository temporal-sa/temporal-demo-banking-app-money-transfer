# Runbook: Banking money transfer demo

This runbook is for presenting the demo. The [README](README.md) explains what it is and how it's built.

## What it shows

A customer sends money between accounts in a phone banking app, and a Temporal Workflow moves it: validate, withdraw, deposit, notify. Each scenario breaks the transfer a different way, and the Workflow handles it without the app or a person stepping in.

The demo makes five problems visible:

- **A bank API goes down partway through a transfer.** The withdrawal call fails four times and then recovers. The Workflow retries it on a backoff and the transfer finishes. Beat 2 shows it.
- **The money left one account and can't reach the other.** The deposit is rejected for good, so the Workflow reverses the withdrawal. Beat 3 shows it.
- **Some transfers need a person to approve them before the money moves.** The Workflow waits for a bank employee's approval, with a 30-second deadline. Beat 4 shows it.
- **A bug in the transfer code.** The transfer pauses where the bug is instead of failing, and finishes once the fix is deployed. Beat 5 shows it, on a local run.
- **The server running the transfer code crashes.** The transfer waits, and carries on from its last finished step when a Worker comes back. Beat 8 shows it, in a crashable environment or locally.

## Before you start

- Install Docker with Compose, and `make`. The Temporal dev server, the Go server binary (with the React SPA embedded), and the Worker all run in containers. To run without Docker, `scripts/start.sh` (pass `--worker go` to match the hosted Worker) runs everything as local processes instead; it needs the [Temporal CLI](https://docs.temporal.io/cli), [Go](https://go.dev/dl/), [uv](https://docs.astral.sh/uv/) and [Node.js](https://nodejs.org/), and serves the app through Vite at http://localhost:5173.
- Clone the repo. The first start builds the containers.
- Locally, the demo uses ports 7233 and 8233 (Temporal), 8000 (the Go server serving the embedded SPA and public browser API; internal Worker callbacks stay on port 8001 inside the Compose network, unpublished), plus 8081 with `ENCRYPT=1`.
- To run against Temporal Cloud instead of the local dev server:
  1. Copy `cloud.env.example` to `cloud.env` and set `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, and either `TEMPORAL_API_KEY` or `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`.
  2. Add the Search Attribute `Step` (Keyword) to the Namespace if you'll run **Advanced Visibility**. The local dev server registers it at start; a Cloud Namespace doesn't have it until you add it.
  3. Start with `make demo WORKER=go CLOUD_ENV=cloud.env`.

### On tmprl-demo.cloud

The catalog runs this demo at https://banking-app.tmprl-demo.cloud behind Temporal SSO sign-in (`temporalAuthRequired: true`), connected to a Temporal Cloud Namespace. It deploys two components built from this repo:

- **`backend` (`docker/server.Dockerfile`):** a single Go binary that embeds the built React SPA and serves both the web app and the public browser API on port 8000 (`http`, routed by ingress), plus the Worker's `/api/internal/*` callbacks on a separate internal port 8001 (`internal`, unrouted). It runs one replica because browser sessions live in memory, and sets `BANKING_TRUSTED_PROXIES` to the cluster VPC range so per-IP rate limits see each visitor's IP rather than the ingress proxy.
- **`worker` (`docker/worker-go.Dockerfile`):** the Go Temporal Worker polling the default `MoneyTransfer` Task Queue and reporting step events and pending approvals to `http://backend:8001`.

The public read-only Temporal UI is turned off (`publicUI: false`), so on the shared deployment **Temporal UI** and **Open execution** open Temporal Cloud and need access to that Namespace. In a crashable environment, **Temporal UI** opens that environment's own Temporal dev server UI directly.

Each browser gets its own demo. Your scenario, transfers and **Bank operations** approvals are yours alone, and a new browser starts on **Happy Path**. Tabs and windows in one browser profile share a demo; a private window or another browser starts a new one. Other presenters can still see your transfers in the Temporal UI, because everyone shares the Namespace.

Your demo lives in the server's memory. After 30 minutes without a request from your browser, or when the server restarts after a deploy, it's gone: the header still shows the last scenario, but the next transfer runs as **Happy Path**. Reload the page and pick the scenario again.

The hosted demo enforces traffic limits that a presenter can reach:

- **Three transfers in progress per browser.** A fourth shows a yellow **Transfer not sent** banner on the review screen, "You already have 3 transfers in progress; wait for one to finish", and no Workflow starts. A transfer counts until its Workflow is over. A denied **Human-in-the-Loop** transfer counts until its 30-second approval window closes, though the phone shows it as over at once. A **Bug in Workflow** transfer counts until the fix lets it finish or its 5-minute execution timeout closes it; terminating it in the Temporal UI doesn't free its place sooner. Before an audience, don't leave three **Bug in Workflow** transfers behind; if you have, open a private window, which the demo treats as a new browser.
- **Five transfers in quick succession, then one a second.** Faster than that, the banner reads "Too many transfers at once". Wait a second and press **Confirm transfer** again.
- **An amount from $0.01 to $1,000,000.** Outside that, the banner gives the range.
- **300 transfers in progress across everyone.** Past it, the banner reads "The demo is busy with other people's transfers; try again shortly".

The banner keeps you on the review screen with your accounts and amount, so you can confirm again once the reason has passed.

To crash the Worker (beat 8), press **Create crashable environment** on the demo's catalog page, wait for **Running**, and press **Open environment**. It's your own copy of the Go server and Go Worker on a workspace-specific `TEMPORAL_TASK_QUEUE`, backed by its own Temporal dev server, so **Temporal UI** there opens that environment's Temporal UI rather than the shared Namespace. It deletes itself after an hour unless you press **Extend +1h**.

You can't deploy a fix (beat 5) or turn on encryption (beat 7) on tmprl-demo.cloud; both need a local run.

## Start it

From the repository root:

```bash
make demo WORKER=go             # local dev server, Go Worker (matches tmprl-demo.cloud)
make demo WORKER=go ENCRYPT=1   # local, with payload encryption and a codec server
```

`make demo` without `WORKER=go` defaults to `WORKER=python` locally; every beat works the same way on all eight SDKs. `make demo` returns once every service is up and prints the URLs. Stop everything with `make down`.

Open http://localhost:8000, where the Go server serves the embedded SPA and its API. A healthy start shows the **Customer app** tab with a phone on **My Accounts** and a total balance of $180,000.00, **Scenario: Happy Path** and **Temporal UI** buttons in the top-right corner, a **Behind the scenes** panel that reads "Start a transfer to see what happens behind the scenes", and the **Workflow code** panel. The Temporal UI is at http://localhost:8233.

**Temporal UI** in the top-right corner opens the Namespace in the Temporal UI. After you confirm a transfer, **Open execution** at the bottom of **Behind the scenes** opens that transfer's execution.

To give a panel more room on screen, drag the divider between two panels. Double-click a divider to reset it. To put a panel away, press the button in its top-right corner; it folds to a narrow strip you can click to bring it back. The browser remembers the widths and folded panels.

## The walkthrough

Every beat starts the same way: pick the scenario, then send a transfer.

1. Click the **Scenario:** button in the top-right corner (**Demo settings**) and click a scenario under **Choose a scenario**. The settings close and the phone goes back to **My Accounts**.
2. On the phone, press **Send money**. Pick a **From** and a **To** account, type an amount or press one of **$50**, **$100**, **$250**, **$500**, and press **Review transfer**.
3. Press **Confirm transfer**. The phone switches to **Transfer Status**.
4. When it finishes, press **New transfer** to go back to the accounts.

To show the Workflow in Go (matching the Worker running on tmprl-demo.cloud) or another SDK language, pick it in the tabs under **Workflow code**; the panel defaults to **Python** on a fresh browser. The tabs only change what the panel shows. Locally, start a different Worker with `make demo WORKER=<language>`; every beat works the same way on all eight.

The balances on screen are mock data and don't change after a transfer.

Leave **Presentation** on **Detailed** (the default) to see each step's result and error messages in **Behind the scenes**. **Simple** shows only the step's service and its attempt count.

**Behind the scenes** colours each step by its state: cyan while it runs, pink while it waits to retry, yellow while it waits on a person, green when it finishes and red when it fails. The legend at the bottom of the panel spells this out.

### 1. A transfer, step by step (Happy Path)

1. Pick **Happy Path** and send a transfer.
2. **Behind the scenes** lights up **Validate transfer**, **Withdraw funds**, **Deposit funds** and **Send notification** in turn, and the lines for the running step highlight in **Workflow code**. The phone ends on **Transfer complete**. It takes about ten seconds.
3. Say: "The app started one Workflow. Each of these boxes is an Activity, a call to a bank service. Temporal records each step as it finishes, so if anything crashed now, the transfer would pick up after the last finished step instead of starting over."
4. For proof, click **Open execution** and show the Event History: one scheduled, started and completed set per Activity.

The **Workflow code** panel shows excerpts from each SDK's real Workflow, leaving out setup, Signal registration and Activity implementations. Use [Show it in code](#show-it-in-code) for the full code and line links.

### 2. The bank API goes down, and the transfer still finishes (API Downtime)

1. Pick **API Downtime** and send a transfer.
2. **Withdraw funds** turns pink with "Withdraw API unavailable" between attempts, and its label counts up **· attempt 2**, **3**, **4**, with a longer pause each time. The fifth attempt succeeds, and the transfer finishes. Locally, the retries took about 17 seconds.
3. The phone only says "Processing transfer…". The customer never sees the outage.
4. Say: "The withdrawal service was down for a few seconds. Nobody wrote retry code for that. The Activity has a retry policy, and Temporal retried it with backoff until the service came back."
5. For proof, open the execution while it's retrying: the pending Activity shows its attempt count and last failure. The Event History doesn't get an event per failed attempt; it records the Activity once, when it finishes.

The settings say the deposit fails in this scenario. In the code, it's the withdrawal. The retry policy has no attempt limit.

### 3. The deposit is rejected, and the money goes back (Invalid Account)

1. Pick **Invalid Account** and send a transfer to any account.
2. **Validate transfer** and **Withdraw funds** succeed. **Deposit funds** fails on its first attempt with "Account is invalid", and a **Compensation (saga)** list appears with **Undo withdrawal**. The phone ends on **Transfer reversed**: "Funds have been returned to your account."
3. Say: "This time retrying can't help: the account doesn't exist. The Activity marks the error as not retryable, so Temporal stops right away, and the Workflow runs the step that puts the money back."
4. For proof, open the execution. It ends **Failed** with type `DepositFailed`, and the history shows `UndoWithdraw` completing before the failure (on the Python Worker, the Activity name is `undoWithdraw`).

This scenario fails every transfer, whichever accounts you pick. The **Invalid Test Account** in the **To** list doesn't change anything.

### 4. A bank employee approves the transfer (Human-in-the-Loop)

1. Pick **Human-in-the-Loop** and send a transfer.
2. After the withdrawal, the phone shows **Awaiting approval** and **Behind the scenes** shows **Await approval** in yellow, under a **Waiting for approval** banner.
3. Switch to the **Bank operations** tab. The transfer appears as a card marked **Waiting for approval** within a couple of seconds. Press **Approve** within 30 seconds of the withdrawal.
4. Switch back to **Customer app**. The deposit and notification run, and the phone ends on **Transfer complete**.

   To stay on **Customer app**, press **Approve transfer** in the **Waiting for approval** banner in **Behind the scenes** instead of steps 3 and 4. It sends the same Signal.
5. Say: "The Workflow has been waiting for a Signal from the bank's back office. It isn't holding a thread or polling a database. When the employee approves, Temporal delivers the Signal and the transfer carries on. It can wait like that for 30 seconds or 30 days."
6. For proof, open the execution and find the `WorkflowExecutionSignaled` event for `approveTransfer`.

Don't use this beat to show compensation. If no one approves in 30 seconds, the Workflow fails with `ApprovalTimeout` and the withdrawal isn't reversed. **Await approval** turns red and the phone shows **Transfer not approved**. **Deny** does the same at once and removes the card from the list, but the Workflow still waits out the 30 seconds and fails the same way; nothing is reversed either way. Use beat 3 for compensation.

### 5. A bug pauses the transfer until you deploy a fix (Bug in Workflow)

This beat needs a local run, because you edit the Workflow code and restart the Worker.

1. Pick **Bug in Workflow** and send a transfer.
2. **Withdraw funds** completes, and then nothing else happens. The phone stays on "Processing transfer…".
3. Open the execution in the Temporal UI. It's **Running**, and the history shows `WorkflowTaskFailed` with "Simulated bug - fix me!", repeating as Temporal retries the Workflow Task. You have 5 minutes from **Confirm transfer** to deploy the fix: the app starts every Workflow with a 5-minute execution timeout, after which the transfer closes as **Timed Out** and the phone shows **Transfer timed out**.
4. Say: "That's a bug in our Workflow code, not an outage. Temporal doesn't fail the transfer or lose the withdrawal. It holds the Workflow where it is and keeps retrying until there's code that works."
5. On the Go Worker (`WORKER=go`), comment out line 170 of `workflows/go/transfer/workflow.go`, `panic("Simulated bug - fix me!")`.
6. Restart the Worker with the fix:
   - With Docker: `make worker WORKER=go` from the repository root.
   - Without Docker: `scripts/start.sh` runs everything in one terminal, so for this beat start the services one by one as in the README's [Development](README.md#development) section, then stop the Worker with `Ctrl-C` and start it again.
7. On the next Workflow Task retry, the transfer continues from after the withdrawal: deposit, then notification. The retries back off, so it can take several seconds. The phone ends on **Transfer complete**.
8. Say: "We fixed the code and restarted the Worker. The transfer picked up after the withdrawal it had already done, and didn't withdraw twice."
9. Undo the edit afterwards: `git checkout -- workflows/go/transfer/workflow.go`.

On another Worker (including the local `make demo` default, `python`), comment out that language's line in step 5, restart with `make worker WORKER=<language>` in step 6 (`make worker` alone for `python`), and undo the same file in step 9.

| Worker | File | Line | Code |
|---|---|---|---|
| Python | `workflows/python/src/banking_workflows/account_transfer_workflow_scenarios.py` | 107 | `raise RuntimeError("Simulated bug - fix me!")` |
| TypeScript | `workflows/typescript/src/workflows.ts` | 100 | `throw new Error('Simulated bug - fix me!');` |
| Java | `workflows/java/src/main/java/banking/AccountTransferWorkflow.java` | 78 | `throw new IllegalStateException("Simulated bug - fix me!");` |
| .NET | `workflows/dotnet/AccountTransferWorkflow.workflow.cs` | 80 | `throw new InvalidOperationException("Simulated bug - fix me!");` |
| Ruby | `workflows/ruby/lib/banking/account_transfer_workflow.rb` | 74 | `raise 'Simulated bug - fix me!' if @workflow_type == BUG` |
| PHP | `workflows/php/src/TransferWorkflow.php` | 78 | `throw new \Error('Simulated bug - fix me!');` |
| Rust | `workflows/rust/src/workflow.rs` | 156 | `panic!("Simulated bug - fix me!");` |

The settings say this scenario "demonstrates versioning/patching". The walkthrough above fixes the code in place. The fix only removes code after the point where the Workflow stopped, so the transfer's history replays cleanly on the new code.

On tmprl-demo.cloud you can show steps 1 to 4 but not the fix. The transfer closes as **Timed Out** 5 minutes after it started, or terminate it sooner; see [Reset and tear down](#reset-and-tear-down). Locally you can still show the fix, as long as you deploy it within those 5 minutes.

### 6. Find transfers by step (Advanced Visibility, optional)

1. Pick **Advanced Visibility** and send a transfer. It runs like **Happy Path**.
2. In the Temporal UI's Workflows list, filter with `Step="Deposit"` while a transfer is depositing, or `Step="Send notification"` after it finishes. Locally you can also run `temporal workflow list --query 'Step="Send notification"'`.
3. Say: "The Workflow tags itself with the step it's on, so operations can find every transfer stuck at the deposit with one search, without a separate status table."

The `Step` Search Attribute has to exist on the Namespace. If it doesn't, this transfer stalls; see [When something goes wrong](#when-something-goes-wrong).

### 7. Keep the payloads encrypted (optional, local)

1. Start with `make demo WORKER=go ENCRYPT=1` and send any transfer. The codec server takes a few seconds longer than the rest to answer.
2. In the Temporal UI, open the execution. The Activity inputs and results show encoding `binary/encrypted` instead of account numbers and amounts. The Workflow's own start input is still readable, because the server starts the Workflow without the codec; see [the encryption entry](#encrypt-payloads-before-they-leave-the-worker).
3. On **Workflows**, select **Configure Codec Server** in the top-right corner and set the endpoint to `http://localhost:8081`. The payloads now show in clear text.
4. Say: "The Worker encrypts everything before it leaves the process. Temporal stores and shows ciphertext. Your browser decrypts it through a codec server you run, so the plaintext never goes through Temporal."

### 8. Crash the Worker mid-transfer (crashable environment, or local)

On tmprl-demo.cloud, run this in a crashable environment; see [On tmprl-demo.cloud](#on-tmprl-democloud). Keep its catalog page open next to the app. Locally, keep a terminal open at the repository root.

1. Pick **Happy Path** and send a transfer. Any scenario works; Happy Path is the clearest.
2. As soon as **Validate transfer** turns green, take the Worker away:
   - In a crashable environment, press **Scale down workers**. The catalog shows **Workers scaled to zero**.
   - Locally, run `docker compose kill worker-go`, or `worker-<language>` (such as `worker-python`) if you started another Worker.
3. The steps that finished stay green, the next step waits, and the badge at the top of **Behind the scenes** still reads **Running**. The phone stays on "Processing transfer…", and the app keeps answering. If you took the Worker away while a step was cyan, that step stays cyan.
4. Say: "The process running the transfer code is gone. The transfer hasn't failed, and nothing is retrying in a loop. Temporal knows which steps are done and is holding the next one until a Worker asks for it."
5. Bring the Worker back: press **Scale up workers**, or run `docker compose start worker-go` (or `worker-<language>`). Within a few seconds the next step runs and the transfer finishes. A step that was cyan runs again, because its attempt on the old Worker never reported back. Locally, a transfer finished after 15 seconds without a Worker.
6. Say: "A new Worker picked up where the old one stopped. Nobody restarted the transfer, and the withdrawal didn't run twice."
7. For proof, open the execution: one scheduled, started and completed set per step, with no failure.

**Crash workers** deletes the Worker the way a crash would, and Kubernetes starts a new one straight away. The pause is shorter than a scale-down, so the steps hardly stop.

To show that the app doesn't need a Worker, use **Human-in-the-Loop**: take the Worker away once the phone shows **Awaiting approval**, press **Approve**, then bring the Worker back within 30 seconds. The Signal waits in Temporal, and the transfer finishes when the Worker returns.

## Show it in code

Each link points at a fixed commit. Open a file locally with `code -g <path>:<line>`.

The hosted deployment runs two Go binaries:

- **The server (`server/`)** embeds the built React SPA into the binary and serves both the UI and the public browser API on port 8000, while serving the Worker's `/api/internal/*` callbacks on a separate internal port 8001.
- **The Go Worker (`workflows/go/`)** registers one Workflow function, `transfer.AccountTransfer`, under all six Workflow Type names ([`workflows/go/main.go` lines 48–52](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/workflows/go/main.go#L48-L52)), and branches on `workflow.GetInfo(ctx).WorkflowType.Name`.

### Serve the SPA and API from one Go binary

**When to use it:** when someone asks how the web app, API and Worker callbacks are deployed without a separate frontend container.

**Where it is:** [`docker/server.Dockerfile` lines 15–23](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/docker/server.Dockerfile#L15-L23) (`code -g docker/server.Dockerfile:15`), [`server/web/web.go` lines 12–22](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/web/web.go#L12-L22) (`code -g server/web/web.go:12`), [`server/internal/httpapi/spa.go` lines 9–36](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/httpapi/spa.go#L9-L36), and [`server/internal/httpapi/server.go` lines 67–112](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/httpapi/server.go#L67-L112)

```go
//go:embed all:spa
var embedded embed.FS

// SPA is the built frontend, with index.html at its root.
func SPA() fs.FS {
	sub, err := fs.Sub(embedded, "spa")
	if err != nil {
		panic(err) // the embed directive guarantees spa/ exists
	}
	return sub
}
```

```go
// Anything else under /api/, /api/internal/ included, is a JSON 404 here.
mux.HandleFunc("/api/", notFound)
mux.Handle("/", spaHandler(s.SPA))
```

**What you need to understand:**

- `docker/server.Dockerfile` builds the Vite/React frontend in a Node stage, copies `dist/` into `server/web/spa`, and compiles one static Go binary with `go:embed`. There is no nginx container.
- The single binary runs two HTTP listeners ([`server/main.go` lines 59–60](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/main.go#L59-L60)): port 8000 serves the embedded SPA and browser API (same origin, no CORS headers), and port 8001 serves only `/api/internal/*` for the Worker's callbacks. Ingress routes only port 8000.
- The Worker stays a separate process and container (`docker/worker-go.Dockerfile`), so crashing or scaling the Worker never takes down the web app or API.

### Retry a flaky bank API without writing retry code

**When to use it:** after beat 2 or beat 8, or when someone asks what it took to survive the outage.

**Where it is:** [`workflows/go/transfer/workflow.go` lines 101–110](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L101-L110) (`code -g workflows/go/transfer/workflow.go:101`) and [lines 133–139](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L133-L139)

```go
// No MaximumAttempts: an outage can last longer than any count we'd pick,
// so Activities retry until they succeed or fail non-retryably.
ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
	StartToCloseTimeout: 5 * time.Second,
	RetryPolicy: &temporal.RetryPolicy{
		InitialInterval:    time.Second,
		BackoffCoefficient: 2,
		MaximumInterval:    30 * time.Second,
	},
})
```

```go
// Withdraw
if err := upsertStep("Withdraw"); err != nil {
	return Output{}, err
}
if err := workflow.ExecuteActivity(ctx, acts.Withdraw, idempotencyKey, input.Amount, workflowType).Get(ctx, nil); err != nil {
	return Output{}, err
}
```

**What you need to understand:**

- The first retry waits 1 second, and each wait doubles, up to 30 seconds. In beat 2 the waits are 1, 2, 4 and 8 seconds before the fifth attempt succeeds.
- `MaximumAttempts` is unset (zero), so the Activity retries until it succeeds. The 5-second `StartToCloseTimeout` limits one attempt, not the total. To cap the total time, set `ScheduleToCloseTimeout`; to cap the count, set `MaximumAttempts`.
- Every scenario shares this `workflow.WithActivityOptions` context, including **Happy Path**.
- The same settings carry beat 8. An attempt that was running on a crashed Worker times out after 5 seconds and runs again on the next Worker. With no total cap, the transfer waits as long as the Worker is gone.
- Temporal schedules each retry on the server. The Worker holds nothing while it waits, and a Worker restart in the middle doesn't reset the count.
- The Workflow creates an idempotency key with `workflow.SideEffect` and `uuid.NewString()` ([`workflows/go/transfer/workflow.go` lines 113–118](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L113-L118)) and passes it to `Withdraw` and `Deposit`, so a real bank API could ignore a repeated call. `SideEffect` records the generated value in history and returns the same key on replay. The mock Activities don't use the key.

**What the customer doesn't write:** a retry loop, a backoff timer, a queue to park failed calls on, or a job to pick them back up.

**Docs:** [Retry Policies](https://docs.temporal.io/encyclopedia/retry-policies), [Go: Activity timeouts and retries](https://docs.temporal.io/develop/go/activities/timeouts)

### Stop retrying when retrying can't help

**When to use it:** during beat 3, or when someone asks how Temporal knows not to retry forever.

**Where it is:** [`workflows/go/transfer/activities.go` lines 68–74](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/activities.go#L68-L74) (`code -g workflows/go/transfer/activities.go:68`)

```go
if result == invalidAccount {
	a.Backend.Emit(workflowID, Event{Step: "deposit", Status: "failed", Error: "Account is invalid"})
	// Retrying can't fix a bad account, so the Workflow compensates at once.
	return DepositResponse{}, temporal.NewNonRetryableApplicationError(
		"Deposit activity failed, account is invalid", "InvalidAccount", nil,
	)
}
```

**What you need to understand:**

- `NewNonRetryableApplicationError` tells Temporal to fail the Activity on this attempt, whatever the retry policy says. The deposit runs once.
- Any other error returned from an Activity (including `temporal.NewApplicationError`, which `Withdraw` returns in beat 2) is retryable by default.
- The error type (`"InvalidAccount"`) lets you choose in one place instead: list `"InvalidAccount"` in `RetryPolicy.NonRetryableErrorTypes`, and the Activity can return a normal retryable `ApplicationError`.

**Docs:** [Failures: Application Failure](https://docs.temporal.io/references/failures#application-failure), [Go error handling](https://docs.temporal.io/develop/go/best-practices/error-handling)

### Put the money back when the deposit fails

**When to use it:** right after the previous entry, or when someone asks what happens to money that has already left.

**Where it is:** [`workflows/go/transfer/workflow.go` lines 173–189](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L173-L189) (`code -g workflows/go/transfer/workflow.go:173`)

```go
// Deposit, and undo the withdrawal if it fails for good
if err := upsertStep("Deposit"); err != nil {
	return Output{}, err
}
var deposit DepositResponse
if err := workflow.ExecuteActivity(ctx, acts.Deposit, idempotencyKey, input.Amount, workflowType).Get(ctx, &deposit); err != nil {
	logger.Info("Deposit failed unrecoverable error, reverting withdraw")
	if err := workflow.ExecuteActivity(ctx, acts.UndoWithdraw, input.Amount).Get(ctx, nil); err != nil {
		return Output{}, err
	}
	message := err.Error()
	var cause *temporal.ApplicationError
	if errors.As(err, &cause) {
		message = cause.Message()
	}
	return Output{}, temporal.NewNonRetryableApplicationError(message, "DepositFailed", nil)
}
```

**What you need to understand:**

- This is the saga pattern in its plainest form: check the error from the step that can fail, and run the compensating Activity that undoes the earlier step before returning.
- `Deposit` only returns an error into this `if` once its retries are over. A transient deposit outage would retry like beat 2 and never reach this code.
- `UndoWithdraw` inherits the same unlimited retry policy from `ctx`, so the refund keeps trying until the bank accepts it. Temporal keeps the Workflow's place through Worker restarts while it does.
- Returning `NewNonRetryableApplicationError` fails the Workflow with type `DepositFailed`, so the failed transfer is easy to find. Panicking instead would pause the Workflow; see the bug entry below.
- Only the deposit is covered. A failure anywhere else after the withdrawal, such as the approval timeout in beat 4, doesn't reach this branch. A transfer with more steps would keep a list of undo steps and run it in reverse.

**Docs:** [Saga pattern](https://docs.temporal.io/design-patterns/saga-pattern)

### Wait for a person's approval, with a deadline

**When to use it:** during beat 4, or when someone asks how the Workflow waits for the back office.

**Where it is:** [`workflows/go/transfer/workflow.go` lines 73–84](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L73-L84) (`code -g workflows/go/transfer/workflow.go:73`) and [lines 144–165](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L144-L165). **Approve** sends the Signal from the Go server, in [`server/internal/httpapi/approvals.go` lines 58–73](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/httpapi/approvals.go#L58-L73) (`code -g server/internal/httpapi/approvals.go:58`), through [`server/internal/temporal/client.go` lines 46–49](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/temporal/client.go#L46-L49).

```go
approved := false
approvals := workflow.GetSignalChannel(ctx, "approveTransfer")
workflow.Go(ctx, func(ctx workflow.Context) {
	for {
		approvals.Receive(ctx, nil)
		if status.TransferState == "waiting" {
			approved = true
		} else {
			logger.Info("Approval not applied. Transfer is not waiting for approval")
		}
	}
})
```

```go
if workflowType == needsApproval {
	// ...
	ok, err := workflow.AwaitWithTimeout(ctx, approvalSeconds*time.Second, func() bool { return approved })
	if err != nil {
		return Output{}, err
	}
	if !ok {
		if err := workflow.ExecuteActivity(ctx, acts.RemoveApproval, input).Get(ctx, nil); err != nil {
			return Output{}, err
		}
		return Output{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("Approval not received within %d seconds", approvalSeconds), "ApprovalTimeout", nil,
		)
	}
}
```

```go
if err := s.Temporal.SignalWorkflow(r.Context(), t.WorkflowID, approveSignal); err != nil {
```

```go
return c.c.SignalWorkflow(ctx, workflowID, "", signalName, nil)
```

**What you need to understand:**

- `workflow.AwaitWithTimeout` blocks until `approved` is true or 30 seconds pass. Temporal keeps the wait and the timer durable, so a Worker restart during the wait doesn't lose either.
- A deterministic `workflow.Go` goroutine listens on the `approveTransfer` Signal channel and sets `approved`. The server sends the Signal by Workflow ID with the Go SDK client; it doesn't need anything from the Worker, so it works while the Worker is down (beat 8).
- On timeout, `AwaitWithTimeout` returns `ok == false`, and the Workflow removes the pending card and fails with `ApprovalTimeout`. It doesn't reverse the withdrawal; that would need the undo step from the previous entry.
- There's no deny Signal. **Deny** in the UI only removes the card. A real approval flow would send the decision in the Signal and act on a denial right away.
- In production the deadline would be hours or days, not 30 seconds. The wait costs the same either way.

**Docs:** [Approval pattern](https://docs.temporal.io/design-patterns/approval), [Go: Signals](https://docs.temporal.io/develop/go/workflows/message-passing)

### A bug pauses the Workflow instead of failing it

**When to use it:** during beat 5, or when someone asks what happens to in-flight transfers when the code is wrong.

**Where it is:** [`workflows/go/transfer/workflow.go` lines 167–171](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L167-L171) (`code -g workflows/go/transfer/workflow.go:167`)

```go
// A panic fails the Workflow Task, not the Workflow. The transfer stays
// Running, and fixing the code lets it carry on from here.
if workflowType == bug {
	panic("Simulated bug - fix me!")
}
```

**What you need to understand:**

- In the Go SDK, a `panic` in Workflow code fails the Workflow Task, not the Workflow Execution. The Workflow stays **Running**, and Temporal retries the task.
- On each retry, the Worker replays the history and hits the same line. Once the Worker runs code without the bug, replay passes that point and the Workflow schedules the deposit. Completed Activities aren't run again, so the withdrawal happens once.
- Returning an `error` from the Workflow function (such as `ApplicationError` in the other scenarios) does fail the Workflow Execution. That's the choice between "this transfer is finished, and failed" and "this is our bug; hold it until we fix it".
- A fix that changes steps the Workflow has already passed can fail replay with a non-determinism error. This fix only removes code after the last recorded step.

**Docs:** [Go error handling](https://docs.temporal.io/develop/go/best-practices/error-handling), [Failures: Errors in Workflows](https://docs.temporal.io/references/failures#errors-in-workflows)

### Tag each transfer with the step it's on

**When to use it:** during beat 6, or when someone asks how operations would find stuck transfers.

**Where it is:** [`workflows/go/transfer/workflow.go` line 32](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L32) and [lines 94–99](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/workflow.go#L94-L99) (`code -g workflows/go/transfer/workflow.go:94`); the attribute is created by the `temporal` service's `--search-attribute Step=Keyword` flag in [`docker-compose.yml` line 40](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/docker-compose.yml#L40), or without Docker in [`scripts/start.sh` line 143](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/scripts/start.sh#L143)

```go
var stepAttribute = temporal.NewSearchAttributeKeyKeyword("Step")
```

```go
upsertStep := func(step string) error {
	if workflowType != advancedVisibility {
		return nil
	}
	return workflow.UpsertTypedSearchAttributes(ctx, stepAttribute.ValueSet(step))
}
```

**What you need to understand:**

- `Step` is a custom Search Attribute. The Workflow updates it before each step, and the Temporal UI, the CLI and the client's list API can filter on it.
- Each update is an event in the Workflow's history.
- The attribute has to be created on the Namespace first, with `temporal operator search-attribute create` locally or in Namespace settings on Temporal Cloud.

**Docs:** [Go: Upsert Search Attributes](https://docs.temporal.io/develop/go/platform/observability)

### Encrypt payloads before they leave the Worker

**When to use it:** during beat 7, or when someone asks whether Temporal sees their customers' data.

**Where it is:** [`workflows/go/main.go` lines 30–35](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/workflows/go/main.go#L30-L35) (`code -g workflows/go/main.go:30`) and [`workflows/go/transfer/codec.go` lines 51–72](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/codec.go#L51-L72)

```go
if transfer.EncryptionEnabled() {
	log.Println("Encrypting payloads")
	options.DataConverter = converter.NewCodecDataConverter(
		converter.GetDefaultDataConverter(), transfer.NewEncryptionCodec(),
	)
}
```

```go
// Encode encrypts each whole payload, metadata included.
func (c *EncryptionCodec) Encode(payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
	encoded := make([]*commonpb.Payload, len(payloads))
	for i, payload := range payloads {
		plain, err := proto.Marshal(payload)
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, nonceSize)
		if _, err := rand.Read(nonce); err != nil {
			return nil, err
		}
		encoded[i] = &commonpb.Payload{
			Metadata: map[string][]byte{
				"encoding":          []byte(encryptedFormat),
				"encryption-key-id": []byte(encryptionKeyID),
			},
			Data: c.aead.Seal(nonce, nonce, plain, nil),
		}
	}
	return encoded, nil
}
```

**What you need to understand:**

- A payload codec runs on every payload the Worker sends to Temporal and every one it receives. This one encrypts with AES-GCM and marks the payload `binary/encrypted`.
- The Workflow and Activity code don't change. Encryption is one option on the client's data converter.
- The server doesn't use the codec. It starts Workflows with the account numbers and amount as input, so those start inputs reach Temporal unencrypted, and `Decode` passes unencrypted payloads through. A production setup would give every client the same codec.
- The codec server (`workflows/python/src/banking_workflows/codec_server.py`) runs the same AES-GCM format over HTTP on port 8081 so the Temporal UI can decode payloads from any Worker in the browser.
- The key is hard-coded in the repo. Production keys come from a key management system, and the key ID in the metadata lets you rotate them.

**Docs:** [Codec Server](https://docs.temporal.io/codec-server), [Set your Codec Server endpoints with Web UI and CLI](https://docs.temporal.io/production-deployment/data-encryption#web-ui)

### Same Workflow, other SDKs

**When to use it:** when someone asks what this looks like in their language.

**Where it is:** one Workflow file per SDK, and the tabs under **Workflow code** show an excerpt of each.

| SDK | Workflow |
|---|---|
| Python | [`workflows/python/src/banking_workflows/account_transfer_workflow_scenarios.py`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/4f38b74a1f168848761bdded762bff51cf6bf0d2/workflows/python/src/banking_workflows/account_transfer_workflow_scenarios.py) (plus [`account_transfer_workflow.py`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/f047b083a6df53fa7d243a08915a73e9ae3f7e25/workflows/python/src/banking_workflows/account_transfer_workflow.py) for Happy Path) |
| TypeScript | [`workflows/typescript/src/workflows.ts`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/typescript/src/workflows.ts) |
| Java | [`workflows/java/src/main/java/banking/AccountTransferWorkflow.java`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/java/src/main/java/banking/AccountTransferWorkflow.java) |
| .NET | [`workflows/dotnet/AccountTransferWorkflow.workflow.cs`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/dotnet/AccountTransferWorkflow.workflow.cs) |
| Ruby | [`workflows/ruby/lib/banking/account_transfer_workflow.rb`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/ruby/lib/banking/account_transfer_workflow.rb) |
| PHP | [`workflows/php/src/TransferWorkflow.php`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/php/src/TransferWorkflow.php) |
| Rust | [`workflows/rust/src/workflow.rs`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/rust/src/workflow.rs) |

**What you need to understand:**

- Each one reads the same way: validate, withdraw, wait for approval if the scenario needs it, deposit, notify. The retry policy, the 5-second timeout and the 30-second approval deadline match Go's.
- The scenario is the Workflow Type name. Go registers one function under all six names. Python uses `AccountTransferWorkflow` for Happy Path and a dynamic Workflow for the other five; TypeScript, Java, .NET and Ruby use a dynamic Workflow for all six. PHP and Rust have no dynamic Workflows, so each has a small type per name that calls the shared code.
- The approval wait is the idiom to compare: `AwaitWithTimeout` in Go, `wait_condition` with a timeout in Python, `condition` in TypeScript, `Workflow.await` in Java, `WaitConditionAsync` in .NET, `Workflow.timeout` around `wait_condition` in Ruby, `awaitWithTimeout` in PHP, and a `select!` over `wait_condition` and a timer in Rust.
- The bug beat depends on one rule that holds in all eight: an error that isn't a Temporal failure fails the Workflow Task, not the Workflow. In Go and Rust that error is a panic, and in PHP it's an `\Error`, because a PHP `\Exception` fails the Workflow. In the rest it's a plain exception.
- All eight encrypt to the same format, so the Python codec server decrypts any of them. PHP has no payload codec, so `EncryptingConverter` wraps the default converter instead.

**Docs:** [Temporal SDKs](https://docs.temporal.io/encyclopedia/temporal-sdks), [Worker Versioning](https://docs.temporal.io/production-deployment/worker-deployments/worker-versioning)

### What's demo-only

When someone asks what they'd change for their own system, these are the parts to leave out:

- **The bank is simulated.** [`workflows/go/transfer/activities.go` lines 19–27](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/activities.go#L19-L27): each Activity sleeps and fails while the attempt number is below 5, if the Workflow Type names that failure. Real Activities call the bank's APIs, and the failures come from the bank.
- **The scenario is the Workflow Type name.** [`server/internal/httpapi/public.go` lines 65–74](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/httpapi/public.go#L65-L74) maps each scenario to a name, and the Workflow branches on it. A real system has one transfer Workflow.
- **The UI events.** [`workflows/go/transfer/backend.go` lines 57–86](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/workflows/go/transfer/backend.go#L57-L86): Activities post their progress to the server's internal port (8001), by Workflow ID, so the screen can animate. The pending-approval list in **Bank operations** is kept the same way.
- **The browser sessions.** [`server/internal/session/store.go`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/93ced2dc7c88108e8165316e54c5270434e4e0c3/server/internal/session/store.go): the server keeps each browser's scenario and transfers in memory, so presenters sharing a deployment don't collide, and forgets them after 30 idle minutes. A real app has its own users and stores transfers in a database.
- **The limits.** The rate limits and the cap of three transfers in progress per browser protect a shared deployment's Temporal usage; the README's [Limits for public traffic](README.md#limits-for-public-traffic) lists them. A real bank sets its own.
- **The progress sleeps.** `updateProgress` sleeps between steps so the audience can follow along. They're durable timers, and a real transfer wouldn't have them.
- **The encryption key.** [`workflows/go/transfer/codec.go` lines 17–24](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/123994f51ad31b37844a4a903036ff8a16181348/workflows/go/transfer/codec.go#L17-L24).

## Reset and tear down

- **Between transfers:** press **New transfer** on the phone. A **Bug in Workflow** transfer you don't fix shows it once its 5-minute execution timeout passes; to move on sooner, reload the page.
- **Between scenarios:** picking a scenario in **Demo settings** clears your browser's transfers and pending approvals from the server's memory. Workflows that are still running keep running, and still count toward your three transfers in progress.
- **Close what's still open:** a **Bug in Workflow** transfer stays **Running** until the fix is deployed, you terminate it, or its 5-minute execution timeout closes it as **Timed Out**. Locally, `make reset` terminates every running transfer and restarts the server, which forgets every browser's demo and every transfer in progress; reload the page and it starts on **Happy Path**. Otherwise terminate it from its page in the Temporal UI. A **Human-in-the-Loop** transfer ends on its own after 30 seconds.
- **To stop:** run `make down`. It removes the containers, including the dev server, which keeps its data in memory, so nothing carries over to the next start. With `scripts/start.sh`, press `Ctrl-C` in its terminal instead.

## When something goes wrong

| What you see | Likely cause | Fix |
|---|---|---|
| The phone stays on "Processing transfer…" and **Behind the scenes** stays empty | The Worker isn't running, or it polls a different Task Queue from the one the server starts on | Check the Worker's logs. Both read `TEMPORAL_TASK_QUEUE` and default to `MoneyTransfer` |
| **Temporal UI** or **Open execution** on tmprl-demo.cloud asks for Temporal Cloud access | The shared deployment's public read-only Temporal UI is turned off (`publicUI: false`) | Sign in to Temporal Cloud if you have Namespace access, or launch a crashable environment for a self-contained Temporal UI |
| An **Advanced Visibility** transfer stalls before **Validate Transfer** | The `Step` Search Attribute doesn't exist on the Namespace | Locally, `make down` and `make demo WORKER=go` again; the dev server registers it at start. On Cloud, add it to the Namespace |
| After **Human-in-the-Loop**, the phone shows **Transfer not approved** and **Await approval** is red | Nobody approved within 30 seconds, or someone pressed **Deny**; the Workflow fails with `ApprovalTimeout` | Expected in this code. Press **New transfer**, and approve faster next time |
| The phone shows **Transfer timed out** | The Workflow's 5-minute execution timeout closed it: a **Bug in Workflow** transfer that wasn't fixed in time, or no Worker picked the transfer up | Press **New transfer**. If no step had started, check the Worker as in the first row |
| **Approve** does nothing, or the card is already gone | The 30 seconds had passed, or someone pressed **Deny** | Send a new transfer |
| The **Bug in Workflow** transfer doesn't resume after the fix | The Worker is still running the old code | With Docker, rebuild it: `make worker WORKER=go` (or `make worker` for the default Python Worker). Otherwise restart the Worker process |
| The header shows a scenario, but transfers run as **Happy Path** | The server forgot your browser's demo: 30 minutes passed without a request from it, or the server restarted after a deploy or `make reset` | Reload the page, and pick the scenario again |
| **Confirm transfer** shows **Transfer not sent** | A traffic limit on the server; the banner says which. Usually it's three transfers in progress: a denied **Human-in-the-Loop** transfer counts until its 30-second approval window closes, and a **Bug in Workflow** transfer for up to 5 minutes | Wait, or open a private window. Locally, `make reset` clears it. See [On tmprl-demo.cloud](#on-tmprl-democloud) |
| Payloads stay `binary/encrypted` after setting the codec endpoint | The codec server isn't running, or the browser blocked it | Start with `make demo WORKER=go ENCRYPT=1`, which runs it on port 8081, give it a few seconds, and check the browser console |

## Keeping this runbook current

The code links point at a fixed commit. When a linked file changes, update its link, line numbers, and snippet together. Before an event, list the linked files that have changed:

```sh
grep -oE 'blob/[0-9a-f]{40}/[^#)]+' RUNBOOK.md | sort -u | while IFS=/ read -r _ sha file; do
  git diff --quiet "$sha" HEAD -- "$file" || echo "changed since ${sha:0:7}: $file"
done
```
