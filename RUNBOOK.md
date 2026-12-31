# Runbook: Banking money transfer demo

This runbook is for presenting the demo. To run it on your own machine, start it with the [README](README.md) first, then come back here. To host it for other people, see [DEPLOYING.md](DEPLOYING.md).

## What it shows

A customer sends money in a phone banking app, and a Temporal Workflow moves it in four steps: validate, withdraw, deposit, notify. Each scenario breaks the transfer in a different way, and shows how the Workflow handles it.

The demo shows five problems:

- **A bank API goes down in the middle of a transfer.** The withdrawal fails four times, then works. The Workflow retries it with growing waits, and the transfer finishes. Section 2 shows it.
- **The money left one account and can't reach the other.** The bank rejects the deposit, so the Workflow puts the money back. Section 3 shows it.
- **Some transfers need a person to approve them.** A transfer over $1,000 waits up to 30 seconds for a bank employee to approve it. Section 4 shows it.
- **The transfer code has a bug.** The transfer pauses at the bug instead of failing, and finishes once you deploy the fix. Section 5 shows it.
- **The Worker running the transfer code crashes.** The transfer waits, and carries on from its last finished step when a Worker comes back. Section 8 shows it.

## Pick where to run it

| Where | Use it for | How to start |
|---|---|---|
| **Hosted, on Temporal Cloud** | Most presentations. Nothing to install | Open https://banking-app.tmprl-demo.cloud and sign in with Temporal SSO. Then read [Hosted, on Temporal Cloud](#hosted-on-temporal-cloud) below |
| **Local, in the browser** | Encryption (section 7), or when you have no network | Follow the README's [Quick Start](README.md#quick-start), then open http://localhost:8000. `make demo` runs the Python Worker; `make demo WORKER=go` runs the same Worker as the hosted demo. For section 7, start it with `make demo ENCRYPT=1` |
| **Local, with the Worker in your IDE** | Stepping through the code, or fixing the bug by hand for the SA demo certification | Follow the README's [Run the Worker in your IDE](README.md#run-the-worker-in-your-ide), steps 1 to 4, then open http://localhost:8000. Each walkthrough section says which breakpoint to set; clear the rest |

Every walkthrough section works in all three, with two differences. Encryption (section 7) needs a local run. Crashing the Worker (section 8) on the hosted demo needs your own private copy, which section 8 explains.

### Hosted, on Temporal Cloud

The hosted demo runs the Go Worker on a Temporal Cloud Namespace. **Temporal UI** and **Open execution** open that Namespace in Temporal Cloud, so you need access to it to show the Event History. Click **Temporal UI** before you present to check that you have access.

Each browser gets its own demo: your scenario, transfers and approvals are yours alone. All tabs in one browser share a demo. A private window or another browser starts a new one. Other presenters can still see your transfers in the Temporal UI, because everyone shares the Namespace.

Your demo lives in the server's memory. After 30 minutes with no activity, or after a deploy restarts the server, it's gone. The header still shows your last scenario, but the next transfer runs as **Happy Path**. Reload the page and pick the scenario again.

The hosted demo has limits you can run into. When you do, a yellow **Transfer not sent** banner on the review screen says why, and keeps your accounts and amount so you can confirm again:

- **Three transfers in progress per browser.** A transfer counts until its Workflow ends. A denied Human-in-the-Loop transfer frees its place at once. A Bug in Workflow transfer counts until the fix lets it finish, or until its 5-minute timeout. Before an audience, don't leave Bug in Workflow transfers open. If you have, open a private window.
- **Five quick transfers, then one a second.** Wait a second and press **Confirm transfer** again.
- **An amount from $0.01 to $1,000,000.**
- **300 transfers in progress across everyone.** Try again shortly.

### Check that it's working

Open the app: https://banking-app.tmprl-demo.cloud, or http://localhost:8000 locally. A healthy start shows:

- the **Customer app** tab, with a phone on **My Accounts** and a total balance of $180,000.00
- **Scenario: Happy Path** and **Temporal UI** buttons in the top-right corner
- a **Behind the scenes** panel that reads "Start a transfer to see what happens behind the scenes"
- the **Workflow code** panel

