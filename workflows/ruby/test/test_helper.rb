# frozen_string_literal: true

# Test helpers: a fake API and bank on a free port, and a wait loop.

require 'json'
require 'minitest/autorun'
require 'socket'

$LOAD_PATH.unshift(File.expand_path('../lib', __dir__))

SMALL = { 'amount' => 100, 'fromAccount' => 'ACC-001', 'toAccount' => 'ACC-002' }.freeze
LARGE = { 'amount' => 1_500, 'fromAccount' => 'ACC-001', 'toAccount' => 'ACC-002' }.freeze

Callback = Struct.new(:method, :path, :body)

# An HTTP/1.1 server on a free port that keeps every request and answers with
# its handler. The handler gets a Callback and returns [status, body], or nil
# to never answer.
class FakeServer
  attr_reader :url

  def initialize(&handler)
    @handler = handler
    @calls = []
    @connections = 0
    @lock = Mutex.new
    @threads = []
    @server = TCPServer.new('127.0.0.1', 0)
    @url = "http://127.0.0.1:#{@server.addr[1]}"
    @acceptor = Thread.new { accept_loop }
  end

  def calls
    @lock.synchronize { @calls.dup }
  end

  # How many TCP connections clients opened.
  def connections
    @lock.synchronize { @connections }
  end

  def close
    @acceptor.kill
    @server.close
    @lock.synchronize { @threads.dup }.each(&:kill)
  end

  private

  def accept_loop
    loop do
      socket = @server.accept
      @lock.synchronize do
        @connections += 1
        @threads << Thread.new { serve(socket) }
      end
    end
  rescue IOError, SystemCallError
    nil
  end

  def serve(socket)
    loop do
      request_line = socket.gets or break
      method, path = request_line.split
      length = 0
      while (line = socket.gets) && line != "\r\n"
        name, value = line.split(':', 2)
        length = value.strip.to_i if name.casecmp?('content-length')
      end
      call = Callback.new(method, path, length.positive? ? socket.read(length) : '')
      @lock.synchronize { @calls << call }
      reply = @handler.call(call)
      sleep if reply.nil? # Hangs until the client gives up or the server closes.
      status, body = reply
      socket.write("HTTP/1.1 #{status} X\r\nContent-Type: application/json\r\n" \
                   "Content-Length: #{body.bytesize}\r\n\r\n#{body}")
    end
  rescue IOError, SystemCallError
    nil
  ensure
    socket.close
  end
end

# A stand-in for the app's server: it plays the bank, failing deposits with 422
# when deposit_fails is set, and answers every other call with 200.
def fake_api(deposit_fails: false)
  FakeServer.new do |call|
    if deposit_fails && call.path.start_with?('/api/internal/bank/deposit/')
      [422, '{"detail":"Account is invalid"}']
    elsif call.path.start_with?('/api/internal/bank/')
      [200, '{"status":"ok","confirmation_id":"CONF-1"}']
    else
      [200, '{"ok":true}']
    end
  end
end

# Waits until the block returns true, or fails after timeout seconds.
def wait_for(what, timeout: 30)
  deadline = Process.clock_gettime(Process::CLOCK_MONOTONIC) + timeout
  until yield
    raise Minitest::Assertion, "Timed out waiting for #{what}" if Process.clock_gettime(Process::CLOCK_MONOTONIC) > deadline

    sleep 0.1
  end
end

# The step events and bank calls in a list of callbacks, counted: what a step
# that ran again would repeat.
def steps_run(calls)
  calls.each_with_object(Hash.new(0)) do |call, ran|
    if call.path == '/api/internal/events'
      event = JSON.parse(call.body)
      ran[event['step']] += 1 if event['status'] == 'running'
    end
    bank = call.path.match(%r{\A/api/internal/bank/([^/]+)/})
    ran["bank #{bank[1]}"] += 1 if bank
  end
end

def monotonic
  Process.clock_gettime(Process::CLOCK_MONOTONIC)
end
