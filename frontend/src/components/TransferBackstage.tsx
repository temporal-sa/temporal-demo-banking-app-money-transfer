import { useEffect, useState } from 'react'
import { BackstagePanel, StepList, type Step } from '../kit'
import { stepState } from '../transferSteps'
import type { Settings, TransferEvent, TransferScenario } from '../types'

interface TransferBackstageProps {
  events: TransferEvent[]
  settings: Settings
  finalStatus: string | null
  workflowId: string | null
  executionUrl: string | null
}

interface StepDef {
  key: string
  label: string
  service: string
  /** Shown only once the transfer reports this step, as approval only happens over the limit. */
  onlyIfReported?: boolean
}

const WORKFLOW_STEPS: StepDef[] = [
  { key: 'validate', label: 'Validate transfer', service: 'Bank service' },
  { key: 'approval_wait', label: 'Await approval', service: 'Signal from a bank employee', onlyIfReported: true },
  { key: 'withdraw', label: 'Withdraw funds', service: 'Bank service' },
  { key: 'deploy_fix', label: 'Deploy code fix', service: 'Worker v2', onlyIfReported: true },
  { key: 'deposit', label: 'Deposit funds', service: 'Bank service' },
  { key: 'send_notification_success', label: 'Send notification', service: 'Notification service' },
]

const COMPENSATION_STEPS: StepDef[] = [
  { key: 'undo_withdraw', label: 'Undo withdrawal', service: 'Bank service' },
  { key: 'send_notification_failure', label: 'Notify failure', service: 'Notification service' },
]

/** What each scenario is about to show, at the top of Behind the Scenes until the transfer ends. */
const SCENARIO_BOXES: Record<TransferScenario, { title: string; text: string }> = {
  happy_path: {
    title: 'Happy Path',
    text: 'A normal transfer. The Workflow validates it, withdraws, deposits, and sends a notification. Every step succeeds.',
  },
  advanced_visibility: {
    title: 'Advanced Visibility',
    text: 'Every transfer records its current step in the Step Search Attribute. Open Temporal UI and filter Workflows by Step to find transfers at any step.',
  },
  human_in_the_loop: {
    title: 'Human-in-the-Loop',
    text: "Transfers over $1,000 need a bank employee's approval. The Workflow waits up to 30 seconds for you to approve or deny. If you deny it, or nobody answers in time, the Workflow fails and no money moves.",
  },
  api_downtime: {
    title: 'API Downtime',
    text: "The bank's withdraw API is down for the first few attempts, so Withdraw funds will fail several times. Temporal retries it with exponential backoff: each retry waits twice as long as the one before, 1 second, then 2, 4 and 8. Once the API is back, the transfer finishes.",
  },
  bug_in_workflow: {
    title: 'Bug in Workflow',
    text: 'This Workflow has a bug. The transfer will stop right after the withdrawal. Once you deploy the fix, the Workflow continues from where it stopped and the transfer finishes.',
  },
  invalid_account: {
    title: 'Invalid Account',
    text: 'This transfer is meant to fail. It goes to an account the bank refuses. The withdrawal succeeds, then the deposit fails for good. The Workflow undoes the withdrawal, so the money goes back to the source account. Then the Workflow fails and returns the bank\'s error, "Account is invalid", to the customer app.',
  },
}

const LEGEND = ['pending', 'active', 'waiting', 'retrying', 'completed', 'failed'] as const

function toSteps(defs: StepDef[], events: TransferEvent[], detailed: boolean): Step[] {
  return defs.map((def) => {
    const { status, last } = stepState(def.key, events)
    return {
      key: def.key,
      label: def.label,
      status,
      attempt: last?.attempt,
      detail: (detailed && last?.detail) || def.service,
      note: (detailed && last?.error) || undefined,
    }
  })
}

