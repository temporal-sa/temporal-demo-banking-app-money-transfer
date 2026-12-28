# frozen_string_literal: true

require 'temporalio/workflow'

require_relative 'activities'
require_relative 'workflow_helpers'

# The Bug in Workflow scenario's Workflow, in two versions that both register
# under the same Workflow Type, each on its own Worker.
module Banking
  # The Workflow Type of the Bug in Workflow scenario. Both versions below run under it.
  BUG_WORKFLOW_TYPE = 'AccountTransferWorkflowRecoverableFailure'

  # SIMULATE_BUG is the bug. To fix it by hand instead, set this to false and
  # restart the Worker: the stuck transfer carries on from where it stopped.
  SIMULATE_BUG = true

  # Version 1 of the Bug in Workflow code, with the bug. Version 2,
  # AccountTransferWorkflowRecoverableFailureFixed, is the fix that "Deploy
  # code fix" runs.
  class AccountTransferWorkflowRecoverableFailure < Temporalio::Workflow::Definition
    include TransferSteps

    workflow_name 'AccountTransferWorkflowRecoverableFailure'

    def execute(input)
      idempotency_key = Workflow.random.uuid

      execute_activity(Activities::Validate, input)
      withdrawal = execute_activity(
        Activities::Withdraw, BankRequest.withdrawal(input, idempotency_key)
      )

      # A plain Ruby exception fails the Workflow Task, not the Workflow, so
      # the transfer stays Running and Temporal retries the task until the code is fixed.
      raise 'Simulated bug - fix me!' if SIMULATE_BUG

      deposit = execute_activity(
        Activities::Deposit, BankRequest.deposit(input, idempotency_key)
      )
      result = { 'withdrawalId' => withdrawal['confirmationId'],
                 'depositId' => deposit['confirmationId'] }
      execute_activity(Activities::SendNotification, result)
      result
    end
  end

  # Version 2 of the Bug in Workflow code: the same Workflow with the bug
  # removed. "Deploy code fix" runs it in a new Worker on the stuck transfer's
  # Task Queue. The new Worker replays the transfer's history (validate,
  # withdraw), which matches this code, and carries on with the deposit.
  class AccountTransferWorkflowRecoverableFailureFixed < Temporalio::Workflow::Definition
    include TransferSteps

    workflow_name 'AccountTransferWorkflowRecoverableFailure'

    def execute(input)
      idempotency_key = Workflow.random.uuid

      execute_activity(Activities::Validate, input)
      withdrawal = execute_activity(
        Activities::Withdraw, BankRequest.withdrawal(input, idempotency_key)
      )

      deposit = execute_activity(
        Activities::Deposit, BankRequest.deposit(input, idempotency_key)
      )
      result = { 'withdrawalId' => withdrawal['confirmationId'],
                 'depositId' => deposit['confirmationId'] }
      execute_activity(Activities::SendNotification, result)
      result
    end
  end
end
