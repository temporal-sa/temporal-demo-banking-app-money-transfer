# frozen_string_literal: true

# Runs the money transfer Workflows and Activities.

require 'bundler/setup'
require 'logger'
require 'temporalio/cancellation'
require 'temporalio/client'
require 'temporalio/converters/data_converter'
require 'temporalio/env_config'
require 'temporalio/worker'

require_relative 'lib/banking/account_transfer_workflow'
require_relative 'lib/banking/activities'
require_relative 'lib/banking/backend_client'
require_relative 'lib/banking/bank_client'
require_relative 'lib/banking/bug_worker_manager'
require_relative 'lib/banking/codec'
require_relative 'lib/banking/settings'

# How long in-flight Activities get to finish on shutdown, in seconds. Under
# Docker's 10-second stop grace period, with time left to close the clients.
SHUTDOWN_SECONDS = 8

$stdout.sync = true
logger = Logger.new($stdout)

task_queue = ENV.fetch('TEMPORAL_TASK_QUEUE', '').then { |queue| queue.empty? ? Banking::TASK_QUEUE : queue }

# Environment only: a developer's default CLI profile may point at a real Cloud
# namespace.
positional, options = Temporalio::EnvConfig::ClientConfig.load_client_connect_options(disable_file: true)
address, namespace = positional

worker_options = {}
if Banking::EncryptionCodec.enabled?
  puts 'Encrypting payloads'
  options[:data_converter] = Temporalio::Converters::DataConverter.new(payload_codec: Banking::EncryptionCodec.new)
  # Workflows run on threads here, which can't call the codec themselves.
  worker_options[:workflow_payload_codec_thread_pool] = Temporalio::Worker::ThreadPool.default
end

client = Temporalio::Client.connect(address || 'localhost:7233', namespace || 'default', **options, logger:)

backend_url = ENV.fetch('BANKING_BACKEND_URL', '')
backend = Banking::BackendClient.new(backend_url, logger:)
bank = Banking::BankClient.new(backend_url)
activities = Banking::Activities.all(backend, bank)

# The main Worker runs every scenario but Bug in Workflow, on the shared queue.
worker = Temporalio::Worker.new(
  client:,
  task_queue:,
  workflows: [Banking::AccountTransferWorkflow],
  activities:,
  graceful_shutdown_period: SHUTDOWN_SECONDS,
  **worker_options
)
# Bug in Workflow runs on each browser's own queue, with its own Worker.
bug_workers = Banking::BugWorkerManager.new(client, activities, backend, logger:, worker_options:)

# On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and give
# in-flight Activities up to graceful_shutdown_period to finish. A second
# Ctrl-C quits at once, without waiting for the Workers.
stop = Thread::Queue.new
stopping = false
%w[INT TERM].each do |signal|
  Signal.trap(signal) do
    exit!(130) if stopping && signal == 'INT'
    stopping = true
    stop.push(signal)
  end
end

cancellation, cancel = Temporalio::Cancellation.new
main = Thread.new do
  worker.run(cancellation:)
ensure
  # If the main Worker fails, stop the Bug in Workflow Workers as well.
  stop.push(:main_worker_stopped)
end
bug_worker_thread = Thread.new { bug_workers.run }
puts "Ruby worker started, listening on task queue: #{task_queue}"

stop.pop
# The main Worker and the Bug in Workflow Workers stop at the same time, so the
# whole shutdown fits in Docker's 10-second stop grace period.
cancel.call
bug_workers.stop
bug_worker_thread.join
begin
  main.join
ensure
  backend.close
  bank.close
end