export function TransferBackstage({
  events,
  settings,
  finalStatus,
  workflowId,
  executionUrl,
}: TransferBackstageProps) {
  const detailed = settings.presentation_mode === 'detailed'
  const steps = events.length
    ? toSteps(
        WORKFLOW_STEPS.filter((s) => !s.onlyIfReported || events.some((e) => e.step === s.key)),
        events,
        detailed
      )
    : []
  const compensating = events.some((e) => COMPENSATION_STEPS.some((s) => s.key === e.step))
  const compensationSteps = compensating
    ? toSteps(COMPENSATION_STEPS, events, detailed).filter((s) => s.status !== 'pending')
    : []
  const approval = stepState('approval_wait', events)

  // Bug in Workflow: the Workflow Task fails right after the withdrawal, so the
  // transfer waits there until a Worker with the fix picks it up.
  const bugScenario = settings.scenario === 'bug_in_workflow'
  const stuck =
    bugScenario &&
    !finalStatus &&
    stepState('withdraw', events).status === 'completed' &&
    !events.some((e) => e.step === 'deposit')
  const deploy = stepState('deploy_fix', events)

  const scenarioBox = SCENARIO_BOXES[settings.scenario]
  let banner = null
  if (stuck && deploy.status === 'pending') {
    banner = <BugBanner />
  } else if (stuck) {
    banner = (
      <div className="state-banner">
        <strong>{deploy.status === 'completed' ? 'Fix deployed' : 'Deploying the fix'}</strong>
        <span>
          {deploy.status === 'completed'
            ? "Worker v2 is running the fixed Workflow. The transfer resumes where it stopped on Temporal's next retry, usually within a minute."
            : 'Stopping Worker v1 and starting Worker v2 with the fixed Workflow. Watch the Workers list below.'}
        </span>
      </div>
    )
  } else if (approval.status === 'waiting' && approval.last) {
    banner = <ApprovalBanner transferId={approval.last.transfer_id} />
  } else if (compensating && !finalStatus) {
    banner = (
      <div className="state-banner">
        <strong>Compensating</strong>
        <span>The deposit failed, so the Workflow is reversing the withdrawal.</span>
      </div>
    )
  } else if (scenarioBox && !finalStatus && !(bugScenario && deploy.status !== 'pending')) {
    // Shown as soon as the scenario is selected, so the audience knows what's about to happen.
    banner = (
      <div className="state-banner">
        <strong>{scenarioBox.title}</strong>
        <span>{scenarioBox.text}</span>
      </div>
    )
  } else if (finalStatus === 'reversed') {
    banner = (
      <div className="state-banner is-error">
        <strong>Transfer failed · withdrawal reversed</strong>
        <span>The funds are back in the source account.</span>
      </div>
    )
  } else if (finalStatus === 'timed_out') {
    banner = (
      <div className="state-banner is-error">
        <strong>Transfer timed out</strong>
        <span>The Workflow execution timeout closed it before it finished.</span>
      </div>
    )
  } else if (finalStatus === 'failed' && approval.status === 'failed') {
    banner = (
      <div className="state-banner is-error">
        <strong>Transfer failed · not approved</strong>
        <span>
          The Workflow fails with ApprovalDenied when a bank employee denies it, or ApprovalTimeout when
          the approval window closes. No money moved.
        </span>
      </div>
    )
  } else if (finalStatus === 'failed') {
    banner = (
      <div className="state-banner is-error">
        <strong>Transfer failed</strong>
      </div>
    )
  }

  return (
    <BackstagePanel
      steps={steps}
      title="Behind the scenes"
      subtitle="Temporal Workflow"
      empty="Start a transfer to see what happens behind the scenes"
      workflowId={workflowId}
      executionUrl={executionUrl}
      banner={banner}
    >
      {/* The Workers explain how the fix arrives, so they show once it's deployed. */}
      {bugScenario && deploy.status !== 'pending' && <BugWorkers finished={finalStatus !== null} />}
      {compensationSteps.length > 0 && (
        <div className="grid gap-2">
          <p className="eyebrow">Compensation (saga)</p>
          <StepList steps={compensationSteps} />
        </div>
      )}
      <div className="legend" aria-hidden="true">
        {LEGEND.map((status) => (
          <span key={status} data-status={status}>
            <i className="status-dot" />
            {status === 'active' ? 'Running' : status}
          </span>
        ))}
      </div>
    </BackstagePanel>
  )
}

