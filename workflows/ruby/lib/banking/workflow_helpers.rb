# frozen_string_literal: true

require 'temporalio/workflow'

require_relative 'settings'

module Banking
  # What every transfer Workflow shares: one way to run an Activity, and the
  # Workflow alias the Workflows that include it use.
  module TransferSteps
    Workflow = Temporalio::Workflow

    private

    # Runs an Activity with ACTIVITY_OPTIONS, so each call sets no options of its own.
    def execute_activity(type, *args)
      Workflow.execute_activity(type, *args, **ACTIVITY_OPTIONS)
    end
  end

  # The requests sent to the bank for each side of a transfer.
  module BankRequest
    # Takes the amount out of the sending account.
    def self.withdrawal(input, idempotency_key)
      { 'account' => input['fromAccount'], 'amount' => input['amount'], 'idempotencyKey' => idempotency_key }
    end

    # Puts the amount in the receiving account.
    def self.deposit(input, idempotency_key)
      { 'account' => input['toAccount'], 'amount' => input['amount'], 'idempotencyKey' => idempotency_key }
    end
  end
end
