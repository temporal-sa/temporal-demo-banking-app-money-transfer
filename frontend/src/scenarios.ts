import type { TransferScenario } from './types'

export const SCENARIOS: {
  value: TransferScenario
  label: string
  description: string
}[] = [
  {
    value: 'happy_path',
    label: 'Happy Path',
    description: 'Standard transfer — everything succeeds',
  },
  {
    value: 'advanced_visibility',
    label: 'Advanced Visibility',
    description: 'Find transfers by their current step with a search attribute',
  },
  {
    value: 'human_in_the_loop',
    label: 'Human-in-the-Loop',
    description: 'Transfers over $1,000 wait up to 30s for a bank employee to approve',
  },
  {
    value: 'api_downtime',
    label: 'API Downtime',
    description: 'The withdraw API fails 4 times, then Temporal\'s retries get through',
  },
  {
    value: 'bug_in_workflow',
    label: 'Bug in Workflow',
    description: 'A bug pauses the transfer until you deploy a fix',
  },
  {
    value: 'invalid_account',
    label: 'Invalid Account',
    description: 'The deposit is refused for good, so the withdrawal is undone',
  },
]

/** The Workflow asks a bank employee to approve transfers over this amount. */
export const APPROVAL_LIMIT = 1000

/**
 * The transfer the form starts with for each scenario. Human-in-the-Loop needs an
 * amount over the approval limit; Invalid Account sends to the invalid test account.
 */
export function sampleTransfer(scenario: TransferScenario) {
  return {
    fromAccount: 'ACC-001',
    toAccount: scenario === 'invalid_account' ? 'ACC-999' : 'ACC-002',
    amount: scenario === 'human_in_the_loop' ? '1500' : '100',
  }
}
