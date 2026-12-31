# frozen_string_literal: true

require 'temporalio/activity'
require 'temporalio/error'

require_relative 'backend_client'
require_relative 'bank_client'

module Banking
  # The money transfer Activities. They call the bank, and report each step to
  # the app's server so the browser can show it.
  module Activities
    # The attempt count the browser shows next to a retrying step. Activities
    # themselves have no attempt limit.
    EVENT_MAX_ATTEMPTS = 10

    # Every Activity, to register on a Worker, with the API and bank clients
    # they use.
    def self.all(backend, bank)
      [Validate, Withdraw, Deposit, UndoWithdraw, SendNotification, RegisterApproval, RemoveApproval]
        .map { |activity| activity.new(backend, bank) }
    end

    # What every transfer Activity shares: the clients, injected when the
    # Worker starts, and helpers.
    class Base < Temporalio::Activity::Definition
      def initialize(backend, bank)
        super()
        @backend = backend
        @bank = bank
      end

      private

      def info
        Temporalio::Activity::Context.current.info
      end

      # The transfer's Workflow ID, which every callback to the API carries.
      def workflow_id
        id = info.workflow_id
        if id.nil? || id.empty?
          raise Temporalio::Error::ApplicationError.new('These Activities run only from a transfer Workflow',
                                                        non_retryable: true)
        end
        id
      end

      def attempt
        info.attempt
      end

      # Stands in for work that takes a while. A Worker shutdown interrupts it,
      # as it does an HTTP call. A Workflow cancel doesn't reach these
      # Activities, because they don't heartbeat.
      def pause(seconds)
        sleep(seconds)
      end

      # Reports the bank's refusal to the browser and turns it into an Activity
      # failure. Temporal retries a 5xx, such as an outage, and doesn't retry a
      # 4xx, such as an invalid account, so the Workflow can undo what's done.
      def failed(id, step, attempt, err)
        unless err.retryable?
          @backend.emit(id, step, 'failed', error: err.message)
          return Temporalio::Error::ApplicationError.new(err.message, type: 'BankRejected', non_retryable: true)
        end
        @backend.emit(id, step, 'retrying', attempt:, max_attempts: EVENT_MAX_ATTEMPTS, error: err.message)
        Temporalio::Error::ApplicationError.new(err.message, type: 'BankUnavailable')
      end
    end

    # Checks the transfer.
    class Validate < Base
      def execute(input)
        id = workflow_id
        @backend.emit(id, 'validate', 'running')
        pause(1)
        @backend.emit(id, 'validate', 'completed', detail: "Validated: #{input['fromAccount']} -> #{input['toAccount']}")
        nil
      end
    end

    # Takes the money out of the sending account.
    class Withdraw < Base
      def execute(request)
        id = workflow_id
        @backend.emit(id, 'withdraw', 'running', attempt:, max_attempts: EVENT_MAX_ATTEMPTS)
        begin
          confirmation_id = @bank.withdraw(id, request, attempt)
        rescue BankError => e
          raise failed(id, 'withdraw', attempt, e)
        end
        @backend.emit(id, 'withdraw', 'completed',
                      detail: format('Withdrawn $%<amount>.2f (%<id>s)', amount: request['amount'], id: confirmation_id))
        { 'confirmationId' => confirmation_id }
      end
    end

    # Puts the money in the receiving account.
    class Deposit < Base
      def execute(request)
        id = workflow_id
        @backend.emit(id, 'deposit', 'running', attempt:, max_attempts: EVENT_MAX_ATTEMPTS)
        begin
          confirmation_id = @bank.deposit(id, request, attempt)
        rescue BankError => e
          raise failed(id, 'deposit', attempt, e)
        end
        @backend.emit(id, 'deposit', 'completed',
                      detail: format('Deposited $%<amount>.2f (%<id>s)', amount: request['amount'], id: confirmation_id))
        { 'confirmationId' => confirmation_id }
      end
    end

    # Reverses a withdrawal, given the bank's confirmation for it.
    class UndoWithdraw < Base
      def execute(withdrawal)
        id = workflow_id
        withdrawal_id = withdrawal['confirmationId']
        @backend.emit(id, 'undo_withdraw', 'running')
        begin
          confirmation_id = @bank.undo_withdraw(id, withdrawal_id, attempt)
        rescue BankError => e
          raise failed(id, 'undo_withdraw', attempt, e)
        end
        @backend.emit(id, 'undo_withdraw', 'completed',
                      detail: "Withdrawal #{withdrawal_id} reversed (#{confirmation_id})")
        { 'confirmationId' => confirmation_id }
      end
    end

    # Tells the customer the transfer finished.
    class SendNotification < Base
      def execute(result)
        pause(1)
        @backend.emit(workflow_id, 'send_notification_success', 'completed',
                      detail: "Customer notified: Transfer completed successfully! Confirmation #{result['depositId']}")
        nil
      end
    end

    # Puts the transfer on the Bank Operations tab.
    class RegisterApproval < Base
      def execute(input)
        id = workflow_id
        @backend.emit(id, 'approval_wait', 'running', detail: 'Awaiting bank employee approval...')
        @backend.register_approval(id, input)
        nil
      end
    end

    # Takes the transfer off the Bank Operations tab after a timeout.
    class RemoveApproval < Base
      def execute
        id = workflow_id
        @backend.remove_approval(id)
        @backend.emit(id, 'approval_wait', 'failed', detail: 'Approval timed out — transfer denied automatically')
        nil
      end
    end
  end
end