**Temporal UI** opens the Temporal UI's Workflows list, filtered to the transfers from your browser. After you confirm a transfer, **Open execution** at the bottom of **Behind the scenes** opens that transfer.

To give a panel more room, drag the divider between two panels. Double-click a divider to reset it. To put a panel away, press the button in its top-right corner. It folds to a narrow strip you can click to bring it back. The browser remembers your layout.

## The walkthrough

Every section starts the same way: pick the scenario, then send a transfer.

1. Click the **Scenario:** button in the top-right corner and pick a scenario under **Choose a scenario**. The settings close and the phone goes back to **My Accounts**.
2. On the phone, press **Send money**. The form is filled in for the scenario. You can change it: pick a **From** and a **To** account, type an amount or press **$100**, **$250**, **$500** or **$1,500**, and press **Review transfer**. Any transfer over $1,000 waits for approval, in every scenario except Bug in Workflow.
3. Press **Confirm transfer**. The phone switches to **Transfer Status**.
4. When it finishes, press **New transfer** to go back to the accounts.

A few things to know before you start:

- **Behind the scenes** colours each step: cyan while it runs, pink while it waits to retry, yellow while it waits on a person, green when it finishes and red when it fails.
- **Presentation**, under the scenario list in the **Scenario:** dialog, sets how much **Behind the scenes** shows. Leave it on **Detailed**, the default, to see each step's result and error messages. **Simple** shows only each step's service and attempt count. Changing it clears the phone, like picking a scenario, so set it before you send a transfer.
- The **Workflow code** panel shows a Worker's Workflow file, line for line, without the imports. It starts on Python, whichever Worker runs, and then remembers the last tab you picked. The tabs at the bottom of the panel switch languages. They change only what the panel shows, not which Worker runs. On the hosted demo, the Worker is Go, so click **Go** to show the code that's running. Settings, Signal handlers and helpers are folded. Click ▸ to open them.
- The balances are mock data and don't change after a transfer.

Each section ends with **Show the code**: where the code is, the lines to show, and what to say about them. The links and snippets use the Python code.

### 1. A transfer, step by step (Happy Path)

1. Pick **Happy Path** and send a transfer.
2. **Behind the scenes** lights up **Validate transfer**, **Withdraw funds**, **Deposit funds** and **Send notification** in turn, and the running step's lines light up in **Workflow code**. The phone ends on **Transfer complete**. It takes a few seconds.
3. Say: "The app started one Workflow. Each of these boxes is an Activity, a call to another service. Temporal records each step as it finishes, so if anything crashed now, the transfer would pick up after the last finished step instead of starting over."
4. For proof, click **Open execution** at the bottom of **Behind the scenes** and show the Event History: one scheduled, started and completed event per Activity.

