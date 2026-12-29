# frozen_string_literal: true

require 'json'
require 'net/http'
require 'openssl'
require 'socket'

require_relative 'http_client'

module Banking
  # The bank refusing a call. A 5xx, such as an outage, is worth retrying; a
  # 4xx, such as an invalid account, will fail again.
  class BankError < StandardError
    attr_reader :status

    def initialize(status, message)
      super(message)
      @status = status
    end

    # Whether the same call may work later: an outage, a timeout or a rate
    # limit.
    def retryable?
      status >= 500 || [408, 429].include?(status)
    end
  end

  # Calls the bank's withdraw and deposit API. In this demo, the app's server
  # plays the bank. With no URL, every call fails as an outage.
  class BankClient
    # Bounds one call to the bank, in seconds. The fake bank takes about a
    # second. With a callback to the API before and after it (up to
    # BackendClient::CALLBACK_TIMEOUT each), a hung bank still fails the
    # Activity inside its 5 s StartToClose timeout, so the Activity reports the
    # failure itself.
    BANK_TIMEOUT = 2.5

    # Errors that mean the bank couldn't be reached. An Activity cancellation
    # isn't one of them, so it still stops the call.
    UNREACHABLE = [
      Timeout::Error, SocketError, SystemCallError, IOError, OpenSSL::SSL::SSLError,
      Net::HTTPBadResponse, Net::ProtocolError
    ].freeze

    def initialize(base_url)
      @base_url = base_url.chomp('/')
      @http = HttpClient.new(@base_url, BANK_TIMEOUT)
    end

    # Takes the amount out of the request's account and returns the bank's
    # confirmation ID.
    def withdraw(transfer_id, request, attempt)
      call('withdraw', transfer_id, {
             account: request['account'], amount: request['amount'],
             idempotency_key: request['idempotencyKey'], attempt:
           })
    end

    # Puts the amount in the request's account and returns the bank's
    # confirmation ID.
    def deposit(transfer_id, request, attempt)
      call('deposit', transfer_id, {
             account: request['account'], amount: request['amount'],
             idempotency_key: request['idempotencyKey'], attempt:
           })
    end

    # Reverses the withdrawal with this confirmation ID and returns the bank's
    # confirmation ID for the reversal.
    def undo_withdraw(transfer_id, withdrawal_id, attempt)
      # The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
      call('undo-withdraw', transfer_id, { withdrawal_id:, idempotency_key: withdrawal_id, attempt: })
    end

    def close
      @http.close
    end

    private

    def call(operation, transfer_id, body)
      raise BankError.new(503, "BANKING_BACKEND_URL isn't set, so the bank can't be reached") if @base_url.empty?

      begin
        response = @http.request(:post, "/api/internal/bank/#{operation}/#{transfer_id}", body)
      rescue *UNREACHABLE => e
        raise BankError.new(503, "The bank can't be reached: #{e.message}")
      end

      # The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
      reply = parse(response.body)
      if response.status >= 400
        message = reply['detail'].to_s
        raise BankError.new(response.status, message.empty? ? "The bank refused the #{operation}" : message)
      end
      confirmation_id = reply['confirmation_id'].to_s
      # Without the ID, a later undo couldn't name the withdrawal.
      raise BankError.new(502, "The bank's reply had no confirmation ID") if confirmation_id.empty?

      confirmation_id
    end

    def parse(body)
      reply = JSON.parse(body)
      reply.is_a?(Hash) ? reply : {}
    rescue JSON::ParserError
      {}
    end
  end
end