/** Sends the approval Signal from right here, so the presenter needn't switch to Bank Operations. */
function ApprovalBanner({ transferId }: { transferId: string }) {
  type Decision = 'approve' | 'deny'
  const [state, setState] = useState<'idle' | 'sending' | 'sent' | 'error'>('idle')
  const [decision, setDecision] = useState<Decision | null>(null)

  // Both buttons call the same endpoints as the Bank operations tab, which Signal the Workflow.
  const decide = async (action: Decision) => {
    setDecision(action)
    setState('sending')
    try {
      const res = await fetch(`/api/bank/${action}/${transferId}`, { method: 'POST' })
      setState(res.ok ? 'sent' : 'error')
    } catch {
      setState('error')
    }
  }

  const busy = state === 'sending' || state === 'sent'
  const label = (action: Decision, idle: string, sent: string) =>
    decision !== action ? idle : state === 'sent' ? sent : state === 'sending' ? 'Sending…' : idle

  return (
    <div className="state-banner">
      <strong>Waiting for approval</strong>
      <span>
        {state === 'error'
          ? 'Not ready yet. Try again in a second.'
          : 'A bank employee has 30 seconds to approve or deny. Decide here or on the Bank operations tab.'}
      </span>
      <div className="mt-1 flex gap-3">
        <button type="button" onClick={() => decide('approve')} disabled={busy} className="button small primary green">
          {label('approve', 'Approve', 'Approved')}
        </button>
        <button type="button" onClick={() => decide('deny')} disabled={busy} className="button small secondary ultraviolet">
          {label('deny', 'Deny', 'Denied')}
        </button>
      </div>
    </div>
  )
}

function BugBanner() {
  const [state, setState] = useState<'idle' | 'sending' | 'sent' | 'error'>('idle')

  const deploy = async () => {
    setState('sending')
    try {
      const res = await fetch('/api/bug/deploy-fix', { method: 'POST' })
      setState(res.ok ? 'sent' : 'error')
    } catch {
      setState('error')
    }
  }

  return (
    <div className="state-banner">
      <strong>Transfer stuck on a bug</strong>
      <span>
        {state === 'error'
          ? "Couldn't deploy. Try again in a second."
          : "The Workflow hit a bug right after the withdrawal. It's still running and will wait here until you deploy the fix: a new Workflow implementation, under the same Workflow Type, on a new Worker. No money is lost."}
      </span>
      <div className="mt-1">
        <button
          type="button"
          onClick={deploy}
          disabled={state === 'sending' || state === 'sent'}
          className="button small primary green"
        >
          {state === 'idle' || state === 'error' ? 'Deploy code fix' : 'Deploying…'}
        </button>
      </div>
    </div>
  )
}

interface WorkerReport {
  identity: string
  version: string
  state: 'started' | 'stopped'
}

interface BugStatus {
  task_queue: string
  workers: WorkerReport[]
}

/** The Workers on this browser's Bug in Workflow Task Queue, as the Worker process reports them. */
function BugWorkers({ finished }: { finished: boolean }) {
  const [status, setStatus] = useState<BugStatus | null>(null)

  useEffect(() => {
    let live = true
    const load = () =>
      fetch('/api/bug/workers')
        .then((r) => (r.ok ? r.json() : null))
        .then((s) => live && setStatus(s))
        .catch(() => {})
    load()
    // Poll while the transfer runs; once it's over, one last read is enough.
    const timer = finished ? undefined : setInterval(load, 2000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [finished])

  if (!status) return null
  return (
    <div className="grid gap-2" aria-live="polite">
      <p className="eyebrow">Workers on Task Queue</p>
      {/* Task Queue names are case-sensitive, so this one isn't upper-cased like the eyebrow. */}
      <p className="font-mono text-sm">{status.task_queue}</p>
      {status.workers.length === 0 ? (
        <p className="muted">Waiting for a Worker to start polling…</p>
      ) : (
        <ul className="grid gap-1">
          {status.workers.map((w) => (
            <li key={w.identity} className="flex items-center justify-between gap-3">
              <span className="font-mono text-sm">
                Worker {w.version} {w.version === 'v2' ? '(fixed)' : '(bug)'}
              </span>
              <span className="status-badge" data-status={w.state === 'started' ? 'completed' : 'skipped'}>
                {w.state === 'started' ? 'Polling' : 'Stopped'}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