**With the Worker in your IDE:** set the two breakpoints in [README step 5](README.md#5-set-breakpoints-and-step-through-a-transfer), on the withdrawal call in the Workflow and inside the `withdraw` Activity, and step through as it describes.

**Show the code:** the withdrawal, in [`account_transfer_workflow.py` lines 53–55](workflows/python/src/banking_workflows/account_transfer_workflow.py#L53-L55), and the helper that runs every Activity, on [line 24](workflows/python/src/banking_workflows/account_transfer_workflow.py#L24).

```python
# Withdraw
set_step("Withdraw")
withdrawal = await execute_activity(TransferActivities.withdraw, BankRequest.withdrawal(input, idempotency_key))
```

```python
execute_activity = partial(workflow.execute_activity_method, start_to_close_timeout=START_TO_CLOSE)
```

- The Workflow is ordinary code: one line per step, in order. Temporal runs each Activity and records its result.
- The Workflow makes an idempotency key once and passes it to the withdrawal and the deposit, so a retried call can't move the money twice.

### 2. The bank API goes down, and the transfer still finishes (API Downtime)

1. Pick **API Downtime** and send a transfer.
2. **Withdraw funds** turns pink with "Withdraw API unavailable" between attempts, and its label counts up **· attempt 2**, **3**, **4**, **5**, with a longer pause each time. The fifth attempt succeeds, and the transfer finishes about 20 seconds after **Confirm transfer**.
3. The phone only says "Processing transfer…". The customer never sees the outage.
4. Say: "The withdrawal service was down for about 20 seconds. Nobody wrote retry code for that. Temporal retried the Activity with growing waits until the service came back."
5. While it retries, the Retry Policy comment at the top of the code panel lights pink. Say: "We didn't set a Retry Policy, so this uses Temporal's default: the first retry after 1 second, each wait twice the last, up to 100 seconds, with no limit on attempts. You can change any of that, for every Activity or just one."
6. For proof, click **Open execution** at the bottom of **Behind the scenes** while it's retrying. The pending Activity shows its attempt count and last failure. The Event History records the Activity once, when it finishes, not once per failed attempt.

**With the Worker in your IDE:** set one breakpoint on the first line inside the `withdraw` Activity ([README step 5](README.md#5-set-breakpoints-and-step-through-a-transfer) names it in each language). Your IDE stops once per attempt, five times in all. Step over one line and look at `attempt`: it goes up by one each time. Then press Continue. Each pause adds to the wait, and a pause over 5 seconds counts as one more failed attempt.

**Show the code:** the Retry Policy comment and the timeout, in [`account_transfer_workflow.py` lines 16–23](workflows/python/src/banking_workflows/account_transfer_workflow.py#L16-L23).

```python
# This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
```

```python
START_TO_CLOSE = timedelta(seconds=5)
```

- The 5-second timeout limits one attempt, not the total. With no attempt limit, the Activity retries until it succeeds.
- To cap the total time, add a `schedule_to_close_timeout`. To cap the count, set `maximum_attempts` in a `RetryPolicy`.
- What the customer doesn't write: a retry loop, a backoff timer, a queue to park failed calls on, or a job to pick them back up.

**Docs:** [Retry Policies](https://docs.temporal.io/encyclopedia/retry-policies)

### 3. The deposit is rejected, and the money goes back (Invalid Account)

1. Pick **Invalid Account** and send a transfer to any account.
2. **Validate transfer** and **Withdraw funds** succeed. **Deposit funds** fails on its first attempt with "Account is invalid", and a **Compensation (saga)** list appears with **Undo withdrawal**. The phone ends on **Transfer reversed**: "Funds have been returned to your account. No charges made."
3. Say: "This time retrying can't help: the account doesn't exist. The Activity marks the error as not retryable, so Temporal stops right away, and the Workflow puts the money back."
4. For proof, click **Open execution** at the bottom of **Behind the scenes**. It ends **Failed** with type `DepositFailed`, and the history shows the undo-withdrawal Activity completing before the failure.

This scenario fails every transfer, whichever accounts you pick.

**With the Worker in your IDE:** in the Workflow file ([README step 5](README.md#5-set-breakpoints-and-step-through-a-transfer) names it in each language), set one breakpoint on the call that undoes the withdrawal, in the code that runs when the deposit fails. Your IDE stops there after the deposit fails. Look at the error to see "Account is invalid", then Continue, and the money goes back.

**Show the code:** first how the Activity stops the retries, in [`activities.py` lines 142–154](workflows/python/src/banking_workflows/activities.py#L142-L154).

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

- The bank answers 422, "Account is invalid". That will never succeed, so the Activity raises `non_retryable=True`, and Temporal fails it at once, whatever the Retry Policy says.
- An outage (5xx), a timeout (408) or a rate limit (429) retries. That's why the withdrawal in API Downtime kept going.

Then how the Workflow puts the money back, in [`account_transfer_workflow.py` lines 57–65](workflows/python/src/banking_workflows/account_transfer_workflow.py#L57-L65).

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

- This is the saga pattern in its simplest form: a `try` around the step that can fail, and the step that undoes the earlier one in the `except`.
- The undo retries without limit too, so the refund keeps trying until the bank accepts it, even through Worker restarts.

**Docs:** [Saga pattern](https://docs.temporal.io/design-patterns/saga-pattern), [Failures: Application Failure](https://docs.temporal.io/references/failures#application-failure)

### 4. A bank employee approves the transfer (Human-in-the-Loop)

1. Pick **Human-in-the-Loop** and send a transfer. Keep the amount over $1,000; the form fills in $1,500. A smaller transfer skips approval.
2. After **Validate transfer**, before any money moves, the phone shows **Awaiting approval**, and **Behind the scenes** shows **Await approval** in yellow, under a **Waiting for approval** banner.
3. Within 30 seconds, approve or deny it in one of two ways. Both send the same Signal.
   - **In the demo itself:** press **Approve** or **Deny** in the **Waiting for approval** banner in **Behind the scenes**. You stay on **Customer app**, so this is the quickest.
   - **As the bank employee:** switch to the **Bank operations** tab. The transfer appears as a card marked **Waiting for approval** within a couple of seconds. Press **Approve** or **Deny**, then switch back to **Customer app**. This shows the back office as a separate app.
4. After **Approve**, the deposit and notification run, and the phone ends on **Transfer complete**.
5. Say: "The Workflow has been waiting for a Signal from the bank's back office. Nothing runs and nothing polls while it waits. When the employee approves, Temporal delivers the Signal and the transfer carries on. It can wait like that for 30 seconds or 30 days."
6. For proof, click **Open execution** at the bottom of **Behind the scenes** and find the `WorkflowExecutionSignaled` event for `approveTransfer`.

If nobody answers in 30 seconds, the transfer fails with `ApprovalTimeout`. After **Deny**, it fails at once with `ApprovalDenied`. Either way, approval comes before the withdrawal, so no money moved and there's nothing to give back. Use section 3 to show money going back.

**With the Worker in your IDE:** in the Workflow file ([README step 5](README.md#5-set-breakpoints-and-step-through-a-transfer) names it in each language), set one breakpoint on the line just after the wait for approval: the check that the transfer was approved. Nothing stops while the Workflow waits. Your IDE stops when you press **Approve** or **Deny**, because the Signal wakes the Workflow. Look at the approved flag, then Continue.

**Show the code:** the wait, in [`account_transfer_workflow.py` lines 40–51](workflows/python/src/banking_workflows/account_transfer_workflow.py#L40-L51), and the Signal handlers at [lines 78–84](workflows/python/src/banking_workflows/account_transfer_workflow.py#L78-L84).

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

- `wait_condition` waits until a decision arrives or 30 seconds pass. Temporal keeps the wait and the timer, so a Worker restart during the wait loses neither.
- The server sends the Signal by Workflow ID ([`approvals.go` lines 64–77](server/internal/httpapi/approvals.go#L64-L77)). It doesn't need the Worker, so it works even while the Worker is down.
- In production the deadline would be hours or days. The wait costs the same.

**Docs:** [Approval pattern](https://docs.temporal.io/design-patterns/approval), [Python: Signals](https://docs.temporal.io/develop/python/message-passing)

### 5. A bug pauses the transfer until you deploy a fix (Bug in Workflow)

1. Pick **Bug in Workflow** and send a transfer.
2. **Withdraw funds** completes, and then nothing else happens. The phone stays on "Processing transfer…". **Behind the scenes** shows **Transfer stuck on a bug**.
3. Click **Open execution** at the bottom of **Behind the scenes**. The transfer is **Running**, and the history shows `WorkflowTaskFailed` with "Simulated bug - fix me!". Temporal keeps retrying with growing waits. You have 5 minutes from **Confirm transfer** to deploy the fix. After that, the transfer closes as **Timed Out**.
4. Say: "That's a bug in our Workflow code, not an outage. Temporal doesn't fail the transfer or lose the withdrawal. The transfer's state lives in Temporal, not in the Worker, so it waits here until a Worker with working code picks it up."
5. Press **Deploy code fix**. A **Workers on Task Queue** card appears. **Worker v1 (bug)** shows **Stopped**, and **Worker v2 (fixed)** shows **Polling** on the same queue. The code panel strikes through the lines the fix removes.
6. At Temporal's next retry, Worker v2 replays the history (validate, withdraw) and carries on: deposit, then notification. Early on, retries come every few seconds. After a minute or two, the wait can reach about a minute. The phone ends on **Transfer complete**.
7. Say: "We deployed new code in a new Worker. It had never seen this transfer, but it picked it up after the withdrawal, from the history in Temporal, and didn't withdraw twice."

**Deploy code fix** changes only your browser's Worker. Each browser's Bug in Workflow transfers run on that browser's own Task Queue, so other presenters keep their bug until they deploy their own fix. Your next Bug in Workflow transfer starts on v1 again. At most 10 browsers can run this scenario at once. Past that, the review screen says "Bug in Workflow is busy with other presenters' demos; try again shortly".

**With the Worker in your IDE:** set one breakpoint on the line that throws the bug, in the file the table under **To fix the code by hand** names. Your IDE stops there at every retry: that's Temporal retrying the Workflow Task. Continue each time. When you fix the bug, by hand or with **Deploy code fix**, the code no longer reaches that line, and the transfer finishes.

**Show the code:** the bug, in [`bug_workflow.py` lines 35–38](workflows/python/src/banking_workflows/bug_workflow.py#L35-L38). Version 2, in the same file, is the same code without these lines.

```python
# A plain Python exception fails the Workflow Task, not the Workflow, so
# the transfer stays Running and Temporal retries the task until the code is fixed.
if SIMULATE_BUG:
    raise RuntimeError("Simulated bug - fix me!")
```

- An ordinary exception in Workflow code pauses the Workflow and retries it. An `ApplicationError`, which the other scenarios raise, fails it. That's the choice between "this transfer failed" and "this is our bug; hold it until we fix it".
- On each retry, the Worker replays the history to this line. Code without the bug passes it and schedules the deposit. Finished Activities don't run again, so the withdrawal happens once.
- This fix only removes code after the last finished step. A fix that changed earlier steps would need [versioning](https://docs.temporal.io/workflow-definition#workflow-versioning).

**Docs:** [Python: Raise exceptions from Workflows](https://docs.temporal.io/develop/python/best-practices/error-handling#raise-exceptions-from-workflows)

**To fix the code by hand instead** (local only; this is what the SA demo certification asks for). Do it within 5 minutes of **Confirm transfer**, or the transfer times out:

1. Send a Bug in Workflow transfer and wait for **Transfer stuck on a bug**. Don't press **Deploy code fix**.
2. In the file the table below names, set the bug flag to `false` (`False` in Python).
3. Restart the Worker:
   - If you started with `make demo`: in a terminal in the `temporal-demo-banking-app-money-transfer` folder, run `make worker` with the same `WORKER`, `ENCRYPT` and `CLOUD_ENV` you gave `make demo`, for example `make worker WORKER=go`. Java, .NET and Rust take a minute or two to rebuild.
   - If you started with `make ide`: stop the Worker in your IDE and start it again with **Debug**. For TypeScript, first run `npm run build` in `workflows/typescript`. For .NET in VS Code, first run `dotnet build` in `workflows/dotnet`.
4. At Temporal's next retry, the restarted Worker runs version 1, now without the bug, and the transfer carries on. The phone ends on **Transfer complete**.
5. Undo the edit: in the `temporal-demo-banking-app-money-transfer` folder, run `git checkout -- <file>` with the file from the table.

| Language | Bug flag, and the file it's in |
|---|---|
| Java | `SIMULATE_BUG` in `workflows/java/src/main/java/banking/AccountTransferWorkflowRecoverableFailureImpl.java` |
| Go | `simulateBug` in `workflows/go/transfer/bugworkflow.go` |
| TypeScript | `simulateBug` in `workflows/typescript/src/bugWorkflow.ts` |
| Python | `SIMULATE_BUG` (set it to `False`) in `workflows/python/src/banking_workflows/bug_workflow.py` |
| .NET | `SimulateBug` in `workflows/dotnet/BugWorkflow.workflow.cs` |
| Ruby | `SIMULATE_BUG` in `workflows/ruby/lib/banking/bug_workflow.rb` |
| PHP | `SIMULATE_BUG` in `workflows/php/src/BugWorkflow.php` |
| Rust | `SIMULATE_BUG` in `workflows/rust/src/bug_workflow.rs` |

**How Deploy code fix works**, if someone asks: every 2 seconds, the Worker process asks the server which browsers' queues to run, and which version. It runs one small Worker per queue, and on a change stops the old one before it starts the new one. Both versions register under the same Workflow Type. No Workflow code reads this state. The code is in each language's bug Worker manager, for example `workflows/python/src/banking_workflows/bug_workers.py`.

### 6. Find transfers by step (Advanced Visibility, optional)

1. Pick **Advanced Visibility** and send a transfer. It runs like **Happy Path**.
2. Click **Temporal UI** in the top-right corner. It opens a Workflows list already filtered to your transfers. In its query box, add ` AND Step="Send notification"` after the existing query and run it. You see only your transfers at that step.
3. To catch a transfer in the middle, pick **API Downtime**, send a transfer, and filter on `Step="Withdraw"` while it retries, for about 20 seconds.
4. Say: "The Workflow tags itself with the step it's on, so operations can find every transfer stuck at the deposit with one search, without a separate status table."

**Show the code:** the `Step` Search Attribute, on [line 21](workflows/python/src/banking_workflows/account_transfer_workflow.py#L21), and the helper that sets it, at [lines 87–88](workflows/python/src/banking_workflows/account_transfer_workflow.py#L87-L88) of `account_transfer_workflow.py`.

```python
STEP = SearchAttributeKey.for_keyword("Step")
```

```python
def set_step(step: str) -> None:
    workflow.upsert_search_attributes([STEP.value_set(step)])
```

- The Workflow updates `Step` before each step, in every scenario. The Temporal UI, the CLI and the client's list API can all filter on it.
- The attribute must exist on the Namespace first. The local dev server creates it at start. On Temporal Cloud, add it in the Namespace settings. Without it, every transfer except Bug in Workflow stalls.

**Docs:** [Python: Upsert Search Attributes](https://docs.temporal.io/develop/python/platform/observability#upsert-search-attributes)

### 7. Keep the payloads encrypted (optional, local)

1. In the `temporal-demo-banking-app-money-transfer` folder, start the demo with `make demo ENCRYPT=1`, or with `make ide ENCRYPT=1` and then restart the Worker in your IDE with the new line from `ide.env`, as in step 3 of the README's [Run the Worker in your IDE](README.md#3-start-the-worker-with-debug). Send any transfer. The codec server takes a few seconds longer than the rest to start.
2. Click **Open execution** at the bottom of **Behind the scenes**. The Activity inputs and results show `binary/encrypted` instead of account numbers and amounts. The Workflow's start input is still readable, because the server starts the Workflow without encrypting it.
3. In the Temporal UI, go to **Workflows**, select **Configure Codec Server** in the top-right corner, set the endpoint to `http://localhost:8081`, and apply it. Open the transfer again. The payloads now show as plain data.
4. Say: "The Worker encrypts everything before it leaves the process. Temporal stores and shows only encrypted data. Your browser decrypts it through a codec server you run, so the plain data never goes through Temporal."

**Show the code:** the Worker turns on encryption in [`worker.py` lines 42–49](workflows/python/src/banking_workflows/worker.py#L42-L49).

```python
def build_data_converter() -> temporalio.converter.DataConverter:
    data_converter = temporalio.converter.default()
    if _env_enabled("BANKING_ENCRYPT"):
        from banking_workflows.codec import EncryptionCodec

        print("Encrypting payloads")
        data_converter = dataclasses.replace(data_converter, payload_codec=EncryptionCodec())
    return data_converter
```

- The Workflow and Activity code don't change. Encryption is one setting on the Worker's data converter.
- The codec, in [`codec.py`](workflows/python/src/banking_workflows/codec.py), encrypts with AES-GCM. The codec server runs the same codec over HTTP, so the Temporal UI can decrypt in your browser.
- All eight Workers encrypt the same way, so one codec server reads any of them.

**Docs:** [Codec Server](https://docs.temporal.io/codec-server)

### 8. Crash the Worker mid-transfer

In this section you stop the Worker in the middle of a transfer, and the transfer waits for it to come back.

**On the hosted demo**, you can't stop the shared Worker, because everyone's transfers run on it. Instead, start your own private copy of the demo, with a Worker only you use:

1. Open the Banking demo's page in the tmprl-demo.cloud catalog.
2. Press **Create crashable environment**, wait until it shows **Running**, and press **Open environment**. Your copy of the app opens.
3. Run the steps below in your copy. Keep the catalog page open next to it: its **Scale down workers**, **Scale up workers** and **Crash workers** buttons control your copy's Worker.

Your copy runs on its own Temporal dev server, not Temporal Cloud, so **Temporal UI** there opens that server's UI. The catalog calls this copy a Demo Workspace. It deletes itself after an hour unless you press **Extend +1h** on the catalog page.

**Locally**, keep a terminal open in the `temporal-demo-banking-app-money-transfer` folder. You stop the Worker container instead. With the Worker in your IDE, you stop and restart it in your IDE.

1. Get ready to take the Worker away: have the command typed, or your pointer on the button. A Happy Path transfer takes only about 4 seconds, so use **API Downtime**: its withdrawal retries for about 20 seconds, which gives you time.
2. Pick **API Downtime** and send a transfer. While **Withdraw funds** retries, take the Worker away:
   - On the hosted demo, press **Scale down workers** on the catalog page. The catalog shows **Workers scaled to zero**.
   - Locally, in a terminal in the `temporal-demo-banking-app-money-transfer` folder, run `docker compose kill worker-python`, or `worker-<language>` if you started another Worker.
   - With the Worker in your IDE, stop it in your IDE.
3. **Validate transfer** stays green, **Withdraw funds** stops moving, and the badge at the top of **Behind the scenes** still reads **Running**. The phone stays on "Processing transfer…", and the app keeps working.
4. Say: "The process running the transfer code is gone. The transfer hasn't failed, and nothing is retrying in a loop. Temporal knows which steps are done and is holding the next one until a Worker asks for it."
5. Bring the Worker back: press **Scale up workers**, run `docker compose start worker-python` (or `worker-<language>`), or start it again in your IDE. Within a few seconds the withdrawal carries on with its next attempt, and the transfer finishes. An attempt that was running on the old Worker runs again, because it never reported back.
6. Say: "A new Worker picked up where the old one stopped. Nobody restarted the transfer, and the withdrawal didn't run twice."
7. For proof, click **Open execution** at the bottom of **Behind the scenes**: one scheduled, started and completed event per step, and the transfer completed.

**Crash workers** deletes the Worker the way a crash would, and a new one starts straight away. The pause is shorter than a scale-down.

To show that approvals don't need a Worker, use **Human-in-the-Loop**: take the Worker away once the phone shows **Awaiting approval**, press **Approve**, then bring the Worker back within 30 seconds. The Signal waits in Temporal, and the transfer finishes when the Worker returns.

**Why it works:** this uses the same settings as section 2. An attempt that was running on the crashed Worker times out after 5 seconds and runs again on the next Worker. With no limit on attempts, the transfer waits as long as the Worker is gone, up to the transfer's 5-minute timeout.

## Questions you may get

### "What does this look like in my language?"

The tabs at the bottom of **Workflow code** show the same Workflow in all eight languages. Step 5 of the README's [Run the Worker in your IDE](README.md#5-set-breakpoints-and-step-through-a-transfer) lists the files.

- Each one reads the same way: validate, wait for approval if needed, withdraw, deposit, notify. The 5-second timeout and the 30-second approval deadline are the same in each.
- The approval wait is the line to compare: `wait_condition` with a timeout in Python, `AwaitWithTimeout` in Go, `condition` in TypeScript, `Workflow.await` in Java, `WaitConditionAsync` in .NET, `Workflow.timeout` around `wait_condition` in Ruby, `awaitWithTimeout` in PHP, and `select!` over `wait_condition` and a timer in Rust.
- The bug in section 5 works the same way in all eight: an error that isn't a Temporal failure pauses the Workflow. In Go and Rust that error is a panic. In PHP it's an `\Error`, because a PHP `\Exception` fails the Workflow. In the rest it's an ordinary exception.

### "What would I change for my own system?"

These parts exist only for the demo:

- **The bank is fake.** The app's server plays the bank, in [`server/internal/httpapi/bank.go`](server/internal/httpapi/bank.go). It fails the first 4 withdrawals in API Downtime and every deposit in Invalid Account. The Activities call it over HTTP, as they would call a real bank.
- **Two Workflows.** Five scenarios run the same transfer Workflow, and the fake bank makes the difference. Bug in Workflow has its own Workflow so the bug can be fixed live. A real system has one transfer Workflow.
- **The progress updates.** Activities post their progress to the server so the screen can animate. The pending approvals in **Bank operations** work the same way.
- **The pauses.** The validate and notification Activities each wait a second, and the fake bank waits before each answer, so the audience can follow along. A real transfer wouldn't wait.
- **The browser sessions and limits.** They let many presenters share one public demo. A real bank has its own users and limits. [DEPLOYING.md](DEPLOYING.md#limits-for-public-traffic) describes them.
- **The encryption key.** It's in the code, in [`codec.py` lines 16–18](workflows/python/src/banking_workflows/codec.py#L16-L18). A real system gets keys from a key management service.

## Reset and tear down

- **Between transfers:** press **New transfer** on the phone. It appears only when the transfer ends, so an unfixed Bug in Workflow transfer shows it only after its 5-minute timeout. To move on sooner, reload the page.
- **Between scenarios:** picking a scenario or a **Presentation** mode clears your transfers and pending approvals from the server. Workflows still running keep running, and still count toward your three transfers in progress.
- **Close what's still open:** a Bug in Workflow transfer stays **Running** until you deploy the fix, terminate it in the Temporal UI, or its 5-minute timeout closes it. Locally, `make reset` in the `temporal-demo-banking-app-money-transfer` folder ends every running transfer and clears the server's memory; reload the page afterwards. It works only with the local Temporal server, not with `CLOUD_ENV`. A Human-in-the-Loop transfer ends on its own after 30 seconds.
- **To stop a local run:** stop the Worker in your IDE if you're running one there. Then run `make down` in the `temporal-demo-banking-app-money-transfer` folder. The local Temporal server keeps nothing, so the next start is clean. With `scripts/start.sh`, press Ctrl+C in its terminal instead.

## When something goes wrong

| What you see | Likely cause | Fix |
|---|---|---|
| The phone stays on "Processing transfer…" and **Behind the scenes** stays empty | No Worker is running, or it polls a different Task Queue from the server | Run `make logs WORKER=<language>` in the `temporal-demo-banking-app-money-transfer` folder, or read your IDE's Debug window. The Worker and the server both read `TEMPORAL_TASK_QUEUE`, default `MoneyTransfer` |
| Every transfer except Bug in Workflow stalls before **Validate transfer** | The `Step` Search Attribute doesn't exist on the Namespace | Locally, `make down` and `make demo` again. On Temporal Cloud, add it to the Namespace |
| The phone shows **Transfer not approved** and **Await approval** is red | Nobody approved within 30 seconds, or someone pressed **Deny** | Expected. Press **New transfer**, and approve sooner next time |
| The phone shows **Transfer timed out** | The 5-minute timeout closed it: a Bug in Workflow transfer that wasn't fixed in time, or no Worker picked it up | Press **New transfer**. If no step had started, check the Worker, as in the first row |
| **Approve** does nothing, or the card is already gone | The 30 seconds had passed, or someone pressed **Deny** | Send a new transfer |
| The Bug in Workflow transfer doesn't resume after a fix by hand | The Worker still runs the old code | With `make demo`, run `make worker` with the same `WORKER`, `ENCRYPT` and `CLOUD_ENV` you started with. With `make ide`, restart the Worker in your IDE, after `npm run build` for TypeScript or `dotnet build` for .NET |
| The header shows a scenario, but transfers run as **Happy Path** | The server forgot your demo: 30 idle minutes, or a server restart | Reload the page and pick the scenario again |
| **Confirm transfer** shows **Transfer not sent** | A limit on the hosted demo; the banner says which. Usually it's three transfers in progress | Wait, or open a private window. Locally, `make reset` clears it. See [Hosted, on Temporal Cloud](#hosted-on-temporal-cloud) |
| Payloads stay `binary/encrypted` after setting the codec endpoint | The codec server isn't running, or the browser blocked it | Start with `make demo ENCRYPT=1`, wait a few seconds, and check the browser console |
