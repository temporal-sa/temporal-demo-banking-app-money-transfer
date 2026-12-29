# frozen_string_literal: true

require 'temporalio/error'
require 'temporalio/search_attributes'
require 'temporalio/workflow'
require 'timeout'

require_relative 'activities'
require_relative 'workflow_helpers'

module Banking
  # Moves money from one account to another. Every scenario but Bug in
  # Workflow runs it: the bank decides whether a step fails.
  class AccountTransferWorkflow < Temporalio::Workflow::Definition
    # This demo uses Temporal's default Retry Policy: https://docs.temporal.io/encyclopedia/retry-policies
    # Settings: approval limit
    include TransferSteps

    ApplicationError = Temporalio::Error::ApplicationError

    APPROVAL_LIMIT = 1_000
    APPROVAL_SECONDS = 30

    STEP = Temporalio::SearchAttributes::Key.new('Step', Temporalio::SearchAttributes::IndexedValueType::KEYWORD)

    def execute(input)
      idempotency_key = Workflow.random.uuid

      # Validate
      set_step('Validate') # Sets the Step Search Attribute for Temporal Advanced Visibility
      execute_activity(Activities::Validate, input)

      # Large transfers wait for a bank employee's approval, before any money moves
      if input['amount'] > APPROVAL_LIMIT
        set_step('Approval')
        execute_activity(Activities::RegisterApproval, input)
        begin
          Workflow.timeout(APPROVAL_SECONDS) { Workflow.wait_condition { !@approved.nil? } }
        rescue Timeout::Error
          execute_activity(Activities::RemoveApproval)
          message = "Approval not received within #{APPROVAL_SECONDS} seconds"
          raise ApplicationError.new(message, type: 'ApprovalTimeout', non_retryable: true)
        end
        unless @approved
          raise ApplicationError.new('Transfer denied by a bank employee', type: 'ApprovalDenied', non_retryable: true)
        end
      end

      # Withdraw
      set_step('Withdraw')
      withdrawal = execute_activity(Activities::Withdraw, BankRequest.withdrawal(input, idempotency_key))

      # Deposit, and undo the withdrawal if it fails for good
      set_step('Deposit')
      begin
        deposit = execute_activity(Activities::Deposit, BankRequest.deposit(input, idempotency_key))
      rescue Temporalio::Error::ActivityError => e
        raise if Temporalio::Error.canceled?(e)

        execute_activity(Activities::UndoWithdraw, withdrawal)
        raise ApplicationError.new(reason(e), type: 'DepositFailed', non_retryable: true)
      end

      # Send notification
      result = { 'withdrawalId' => withdrawal['confirmationId'], 'depositId' => deposit['confirmationId'] }
      set_step('Send notification')
      execute_activity(Activities::SendNotification, result)
      result
    end

    # A bank employee's decision arrives as a Signal. Helpers, including set_step, are below.
    def initialize
      super
      @approved = nil # nil until a bank employee decides
    end

    workflow_signal name: 'approveTransfer'
    def approve_transfer
      @approved = true
    end

    workflow_signal name: 'denyTransfer'
    def deny_transfer
      @approved = false
    end

    private

    def set_step(step)
      Workflow.upsert_search_attributes(STEP.value_set(step))
    end

    def reason(err)
      err.cause.is_a?(ApplicationError) ? err.cause.message : err.message
    end
  end
end
