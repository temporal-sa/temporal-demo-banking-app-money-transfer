# frozen_string_literal: true

module Banking
  # The Task Queue used when TEMPORAL_TASK_QUEUE is not set.
  TASK_QUEUE = 'MoneyTransfer'

  ACTIVITY_OPTIONS = { start_to_close_timeout: 5 }.freeze
end
