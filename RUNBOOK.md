# Runbook: Banking money transfer demo

This runbook is for presenting the demo. The [README](README.md) explains what it is and how it's built.

## What it shows

A customer sends money between accounts in a phone banking app, and a Temporal Workflow moves it: validate, withdraw, deposit, notify. Each scenario breaks the transfer a different way, and the Workflow handles it without the app or a person stepping in.

The demo makes five problems visible:

- **A bank API goes down partway through a transfer.** The withdrawal call fails four times and then recovers. The Workflow retries it on a backoff and the transfer finishes. Walkthrough section 2 shows it.
- **The money left one account and can't reach the other.** The deposit is rejected for good, so the Workflow reverses the withdrawal. Section 3 shows it.
- **Some transfers need a person to approve them before the money moves.** A transfer over $1,000 waits for a bank employee's approval, with a 30-second deadline. Section 4 shows it.
- **A bug in the transfer code.** The transfer pauses where the bug is instead of failing, and finishes once the fix is deployed. Section 5 shows it, with a **Deploy code fix** button.
- **The server running the transfer code crashes.** The transfer waits, and carries on from its last finished step when a Worker comes back. Section 8 shows it, in a crashable environment or locally.

## Before you start

- Install Docker with Compose, and `make`. The Temporal dev server and every service run in containers. To run without Docker, `scripts/start.sh` runs everything as local processes instead; it needs the [Temporal CLI](https://docs.temporal.io/cli), [Go](https://go.dev/dl/), [uv](https://docs.astral.sh/uv/) and [Node.js](https://nodejs.org/), and serves the app at http://localhost:5173.
- Clone the repo. The first start builds the containers.
- Locally, the demo uses ports 7233 and 8233 (Temporal), 8000 (the app and its API), plus 8081 with `ENCRYPT=1`.
- To run against Temporal Cloud instead of the local dev server:
  1. Copy `cloud.env.example` to `cloud.env` and set `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, and either `TEMPORAL_API_KEY` or `TEMPORAL_CERT_PATH` and `TEMPORAL_KEY_PATH`.
  2. Add the Search Attribute `Step` (Keyword) to the Namespace. Every transfer except **Bug in Workflow** sets it, and stalls without it. The local dev server registers it at start; a Cloud Namespace doesn't have it until you add it.
  3. Start with `make demo CLOUD_ENV=cloud.env`.

### On tmprl-demo.cloud

The catalog runs this demo at https://banking-app.tmprl-demo.cloud on a Temporal Cloud Namespace, with the Go Worker on the default `MoneyTransfer` Task Queue.

Each browser gets its own demo. Your scenario, transfers and **Bank operations** approvals are yours alone, and a new browser starts on **Happy Path**. Tabs and windows in one browser profile share a demo; a private window or another browser starts a new one. Other presenters can still see your transfers in the Temporal UI, because everyone shares the Namespace.

Your demo lives in the server's memory. After 30 minutes without a request from your browser, or when the server restarts after a deploy, it's gone: the header still shows the last scenario, but the next transfer runs as **Happy Path**. Reload the page and pick the scenario again.

The public demo has limits that a presenter can reach:

- **Three transfers in progress per browser.** A fourth shows a yellow **Transfer not sent** banner on the review screen, "You already have 3 transfers in progress; wait for one to finish", and no Workflow starts. A transfer counts until its Workflow is over. A denied **Human-in-the-Loop** transfer frees its place at once. A **Bug in Workflow** transfer counts until the fix lets it finish or its 5-minute execution timeout closes it; terminating it in the Temporal UI doesn't free its place sooner. Before an audience, don't leave three **Bug in Workflow** transfers behind; if you have, open a private window, which the demo treats as a new browser.
- **Five transfers in quick succession, then one a second.** Faster than that, the banner reads "Too many transfers at once". Wait a second and press **Confirm transfer** again.
- **An amount from $0.01 to $1,000,000.** Outside that, the banner gives the range.
- **300 transfers in progress across everyone.** Past it, the banner reads "The demo is busy with other people's transfers; try again shortly".

The banner keeps you on the review screen with your accounts and amount, so you can confirm again once the reason has passed.

To crash the Worker (section 8 of the walkthrough), press **Create crashable environment** on the demo's catalog page, wait for **Running**, and press **Open environment**. It's your own copy of the app with its own Worker and its own Temporal dev server, so **Temporal UI** there opens that environment's Temporal UI, not the shared Namespace. It deletes itself after an hour unless you press **Extend +1h**.

Turning on encryption (section 7) needs a local run. **Deploy code fix** (section 5) works wherever the Worker has it: the Java, Go, TypeScript, Python, .NET, Ruby, PHP and Rust Workers. tmprl-demo.cloud runs the Go Worker, so it has it once the catalog deploys this version.

## Start it

From the repository root:

```bash
make demo             # local dev server
make demo ENCRYPT=1   # local, with payload encryption and a codec server
```

`make demo` returns once every service is up and prints the URLs. Stop everything with `make down`.

Open http://localhost:8000. A healthy start shows the **Customer app** tab with a phone on **My Accounts** and a total balance of $180,000.00, **Scenario: Happy Path** and **Temporal UI** buttons in the top-right corner, a **Behind the scenes** panel that reads "Start a transfer to see what happens behind the scenes", and the **Workflow code** panel. The Temporal UI is at http://localhost:8233.

**Temporal UI** in the top-right corner opens the Namespace in the Temporal UI. After you confirm a transfer, **Open execution** at the bottom of **Behind the scenes** opens that transfer's execution.

To give a panel more room on screen, drag the divider between two panels. Double-click a divider to reset it. To put a panel away, press the button in its top-right corner; it folds to a narrow strip you can click to bring it back. The browser remembers the widths and folded panels.

## The walkthrough

Every section starts the same way: pick the scenario, then send a transfer.

1. Click the **Scenario:** button in the top-right corner (**Demo settings**) and click a scenario under **Choose a scenario**. The settings close and the phone goes back to **My Accounts**.
2. On the phone, press **Send money**. The form is filled in for the scenario. Change it if you like: pick a **From** and a **To** account, type an amount or press **$100**, **$250**, **$500** or **$1,500**, and press **Review transfer**. Any transfer over $1,000 waits for approval, whatever the scenario.
3. Press **Confirm transfer**. The phone switches to **Transfer Status**.
4. When it finishes, press **New transfer** to go back to the accounts.

To show the Workflow in another SDK language, pick it in the tabs under **Workflow code**. The tabs only change what the panel shows. To run a different Worker, start the demo with `make demo WORKER=<language>`; every section works the same way on all eight.

The balances on screen are mock data and don't change after a transfer.

Leave **Presentation** on **Detailed** (the default) to see each step's result and error messages in **Behind the scenes**. **Simple** shows only the step's service and its attempt count.

**Behind the scenes** colours each step by its state: cyan while it runs, pink while it waits to retry, yellow while it waits on a person, green when it finishes and red when it fails. The legend at the bottom of the panel spells this out.

### 1. A transfer, step by step (Happy Path)

1. Pick **Happy Path** and send a transfer.
2. **Behind the scenes** lights up **Validate transfer**, **Withdraw funds**, **Deposit funds** and **Send notification** in turn, and the lines for the running step highlight in **Workflow code**. The phone ends on **Transfer complete**. It takes about ten seconds.
3. Say: "The app started one Workflow. Each of these boxes is an Activity, a call to a bank service. Temporal records each step as it finishes, so if anything crashed now, the transfer would pick up after the last finished step instead of starting over."
4. For proof, click **Open execution** and show the Event History: one scheduled, started and completed set per Activity.

The **Workflow code** panel shows the Worker's real Workflow file line for line, without the package line, imports and doc comments. The settings, the Signal handlers and the helpers are folded; click ▸ to open them. [Show it in code](#show-it-in-code) links to the files, with line numbers.

### 2. The bank API goes down, and the transfer still finishes (API Downtime)

1. Pick **API Downtime** and send a transfer.
2. **Withdraw funds** turns pink with "Withdraw API unavailable" between attempts, and its label counts up **· attempt 2**, **3**, **4**, with a longer pause each time. The fifth attempt succeeds, and the transfer finishes.
3. The phone only says "Processing transfer…". The customer never sees the outage.
4. Say: "The withdrawal service was down for a few seconds. Nobody wrote retry code for that. The Activity has a retry policy, and Temporal retried it with backoff until the service came back."
5. While it retries, the Retry Policy comment line at the top of the code panel lights pink and the panel scrolls to it. Say: "We didn't set a Retry Policy, so this Activity uses Temporal's default: the first retry after 1 second, each wait twice the last, up to 100 seconds, with no maximum attempts. Set a Retry Policy in the Activity Options to change any of that, for every Activity or just this one."
6. For proof, open the execution while it's retrying: the pending Activity shows its attempt count and last failure. The Event History doesn't get an event per failed attempt; it records the Activity once, when it finishes.

Two things decide how many attempts you see. The Retry Policy decides when Temporal retries, and it has no attempt limit. The outage decides when a retry gets through: the fake bank fails the first 4 withdraw attempts (`apiDowntimeAttempts` in `server/internal/httpapi/bank.go`), so the 5th succeeds.

### 3. The deposit is rejected, and the money goes back (Invalid Account)

1. Pick **Invalid Account** and send a transfer to any account.
2. **Validate transfer** and **Withdraw funds** succeed. **Deposit funds** fails on its first attempt with "Account is invalid", and a **Compensation (saga)** list appears with **Undo withdrawal**. The phone ends on **Transfer reversed**: "Funds have been returned to your account."
3. Say: "This time retrying can't help: the account doesn't exist. The Activity marks the error as not retryable, so Temporal stops right away, and the Workflow runs the step that puts the money back."
4. For proof, open the execution. It ends **Failed** with type `DepositFailed`, and the history shows the undo-withdrawal Activity (`undo_withdraw` on the default Python Worker) completing before the failure.

This scenario fails every transfer, whichever accounts you pick. The **Invalid Test Account** in the **To** list doesn't change anything.

### 4. A bank employee approves the transfer (Human-in-the-Loop)

1. Pick **Human-in-the-Loop** and send a transfer. Keep the amount over $1,000; the form fills in $1,500. A smaller transfer skips approval.
2. After **Validate transfer**, before any money moves, the phone shows **Awaiting approval** and **Behind the scenes** shows **Await approval** in yellow, under a **Waiting for approval** banner.
3. Switch to the **Bank operations** tab. The transfer appears as a card marked **Waiting for approval** within a couple of seconds. Press **Approve** within 30 seconds.
4. Switch back to **Customer app**. The deposit and notification run, and the phone ends on **Transfer complete**.

   To stay on **Customer app**, press **Approve**, next to **Deny**, in the **Waiting for approval** banner in **Behind the scenes** instead of steps 3 and 4. It sends the same Signal.
5. Say: "The Workflow has been waiting for a Signal from the bank's back office. It isn't holding a thread or polling a database. When the employee approves, Temporal delivers the Signal and the transfer carries on. It can wait like that for 30 seconds or 30 days."
6. For proof, open the execution and find the `WorkflowExecutionSignaled` event for `approveTransfer`.

Don't use this section to show compensation. If no one approves in 30 seconds, the Workflow fails with `ApprovalTimeout` and no money moves. **Await approval** turns red and the phone shows **Transfer not approved**. **Deny** sends the `denyTransfer` Signal, and the Workflow fails at once with `ApprovalDenied`. Approval comes before the withdrawal, so either way no money moved and there's nothing to reverse. Use the Invalid Account section for compensation.

### 5. A bug pauses the transfer until you deploy a fix (Bug in Workflow)

1. Pick **Bug in Workflow** and send a transfer.
2. **Withdraw funds** completes, and then nothing else happens. The phone stays on "Processing transfer…". **Behind the scenes** shows **Transfer stuck on a bug**.
3. Open the execution in the Temporal UI. It's **Running**, and the history shows `WorkflowTaskFailed` with "Simulated bug - fix me!". Temporal retries the Workflow Task with growing waits; the retries aren't added to the history. You have 5 minutes from **Confirm transfer** to deploy the fix: the app starts every Workflow with a 5-minute execution timeout, after which the transfer closes as **Timed Out**.
4. Say: "That's a bug in our Workflow code, not an outage. Temporal doesn't fail the transfer or lose the withdrawal. The transfer's state lives in Temporal, not in the Worker, so it waits here until a Worker with working code picks it up."
5. Press **Deploy code fix**. The **Workers on Task Queue** card appears: **Worker v1 (bug)**, which was polling your own Task Queue, `MoneyTransfer-bug-<your session tag>`, shows **Stopped**, and **Worker v2 (fixed)** shows **Polling** on the same queue. The card shows only this transfer's Workers. The code panel strikes through the lines the fix removes.
6. At Temporal's next retry of the Workflow Task, Worker v2 replays the history (validate, withdraw) and carries on: deposit, then notification. Early on the retries come every few seconds; after a minute or two the wait can reach about a minute. The phone ends on **Transfer complete**.
7. Say: "We deployed new code in a new Worker. It had never seen this transfer, but it picked it up after the withdrawal, from the history in Temporal, and didn't withdraw twice."

**Deploy code fix** changes only your own browser's Worker: each browser's Bug in Workflow transfers run on that browser's own Task Queue, so other presenters on the same deployment keep their bug until they deploy. Your next Bug in Workflow transfer starts on Worker v1 again. A server setting caps how many browsers run this scenario at once (`BANKING_MAX_BUG_WORKERS`, default 10); past it, the review screen shows "Bug in Workflow is busy with other presenters' demos; try again shortly".

How it works: the Worker process asks the server every 2 seconds which browsers' queues to run, and with which version (v1 has the bug, v2 has the fix). It runs one small Worker per queue, stops the old one before it starts the new one, and reports each start and stop for the **Workers** card. No Workflow code reads this state. In Java, see `BugWorkerManager.java`, `AccountTransferWorkflowRecoverableFailureImpl.java` (v1) and `AccountTransferWorkflowRecoverableFailureFixedImpl.java` (v2). In Go, see `workflows/go/transfer/bugworkers.go` and `bugworkflow.go`, which holds both versions. In TypeScript, see `workflows/typescript/src/bugWorkers.ts` and `bugWorkflow.ts`, which holds both versions; `bugWorkflowV1.ts` and `bugWorkflowV2.ts` register each one under the same Workflow Type. In Python, see `workflows/python/src/banking_workflows/bug_workers.py` and `bug_workflow.py`, which holds both versions as two classes registered under the same Workflow Type name. In .NET, see `workflows/dotnet/BugWorkerManager.cs` and `BugWorkflow.workflow.cs`, which holds both versions as two classes with the same Workflow Type. In Ruby, see `workflows/ruby/lib/banking/bug_worker_manager.rb` and `bug_workflow.rb`, which holds both versions as two classes with the same `workflow_name`. In PHP, RoadRunner fixes its Task Queues when it starts, so `workflows/php/bug_workers.php` runs as a RoadRunner service and `src/BugWorkerManager.php` starts one more RoadRunner process per queue through `src/RoadRunnerLauncher.php`. `src/BugWorkflow.php` holds both versions as two classes with the same Workflow Type. In Rust, see `workflows/rust/src/bug_workers.rs` and `bug_workflow.rs`, which holds both versions as two structs whose `#[run]` methods have the same Workflow Type name.

**To fix the code by hand instead** (locally): set `SIMULATE_BUG` to `false` in `workflows/java/src/main/java/banking/AccountTransferWorkflowRecoverableFailureImpl.java`, then run `make worker WORKER=java` from the repository root. In Go, set `simulateBug` to `false` in `workflows/go/transfer/bugworkflow.go` and run `make worker WORKER=go`. In TypeScript, set `simulateBug` to `false` in `workflows/typescript/src/bugWorkflow.ts` and run `make worker WORKER=typescript`. In Python, set `SIMULATE_BUG` to `False` in `workflows/python/src/banking_workflows/bug_workflow.py` and run `make worker WORKER=python`. In .NET, set `SimulateBug` to `false` in `workflows/dotnet/BugWorkflow.workflow.cs` and run `make worker WORKER=dotnet`. In Ruby, set `SIMULATE_BUG` to `false` in `workflows/ruby/lib/banking/bug_workflow.rb` and run `make worker WORKER=ruby`. In PHP, set `SIMULATE_BUG` to `false` in `workflows/php/src/BugWorkflow.php` and run `make worker WORKER=php`. In Rust, set `SIMULATE_BUG` to `false` in `workflows/rust/src/bug_workflow.rs` and run `make worker WORKER=rust`. If you started with `make ide`, restart the Worker in your IDE instead; see [Walk through the code in your IDE](README.md#walk-through-the-code-in-your-ide). The restarted Worker process starts v1, now without the bug, on your queue, and the transfer carries on at the next retry. Undo the edit afterwards with `git checkout` on that file.

The fix only removes code that runs after the last step the transfer completed, so the history replays the same on the new code. A fix that changed earlier steps would need [versioning](https://docs.temporal.io/workflow-definition#workflow-versioning).

### 6. Find transfers by step (Advanced Visibility, optional)

1. Pick **Advanced Visibility** and send a transfer. It runs like **Happy Path**.
2. In the Temporal UI's Workflows list, filter with `Step="Deposit"` while a transfer is depositing, or `Step="Send notification"` after it finishes. Locally you can also run `temporal workflow list --query 'Step="Send notification"'`.
3. Say: "The Workflow tags itself with the step it's on, so operations can find every transfer stuck at the deposit with one search, without a separate status table."

The `Step` Search Attribute has to exist on the Namespace. If it doesn't, every transfer except **Bug in Workflow** stalls, not only this one; see [When something goes wrong](#when-something-goes-wrong).

### 7. Keep the payloads encrypted (optional, local)

1. Start with `make demo ENCRYPT=1` and send any transfer. The codec server takes a few seconds longer than the rest to answer.
2. In the Temporal UI, open the execution. The Activity inputs and results show encoding `binary/encrypted` instead of account numbers and amounts. The Workflow's own start input is still readable, because the server starts the Workflow without the codec; see [the encryption entry](#encrypt-payloads-before-they-leave-the-worker).
3. On **Workflows**, select **Configure Codec Server** in the top-right corner and set the endpoint to `http://localhost:8081`. The payloads now show in clear text.
4. Say: "The Worker encrypts everything before it leaves the process. Temporal stores and shows ciphertext. Your browser decrypts it through a codec server you run, so the plaintext never goes through Temporal."

### 8. Crash the Worker mid-transfer (crashable environment, or local)

On tmprl-demo.cloud, run this in a crashable environment; see [On tmprl-demo.cloud](#on-tmprl-democloud). Keep its catalog page open next to the app. Locally, keep a terminal open at the repository root.

1. Pick **Happy Path** and send a transfer. Any scenario works; Happy Path is the clearest.
2. As soon as **Validate transfer** turns green, take the Worker away:
   - In a crashable environment, press **Scale down workers**. The catalog shows **Workers scaled to zero**.
   - Locally, run `docker compose kill worker-python`, or `worker-<language>` if you started another Worker.
3. The steps that finished stay green, the next step waits, and the badge at the top of **Behind the scenes** still reads **Running**. The phone stays on "Processing transfer…", and the app keeps answering. If you took the Worker away while a step was cyan, that step stays cyan.
4. Say: "The process running the transfer code is gone. The transfer hasn't failed, and nothing is retrying in a loop. Temporal knows which steps are done and is holding the next one until a Worker asks for it."
5. Bring the Worker back: press **Scale up workers**, or run `docker compose start worker-python` (or `worker-<language>`). Within a few seconds the next step runs and the transfer finishes. A step that was cyan runs again, because its attempt on the old Worker never reported back. Locally, a transfer finished after 15 seconds without a Worker.
6. Say: "A new Worker picked up where the old one stopped. Nobody restarted the transfer, and the withdrawal didn't run twice."
7. For proof, open the execution: one scheduled, started and completed set per step, with no failure.

**Crash workers** deletes the Worker the way a crash would, and Kubernetes starts a new one straight away. The pause is shorter than a scale-down, so the steps hardly stop.

To show that the app doesn't need a Worker, use **Human-in-the-Loop**: take the Worker away once the phone shows **Awaiting approval**, press **Approve**, then bring the Worker back within 30 seconds. The Signal waits in Temporal, and the transfer finishes when the Worker returns.

## Show it in code

Links to a path open the file as it is in this repository; links to github.com point at a fixed commit. Open a file locally with `code -g <path>:<line>`.

The entries show the Python Worker. `AccountTransferWorkflow`, in `account_transfer_workflow.py`, runs five scenarios: the same code for each, and the fake bank decides whether a step fails. **Bug in Workflow** runs its own Workflow, in `bug_workflow.py`.

### Retry a flaky bank API without writing retry code

**When to use it:** after the API Downtime or the crash section, or when someone asks what it took to survive the outage.

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 15–22](workflows/python/src/banking_workflows/account_transfer_workflow.py#L15-L22) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:15`), the timeout, and [lines 85–86](workflows/python/src/banking_workflows/account_transfer_workflow.py#L85-L86), the `execute_activity` helper that both Workflows use to run every Activity, and [lines 51–53](workflows/python/src/banking_workflows/account_transfer_workflow.py#L51-L53), the withdrawal that uses it, and the bank call's error handling in [`activities.py` lines 142–154](workflows/python/src/banking_workflows/activities.py#L142-L154) and [`bank.py` lines 31–34](workflows/python/src/banking_workflows/bank.py#L31-L34)

```python
# This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
```

```python
START_TO_CLOSE = timedelta(seconds=5)
```

```python
def execute_activity(activity, *args):
    return workflow.execute_activity_method(activity, args=args, start_to_close_timeout=START_TO_CLOSE)
```

```python
# Withdraw
set_step("Withdraw")
withdrawal = await execute_activity(TransferActivities.withdraw, BankRequest.withdrawal(input, idempotency_key))
```

**What you need to understand:**

- With Temporal's default Retry Policy, the first retry waits 1 second, and each wait doubles, up to 100 seconds. In API Downtime the bank answers 503 four times, so the waits are 1, 2, 4 and 8 seconds before the fifth attempt succeeds.
- The default has no attempt limit, so the Activity retries until it succeeds. The 5-second `start_to_close_timeout` limits one attempt, not the total. To cap the total time, add a `schedule_to_close_timeout`; to cap the count, pass a `RetryPolicy` with `maximum_attempts`.
- The Activity decides which bank errors are worth retrying: a 5xx, a 408, a 429, a timeout or a reply without a confirmation ID raises a retryable `ApplicationError`; anything else is the next entry.
- The same settings explain the crash section. An attempt that was running on a crashed Worker times out after 5 seconds and runs again on the next Worker. With no total cap, the transfer waits as long as the Worker is gone.
- Temporal schedules each retry on the server. The Worker holds nothing while it waits, and a Worker restart in the middle doesn't reset the count.
- The Workflow makes an idempotency key with `workflow.uuid4()` and passes it to `withdraw` and `deposit`. `workflow.uuid4()` returns the same value when the Workflow replays. The fake bank gives a retried call with the same key the same confirmation ID, as a real bank API would.

**What the customer doesn't write:** a retry loop, a backoff timer, a queue to park failed calls on, or a job to pick them back up.

**Docs:** [Retry Policies](https://docs.temporal.io/encyclopedia/retry-policies), [Python: Activity timeouts and retries](https://docs.temporal.io/develop/python/activities/timeouts)

### Stop retrying when retrying can't help

**When to use it:** during the Invalid Account section, or when someone asks how Temporal knows not to retry forever.

**Where it is:** [`workflows/python/src/banking_workflows/activities.py` lines 142–154](workflows/python/src/banking_workflows/activities.py#L142-L154) (`code -g workflows/python/src/banking_workflows/activities.py:142`)

```python
if not err.retryable:
    await self.backend.emit(id, step, "failed", error=err.message)
    return ApplicationError(err.message, type="BankRejected", non_retryable=True)
await self.backend.emit(
    id, step, "retrying",
    attempt=attempt, max_attempts=EVENT_MAX_ATTEMPTS, error=err.message,
)
return ApplicationError(err.message, type="BankUnavailable")
```

**What you need to understand:**

- In the Invalid Account scenario the bank answers the deposit with 422, "Account is invalid". A 4xx will fail again, so the Activity raises `ApplicationError` with `non_retryable=True`, which tells Temporal to fail the Activity on this attempt, whatever the Retry Policy says. The deposit runs once.
- Any other exception from an Activity is retryable by default; that's why the withdrawal in API Downtime retried.
- The error `type` lets you choose in one place instead: list `"BankRejected"` in a Retry Policy's `non_retryable_error_types`, and the Activity can raise a plain retryable error.

**Docs:** [Failures: Application Failure](https://docs.temporal.io/references/failures#application-failure), [Python error handling](https://docs.temporal.io/develop/python/best-practices/error-handling)

### Put the money back when the deposit fails

**When to use it:** right after the previous entry, or when someone asks what happens to money that has already left.

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 55–63](workflows/python/src/banking_workflows/account_transfer_workflow.py#L55-L63) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:55`)

```python
# Deposit, and undo the withdrawal if it fails for good
set_step("Deposit")
try:
    deposit = await execute_activity(TransferActivities.deposit, BankRequest.deposit(input, idempotency_key))
except ActivityError as err:
    if is_cancelled_exception(err):
        raise
    await execute_activity(TransferActivities.undo_withdraw, withdrawal)
    raise ApplicationError(reason(err), type="DepositFailed", non_retryable=True)
```

**What you need to understand:**

- This is the saga pattern in its plainest form: a `try` around the step that can fail, and the step that undoes the earlier one in the `except`.
- The deposit only fails into the `except` once its retries are over. A transient deposit outage would retry like the withdrawal in API Downtime and never reach this code. A cancelled transfer is raised again instead of undone.
- `undo_withdraw` is given the withdrawal's confirmation, so the bank knows which withdrawal to reverse. It has the same unlimited default retries, so the refund keeps trying until the bank accepts it. Temporal keeps the Workflow's place through Worker restarts while it does.
- Raising `ApplicationError` afterwards fails the Workflow with type `DepositFailed`, so the failed transfer is easy to find. Raising a plain Python exception here would pause the Workflow instead; see the bug entry below.
- Only the deposit is covered. The approval in Human-in-the-Loop comes before the withdrawal, so a timeout or a denial has no money to return. A transfer with more steps would keep a list of undo steps and run it in reverse.

**Docs:** [Saga pattern](https://docs.temporal.io/design-patterns/saga-pattern)

### Wait for a person's approval, with a deadline

**When to use it:** during the Human-in-the-Loop section, or when someone asks how the Workflow waits for the back office.

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 38–49](workflows/python/src/banking_workflows/account_transfer_workflow.py#L38-L49) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:38`) and the Signal handlers at [lines 76–82](workflows/python/src/banking_workflows/account_transfer_workflow.py#L76-L82). **Approve** sends the Signal from the Go server, in [`server/internal/httpapi/approvals.go` lines 58–73](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/732e40ddc86f1643882d5a90b0da6404625cf9d2/server/internal/httpapi/approvals.go#L58-L73) (`code -g server/internal/httpapi/approvals.go:58`), through [`server/internal/temporal/client.go` lines 46–49](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/80b5da138e759d5cc4ebdebf7960ca5ac8202b75/server/internal/temporal/client.go#L46-L49).

```python
if input.amount > APPROVAL_LIMIT:
    set_step("Approval")
    await execute_activity(TransferActivities.register_approval, input)
    try:
        await workflow.wait_condition(lambda: self.decided, timeout=timedelta(seconds=APPROVAL_SECONDS))
    except TimeoutError:
        await execute_activity(TransferActivities.remove_approval)
        message = f"Approval not received within {APPROVAL_SECONDS} seconds"
        raise ApplicationError(message, type="ApprovalTimeout", non_retryable=True)
    if not self.approved:
        raise ApplicationError("Transfer denied by a bank employee", type="ApprovalDenied", non_retryable=True)
```

```python
@workflow.signal(name="approveTransfer")
def approve_transfer(self) -> None:
    self.decided, self.approved = True, True

@workflow.signal(name="denyTransfer")
def deny_transfer(self) -> None:
    self.decided, self.approved = True, False
```

```go
if err := s.Temporal.SignalWorkflow(r.Context(), t.WorkflowID, approveSignal); err != nil {
```

```go
return c.c.SignalWorkflow(ctx, workflowID, "", signalName, nil)
```

**What you need to understand:**

- Only a transfer over 1,000 waits. `wait_condition` blocks until a decision arrives or 30 seconds pass. Temporal keeps the wait and the timer durable, so a Worker restart during the wait doesn't lose either.
- The `approveTransfer` and `denyTransfer` Signals record the decision. The server sends them by Workflow ID, with the Go SDK's client; they don't need anything from the Worker, so they work while the Worker is down (see the crash section).
- A denial fails the transfer at once with `ApprovalDenied`. On timeout, `wait_condition` raises `TimeoutError`, and the Workflow removes the pending card and fails with `ApprovalTimeout`. Both happen before the withdrawal, so no money has moved.
- In production the deadline would be hours or days, not 30 seconds. The wait costs the same either way.

**Docs:** [Approval pattern](https://docs.temporal.io/design-patterns/approval), [Python: Signals](https://docs.temporal.io/develop/python/message-passing)

### A bug pauses the Workflow instead of failing it

**When to use it:** during the Bug in Workflow section, or when someone asks what happens to in-flight transfers when the code is wrong.

**Where it is:** [`workflows/python/src/banking_workflows/bug_workflow.py` lines 35–38](workflows/python/src/banking_workflows/bug_workflow.py#L35-L38) (`code -g workflows/python/src/banking_workflows/bug_workflow.py:35`), in version 1 of the Bug in Workflow code. Version 2, `AccountTransferWorkflowRecoverableFailureFixed` in the same file, is the same code without these lines.

```python
# A plain Python exception fails the Workflow Task, not the Workflow, so
# the transfer stays Running and Temporal retries the task until the code is fixed.
if SIMULATE_BUG:
    raise RuntimeError("Simulated bug - fix me!")
```

**What you need to understand:**

- In the Python SDK, an exception from Workflow code that isn't a Temporal failure, such as this `RuntimeError`, fails the Workflow Task, not the Workflow. The Workflow stays **Running**, and Temporal retries the task.
- On each retry, the Worker replays the history and reaches the same line. Once a Worker runs code without the bug, replay passes that point and the Workflow schedules the deposit. Completed Activities aren't run again, so the withdrawal happens once. **Deploy code fix** starts a Worker with version 2 on your queue; both versions register under the Workflow Type name `AccountTransferWorkflowRecoverableFailure`, each on its own Worker.
- `ApplicationError`, which the other scenarios raise, does fail the Workflow. That's the choice between "this transfer is finished, and failed" and "this is our bug; hold it until we fix it".
- A fix that changes steps the Workflow has already passed can fail replay with a non-determinism error. This fix only removes code after the last recorded step.

**Docs:** [Python: Raise exceptions from Workflows](https://docs.temporal.io/develop/python/best-practices/error-handling#raise-exceptions-from-workflows), [Failures: Errors in Workflows](https://docs.temporal.io/references/failures#errors-in-workflows)

### Tag each transfer with the step it's on

**When to use it:** during the Advanced Visibility section, or when someone asks how operations would find stuck transfers.

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` line 20](workflows/python/src/banking_workflows/account_transfer_workflow.py#L20) and [lines 89–90](workflows/python/src/banking_workflows/account_transfer_workflow.py#L89-L90) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:89`); the attribute is created by the `temporal` service's `--search-attribute Step=Keyword` flag in [`docker-compose.yml` line 40](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/80b5da138e759d5cc4ebdebf7960ca5ac8202b75/docker-compose.yml#L40), or without Docker in [`scripts/start.sh` line 143](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/f56789c080051664509ba6ca924e4b90b1fc4cc9/scripts/start.sh#L143)

```python
STEP = SearchAttributeKey.for_keyword("Step")
```

```python
def set_step(step: str) -> None:
    workflow.upsert_search_attributes([STEP.value_set(step)])
```

**What you need to understand:**

- `Step` is a custom Search Attribute. The Workflow updates it before each step, in every scenario, and the Temporal UI, the CLI and the client's list API can filter on it.
- Each update is an event in the Workflow's history.
- The attribute has to be created on the Namespace first, with `temporal operator search-attribute create` locally or in Namespace settings on Temporal Cloud.

**Docs:** [Python: Upsert Search Attributes](https://docs.temporal.io/develop/python/platform/observability#upsert-search-attributes)

### Encrypt payloads before they leave the Worker

**When to use it:** during the encryption section, or when someone asks whether Temporal sees their customers' data.

**Where it is:** [`workflows/python/src/banking_workflows/worker.py` lines 42–49](workflows/python/src/banking_workflows/worker.py#L42-L49) (`code -g workflows/python/src/banking_workflows/worker.py:42`) and [`workflows/python/src/banking_workflows/codec.py` lines 29–39](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/4f38b74a1f168848761bdded762bff51cf6bf0d2/workflows/python/src/banking_workflows/codec.py#L29-L39)

```python
def build_data_converter() -> temporalio.converter.DataConverter:
    data_converter = temporalio.converter.default()
    if _env_enabled("BANKING_ENCRYPT"):
        from banking_workflows.codec import EncryptionCodec

        print("Encrypting payloads")
        data_converter = dataclasses.replace(data_converter, payload_codec=EncryptionCodec())
    return data_converter
```

```python
async def encode(self, payloads: Iterable[Payload]) -> List[Payload]:
    return [
        Payload(
            metadata={
                "encoding": b"binary/encrypted",
                "encryption-key-id": self.key_id.encode(),
            },
            data=self._encrypt(p.SerializeToString()),
        )
        for p in payloads
    ]
```

**What you need to understand:**

- A payload codec runs on every payload the Worker sends to Temporal and every one it receives. This one encrypts with AES-GCM and marks the payload `binary/encrypted`.
- The Workflow and Activity code don't change. Encryption is one option on the client's data converter.
- The server doesn't use the codec. It starts Workflows with the account numbers and amount as input, so those start inputs reach Temporal unencrypted. A production setup would give every client the same codec.
- The codec server (`codec_server.py`) runs the same codec over HTTP so the Temporal UI can decode in the browser.
- The key is hard-coded in the repo. Production keys come from a key management system, and the key ID in the metadata lets you rotate them.

**Docs:** [Codec Server](https://docs.temporal.io/codec-server), [Set your Codec Server endpoints with Web UI and CLI](https://docs.temporal.io/production-deployment/data-encryption#web-ui)

### Same Workflow, other SDKs

**When to use it:** when someone asks what this looks like in their language.

**Where it is:** one transfer Workflow file per SDK, and the tabs under **Workflow code** show each file, without the package line, imports and doc comments. The Bug in Workflow files are listed under the Bug in Workflow section.

| SDK | Workflow |
|---|---|
| Python | [`workflows/python/src/banking_workflows/account_transfer_workflow.py`](workflows/python/src/banking_workflows/account_transfer_workflow.py) |
| Go | [`workflows/go/transfer/workflow.go`](workflows/go/transfer/workflow.go) |
| TypeScript | [`workflows/typescript/src/workflows.ts`](workflows/typescript/src/workflows.ts) |
| Java | [`workflows/java/src/main/java/banking/AccountTransferWorkflowImpl.java`](workflows/java/src/main/java/banking/AccountTransferWorkflowImpl.java) |
| .NET | [`workflows/dotnet/AccountTransferWorkflow.workflow.cs`](workflows/dotnet/AccountTransferWorkflow.workflow.cs) |
| Ruby | [`workflows/ruby/lib/banking/account_transfer_workflow.rb`](workflows/ruby/lib/banking/account_transfer_workflow.rb) |
| PHP | [`workflows/php/src/AccountTransferWorkflow.php`](workflows/php/src/AccountTransferWorkflow.php) |
| Rust | [`workflows/rust/src/workflow.rs`](workflows/rust/src/workflow.rs) |

**What you need to understand:**

- Each one reads the same way: validate, wait for approval if the transfer needs it, withdraw, deposit, notify. The 5 second timeout and the 30 second approval deadline are the same in each.
- All eight have the same two Workflow Types: `AccountTransferWorkflow` for five scenarios, and `AccountTransferWorkflowRecoverableFailure` for Bug in Workflow, with v1 and v2 each on its own small Worker.
- The approval wait is the idiom to compare: `wait_condition` with a timeout in Python, `AwaitWithTimeout` in Go, `condition` in TypeScript, `Workflow.await` in Java, `WaitConditionAsync` in .NET, `Workflow.timeout` around `wait_condition` in Ruby, `awaitWithTimeout` in PHP, and a `select!` over `wait_condition` and a timer in Rust.
- The Bug in Workflow section depends on one rule that holds in all eight: an error that isn't a Temporal failure fails the Workflow Task, not the Workflow. In Go and Rust that error is a panic, and in PHP it's an `\Error`, because a PHP `\Exception` fails the Workflow. In the rest it's a plain exception.
- All eight encrypt to the same format, so the Python codec server decrypts any of them. PHP has no payload codec, so `EncryptingConverter` wraps the default converter instead.

**Docs:** [Temporal SDKs](https://docs.temporal.io/encyclopedia/temporal-sdks), [Worker Versioning](https://docs.temporal.io/production-deployment/worker-deployments/worker-versioning)

### What's demo-only

When someone asks what they'd change for their own system, these are the parts to leave out:

- **The bank is simulated.** [`server/internal/httpapi/bank.go`](server/internal/httpapi/bank.go): the app's server plays the bank. It fails a withdrawal with 503 on attempts 1 to 4 in API Downtime and a deposit with 422 in Invalid Account. The Activities call it over HTTP, in [`workflows/python/src/banking_workflows/bank.py`](workflows/python/src/banking_workflows/bank.py), as they would call a real bank's API.
- **The scenario picks the Workflow Type.** [`server/internal/httpapi/public.go` lines 65–78](server/internal/httpapi/public.go#L65-L78) maps each scenario to a Workflow Type. In every SDK, five scenarios run the same transfer Workflow and the fake bank makes the difference; Bug in Workflow has its own Workflow so the bug can be fixed during the demo. A real system has one transfer Workflow.
- **The UI events.** [`workflows/python/src/banking_workflows/backend.py`](workflows/python/src/banking_workflows/backend.py): Activities post their progress to the server's internal port, by Workflow ID, so the screen can animate. The pending-approval list in **Bank operations** is kept the same way.
- **The browser sessions.** [`server/internal/session/store.go`](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/732e40ddc86f1643882d5a90b0da6404625cf9d2/server/internal/session/store.go): the server keeps each browser's scenario and transfers in memory, so presenters sharing a deployment don't collide, and forgets them after 30 idle minutes. A real app has its own users and stores transfers in a database.
- **The limits.** The rate limits and the cap of three transfers in progress per browser protect a public demo's Temporal usage; the README's [Limits for public traffic](README.md#limits-for-public-traffic) lists them. A real bank sets its own.
- **The progress sleeps.** The Python Workflow has none. The validate and notification Activities each wait a second, so the audience can follow along, and a real transfer wouldn't.
- **The encryption key.** [`workflows/python/src/banking_workflows/codec.py` lines 16–18](https://github.com/temporal-sa/temporal-demo-banking-app-money-transfer/blob/4f38b74a1f168848761bdded762bff51cf6bf0d2/workflows/python/src/banking_workflows/codec.py#L16-L18).

## Reset and tear down

- **Between transfers:** press **New transfer** on the phone. A **Bug in Workflow** transfer you don't fix shows it once its 5-minute execution timeout passes; to move on sooner, reload the page.
- **Between scenarios:** picking a scenario in **Demo settings** clears your browser's transfers and pending approvals from the server's memory. Workflows that are still running keep running, and still count toward your three transfers in progress.
- **Close what's still open:** a **Bug in Workflow** transfer stays **Running** until the fix is deployed, you terminate it, or its 5-minute execution timeout closes it as **Timed Out**. Locally, `make reset` terminates every running transfer and restarts the server, which forgets every browser's demo and every transfer in progress; reload the page and it starts on **Happy Path**. Otherwise terminate it from its page in the Temporal UI. A **Human-in-the-Loop** transfer ends on its own after 30 seconds.
- **To stop:** run `make down`. It removes the containers, including the dev server, which keeps its data in memory, so nothing carries over to the next start. With `scripts/start.sh`, press `Ctrl-C` in its terminal instead.

## When something goes wrong

| What you see | Likely cause | Fix |
|---|---|---|
| The phone stays on "Processing transfer…" and **Behind the scenes** stays empty | The Worker isn't running, or it polls a different Task Queue from the one the server starts on | Check the Worker's logs. Both read `TEMPORAL_TASK_QUEUE` and default to `MoneyTransfer` |
| Every transfer except **Bug in Workflow** stalls before **Validate transfer** | The `Step` Search Attribute doesn't exist on the Namespace | Locally, `make down` and `make demo` again; the dev server registers it at start. On Cloud, add it to the Namespace |
| After **Human-in-the-Loop**, the phone shows **Transfer not approved** and **Await approval** is red | Nobody approved within 30 seconds, or someone pressed **Deny**; the Workflow fails with `ApprovalTimeout` | Expected in this code. Press **New transfer**, and approve faster next time |
| The phone shows **Transfer timed out** | The Workflow's 5-minute execution timeout closed it: a **Bug in Workflow** transfer that wasn't fixed in time, or no Worker picked the transfer up | Press **New transfer**. If no step had started, check the Worker as in the first row |
| **Approve** does nothing, or the card is already gone | The 30 seconds had passed, or someone pressed **Deny** | Send a new transfer |
| The **Bug in Workflow** transfer doesn't resume after the fix | The Worker is still running the old code | With Docker, rebuild it: `make worker`. Otherwise restart the Worker process |
| The header shows a scenario, but transfers run as **Happy Path** | The server forgot your browser's demo: 30 minutes passed without a request from it, or the server restarted after a deploy or `make reset` | Reload the page, and pick the scenario again |
| **Confirm transfer** shows **Transfer not sent** | A limit for the public demo; the banner says which. Usually it's three transfers in progress: a **Human-in-the-Loop** transfer counts while it waits up to 30 seconds for approval, unless someone denies it sooner, and a **Bug in Workflow** transfer for up to 5 minutes | Wait, or open a private window. Locally, `make reset` clears it. See [On tmprl-demo.cloud](#on-tmprl-democloud) |
| Payloads stay `binary/encrypted` after setting the codec endpoint | The codec server isn't running, or the browser blocked it | Start with `make demo ENCRYPT=1`, which runs it on port 8081, give it a few seconds, and check the browser console |

## Keeping this runbook current

The code links point at a fixed commit. When a linked file changes, update its link, line numbers, and snippet together. Before an event, list the linked files that have changed:

```sh
grep -oE 'blob/[0-9a-f]{40}/[^#)]+' RUNBOOK.md | sort -u | while IFS=/ read -r _ sha file; do
  git diff --quiet "$sha" HEAD -- "$file" || echo "changed since ${sha:0:7}: $file"
done
```
