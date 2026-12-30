# Runbook: Banking money transfer demo

This runbook is for presenting the demo. To install and run it, see the [README](README.md). To host it for other people, see [DEPLOYING.md](DEPLOYING.md).

## What it shows

A customer sends money in a phone banking app, and a Temporal Workflow moves it in four steps: validate, withdraw, deposit, notify. Each scenario breaks the transfer in a different way, and the Workflow handles it without the app or a person stepping in.

The demo shows five problems:

- **A bank API goes down in the middle of a transfer.** The withdrawal fails four times, then works. The Workflow retries it with growing waits, and the transfer finishes. Section 2 shows it.
- **The money left one account and can't reach the other.** The bank rejects the deposit, so the Workflow puts the money back. Section 3 shows it.
- **Some transfers need a person to approve them.** A transfer over $1,000 waits up to 30 seconds for a bank employee to approve it. Section 4 shows it.
- **The transfer code has a bug.** The transfer pauses at the bug instead of failing, and finishes once you deploy the fix. Section 5 shows it.
- **The Worker running the transfer code crashes.** The transfer waits, and carries on from its last finished step when a Worker comes back. Section 8 shows it.

## Pick where to run it

| Where | Use it for | How to start |
|---|---|---|
| **Hosted, on Temporal Cloud** | Most presentations. Nothing to install | Open https://banking-app.tmprl-demo.cloud and sign in with Temporal SSO |
| **Local, in the browser** | Encryption (section 7), or when you have no network | `make demo`, then open http://localhost:8000. See the README's [Quick Start](README.md#quick-start) |
| **Local, with the Worker in your IDE** | Stepping through the code, or fixing the bug by hand for the SA demo certification | `make ide`, then start the Worker in your IDE. See [Walk through the code in your IDE](README.md#walk-through-the-code-in-your-ide) |

Every walkthrough section works in all three, except encryption, which needs a local run.

### Hosted, on Temporal Cloud

The hosted demo runs the Go Worker on a Temporal Cloud Namespace. **Temporal UI** and **Open execution** open Temporal Cloud, so you need access to that Namespace to show the Event History.

Each browser gets its own demo: your scenario, transfers and approvals are yours alone. All tabs in one browser share a demo. A private window or another browser starts a new one. Other presenters can still see your transfers in the Temporal UI, because everyone shares the Namespace.

Your demo lives in the server's memory. After 30 minutes with no activity, or after a deploy restarts the server, it's gone. The header still shows your last scenario, but the next transfer runs as **Happy Path**. Reload the page and pick the scenario again.

The hosted demo has limits you can run into. When you do, a yellow **Transfer not sent** banner on the review screen says why, and keeps your accounts and amount so you can confirm again:

- **Three transfers in progress per browser.** A transfer counts until its Workflow ends. A denied Human-in-the-Loop transfer frees its place at once. A Bug in Workflow transfer counts until the fix lets it finish, or until its 5-minute timeout. Before an audience, don't leave Bug in Workflow transfers open. If you have, open a private window.
- **Five quick transfers, then one a second.** Wait a second and press **Confirm transfer** again.
- **An amount from $0.01 to $1,000,000.**
- **300 transfers in progress across everyone.** Try again shortly.

Section 8, crashing the Worker, needs your own private copy of the demo, because everyone shares the hosted demo's Worker. Section 8 explains how to start one.

### Local

`make demo` runs the Python Worker. `make demo WORKER=go` runs the same Worker as the hosted demo. Stop it with `make down`.

To use your own Temporal Cloud Namespace, see the README's [Temporal Cloud](README.md#temporal-cloud) section. The Namespace needs the `Step` Search Attribute first.

### Check that it's working

Open the app. A healthy start shows:

- the **Customer app** tab, with a phone on **My Accounts** and a total balance of $180,000.00
- **Scenario: Happy Path** and **Temporal UI** buttons in the top-right corner
- a **Behind the scenes** panel that reads "Start a transfer to see what happens behind the scenes"
- the **Workflow code** panel

**Temporal UI** opens the Namespace in the Temporal UI. After you confirm a transfer, **Open execution** at the bottom of **Behind the scenes** opens that transfer.

To give a panel more room, drag the divider between two panels. Double-click a divider to reset it. To put a panel away, press the button in its top-right corner. It folds to a narrow strip you can click to bring it back. The browser remembers your layout.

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
2. **Behind the scenes** lights up **Validate transfer**, **Withdraw funds**, **Deposit funds** and **Send notification** in turn, and the lines for the running step highlight in **Workflow code**. The phone ends on **Transfer complete**. It takes a few seconds.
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
3. Within 30 seconds, approve or deny it in one of two ways. Both send the same Signal.
   - **In the demo itself:** press **Approve** or **Deny** in the **Waiting for approval** banner in **Behind the scenes**. You stay on **Customer app**, so this is the quickest.
   - **As the bank employee:** switch to the **Bank operations** tab. The transfer appears as a card marked **Waiting for approval** within a couple of seconds. Press **Approve** or **Deny**, then switch back to **Customer app**. This shows the back office as a separate app.
4. After **Approve**, the deposit and notification run, and the phone ends on **Transfer complete**.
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

**How Deploy code fix works.** Every 2 seconds, the Worker process asks the server which browsers' queues to run, and which version: v1 has the bug, v2 has the fix. It runs one small Worker per queue. On a change, it stops the old Worker before it starts the new one, and reports each start and stop for the **Workers** card. No Workflow code reads this state. Both versions register under the same Workflow Type.

**To fix the code by hand instead** (local only): set the bug flag to `false` in the file below, then run `make worker WORKER=<language>` from the repository root. If you started with `make ide`, restart the Worker in your IDE instead. The restarted Worker starts v1, now without the bug, and the transfer carries on at the next retry. Undo the edit afterwards with `git checkout` on that file.

| Language | Bug flag, in the v1 file | Starts and stops the per-browser Workers |
|---|---|---|
| Java | `SIMULATE_BUG` in `workflows/java/src/main/java/banking/AccountTransferWorkflowRecoverableFailureImpl.java`. v2 is `AccountTransferWorkflowRecoverableFailureFixedImpl.java` | `BugWorkerManager.java` |
| Go | `simulateBug` in `workflows/go/transfer/bugworkflow.go`, which holds both versions | `workflows/go/transfer/bugworkers.go` |
| TypeScript | `simulateBug` in `workflows/typescript/src/bugWorkflow.ts`, which holds both versions. `bugWorkflowV1.ts` and `bugWorkflowV2.ts` register each one | `workflows/typescript/src/bugWorkers.ts` |
| Python | `SIMULATE_BUG` (`False`) in `workflows/python/src/banking_workflows/bug_workflow.py`, which holds both versions | `workflows/python/src/banking_workflows/bug_workers.py` |
| .NET | `SimulateBug` in `workflows/dotnet/BugWorkflow.workflow.cs`, which holds both versions | `workflows/dotnet/BugWorkerManager.cs` |
| Ruby | `SIMULATE_BUG` in `workflows/ruby/lib/banking/bug_workflow.rb`, which holds both versions | `workflows/ruby/lib/banking/bug_worker_manager.rb` |
| PHP | `SIMULATE_BUG` in `workflows/php/src/BugWorkflow.php`, which holds both versions | `workflows/php/bug_workers.php` runs as a RoadRunner service. `src/BugWorkerManager.php` starts one more RoadRunner process per queue, because RoadRunner fixes its Task Queues when it starts |
| Rust | `SIMULATE_BUG` in `workflows/rust/src/bug_workflow.rs`, which holds both versions | `workflows/rust/src/bug_workers.rs` |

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

### 8. Crash the Worker mid-transfer

In this section you stop the Worker in the middle of a transfer, and the transfer waits for it to come back.

**On the hosted demo**, you can't stop the shared Worker, because everyone's transfers run on it. Instead, start your own private copy of the demo, with a Worker only you use:

1. Open the Banking demo's page in the tmprl-demo.cloud catalog.
2. Press **Create crashable environment**, wait until it shows **Running**, and press **Open environment**. Your copy of the app opens.
3. Run the steps below in your copy. Keep the catalog page open next to it: its **Scale down workers**, **Scale up workers** and **Crash workers** buttons control your copy's Worker.

Your copy runs on its own Temporal dev server, not Temporal Cloud, so **Temporal UI** there opens that server's UI. Field Kit calls this copy a Demo Workspace. It deletes itself after an hour unless you press **Extend +1h** on the catalog page.

**Locally**, keep a terminal open at the repository root. You stop the Worker container instead.

1. Pick **Happy Path** and send a transfer. Any scenario works; Happy Path is the clearest.
2. As soon as **Validate transfer** turns green, take the Worker away:
   - On the hosted demo, press **Scale down workers** on the catalog page. The catalog shows **Workers scaled to zero**.
   - Locally, run `docker compose kill worker-python`, or `worker-<language>` if you started another Worker.
3. The steps that finished stay green, the next step waits, and the badge at the top of **Behind the scenes** still reads **Running**. The phone stays on "Processing transfer…", and the app keeps answering. If you took the Worker away while a step was cyan, that step stays cyan.
4. Say: "The process running the transfer code is gone. The transfer hasn't failed, and nothing is retrying in a loop. Temporal knows which steps are done and is holding the next one until a Worker asks for it."
5. Bring the Worker back: press **Scale up workers**, or run `docker compose start worker-python` (or `worker-<language>`). Within a few seconds the next step runs and the transfer finishes. A step that was cyan runs again, because its attempt on the old Worker never reported back. Locally, a transfer finished after 15 seconds without a Worker.
6. Say: "A new Worker picked up where the old one stopped. Nobody restarted the transfer, and the withdrawal didn't run twice."
7. For proof, open the execution: one scheduled, started and completed set per step, with no failure.

**Crash workers** deletes the Worker the way a crash would, and Kubernetes starts a new one straight away. The pause is shorter than a scale-down, so the steps hardly stop.

To show that the app doesn't need a Worker, use **Human-in-the-Loop**: take the Worker away once the phone shows **Awaiting approval**, press **Approve**, then bring the Worker back within 30 seconds. The Signal waits in Temporal, and the transfer finishes when the Worker returns.

## Show it in code

Links open the file as it is in this repository. Open a file locally with `code -g <path>:<line>`. When a linked file changes, update its link, line numbers and snippet here together.

The entries show the Python Worker. `AccountTransferWorkflow`, in `account_transfer_workflow.py`, runs five scenarios: the same code for each, and the fake bank decides whether a step fails. **Bug in Workflow** runs its own Workflow, in `bug_workflow.py`.

### Retry a flaky bank API without writing retry code

**When to use it:** after the API Downtime or the crash section, or when someone asks what it took to survive the outage.

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 16–23](workflows/python/src/banking_workflows/account_transfer_workflow.py#L16-L23) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:16`), the timeout, and [line 24](workflows/python/src/banking_workflows/account_transfer_workflow.py#L24), the `execute_activity` helper that both Workflows use to run every Activity, and [lines 53–55](workflows/python/src/banking_workflows/account_transfer_workflow.py#L53-L55), the withdrawal that uses it, and the bank call's error handling in [`activities.py` lines 142–154](workflows/python/src/banking_workflows/activities.py#L142-L154) and [`bank.py` lines 31–34](workflows/python/src/banking_workflows/bank.py#L31-L34)

```python
# This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
```

```python
START_TO_CLOSE = timedelta(seconds=5)
```

```python
execute_activity = partial(workflow.execute_activity_method, start_to_close_timeout=START_TO_CLOSE)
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

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 57–65](workflows/python/src/banking_workflows/account_transfer_workflow.py#L57-L65) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:57`)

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

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` lines 40–51](workflows/python/src/banking_workflows/account_transfer_workflow.py#L40-L51) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:40`) and the Signal handlers at [lines 78–84](workflows/python/src/banking_workflows/account_transfer_workflow.py#L78-L84). **Approve** sends the Signal from the Go server, in [`server/internal/httpapi/approvals.go` lines 64–77](server/internal/httpapi/approvals.go#L64-L77) (`code -g server/internal/httpapi/approvals.go:64`), through [`server/internal/temporal/client.go` lines 46–49](server/internal/temporal/client.go#L46-L49).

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

**Where it is:** [`workflows/python/src/banking_workflows/account_transfer_workflow.py` line 21](workflows/python/src/banking_workflows/account_transfer_workflow.py#L21) and [lines 87–88](workflows/python/src/banking_workflows/account_transfer_workflow.py#L87-L88) (`code -g workflows/python/src/banking_workflows/account_transfer_workflow.py:87`); the attribute is created by the `temporal` service's `--search-attribute Step=Keyword` flag in [`docker-compose.yml` line 43](docker-compose.yml#L43), or without Docker in [`scripts/start.sh` line 151](scripts/start.sh#L151)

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

**Where it is:** [`workflows/python/src/banking_workflows/worker.py` lines 42–49](workflows/python/src/banking_workflows/worker.py#L42-L49) (`code -g workflows/python/src/banking_workflows/worker.py:42`) and [`workflows/python/src/banking_workflows/codec.py` lines 29–39](workflows/python/src/banking_workflows/codec.py#L29-L39) (`code -g workflows/python/src/banking_workflows/codec.py:29`)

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
async def encode(self, payloads: Iterable[Payload]) -> list[Payload]:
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

**Where it is:** the tabs under **Workflow code** show each language's transfer Workflow. The README's [Walk through the code in your IDE](README.md#walk-through-the-code-in-your-ide) lists the files.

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
- **The browser sessions.** [`server/internal/session/store.go`](server/internal/session/store.go): the server keeps each browser's scenario and transfers in memory, so presenters sharing a deployment don't collide, and forgets them after 30 idle minutes. A real app has its own users and stores transfers in a database.
- **The limits.** The rate limits and the cap of three transfers in progress per browser protect a public demo's Temporal usage; [Limits for public traffic](DEPLOYING.md#limits-for-public-traffic) lists them. A real bank sets its own.
- **The pauses.** The Workflow has none. The validate and notification Activities each wait a second, and the fake bank waits before it answers each withdraw, deposit or undo (`BankDelay` in `server/internal/config/config.go`), so the audience can follow along. A real transfer wouldn't wait.
- **The encryption key.** [`workflows/python/src/banking_workflows/codec.py` lines 16–18](workflows/python/src/banking_workflows/codec.py#L16-L18) hard-codes it.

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
| **Confirm transfer** shows **Transfer not sent** | A limit for the public demo; the banner says which. Usually it's three transfers in progress: a **Human-in-the-Loop** transfer counts while it waits up to 30 seconds for approval, unless someone denies it sooner, and a **Bug in Workflow** transfer for up to 5 minutes | Wait, or open a private window. Locally, `make reset` clears it. See [Hosted, on Temporal Cloud](#hosted-on-temporal-cloud) |
| Payloads stay `binary/encrypted` after setting the codec endpoint | The codec server isn't running, or the browser blocked it | Start with `make demo ENCRYPT=1`, which runs it on port 8081, give it a few seconds, and check the browser console |
