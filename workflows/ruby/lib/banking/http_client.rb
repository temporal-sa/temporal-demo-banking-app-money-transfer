# frozen_string_literal: true

require 'json'
require 'net/http'
require 'timeout'
require 'uri'

module Banking
  # A JSON-over-HTTP client for one base URL. It keeps open connections for
  # reuse, and it is safe to share between Activity threads.
  class HttpClient
    # The most of a reply that is read. Anything past it is dropped, as Go's
    # io.LimitReader does.
    MAX_REPLY_BYTES = 1 << 20

    # How many open connections are kept for reuse.
    MAX_IDLE_CONNECTIONS = 64

    Reply = Struct.new(:status, :body)

    # The reply was bigger than MAX_REPLY_BYTES. It carries what was read.
    class ReplyTooLarge < StandardError
      attr_reader :reply

      def initialize(reply)
        super('Reply too large')
        @reply = reply
      end
    end

    # The whole call took longer than the timeout.
    class TimeoutError < Timeout::Error; end

    # timeout bounds one whole call, connection and body included, in seconds.
    def initialize(base_url, timeout)
      @base_url = base_url.chomp('/')
      @uri = URI(@base_url)
      @timeout = timeout
      @idle = []
      @lock = Mutex.new
    end

    # Sends a request with an optional JSON body. Raises on a network error or
    # a timeout; any HTTP status is returned.
    def request(method, path, body = nil)
      http = checkout
      reusable = false
      begin
        request = new_request(method, path, body)
        reply = Timeout.timeout(@timeout, TimeoutError, "the call took longer than #{@timeout} s") do
          perform(http, request)
        end
        reusable = true
        reply
      rescue ReplyTooLarge => e
        e.reply
      ensure
        # A connection left mid-reply, by an error, a timeout or an Activity
        # cancellation, can't be used again.
        reusable ? checkin(http) : discard(http)
      end
    end

    # Closes the idle connections.
    def close
      connections = @lock.synchronize { @idle.slice!(0..) }
      connections.each { |http| discard(http) }
    end

    private

    def new_request(method, path, body)
      request = Net::HTTP.const_get(method.to_s.capitalize).new(URI("#{@base_url}#{path}"))
      request['Accept'] = 'application/json'
      unless body.nil?
        request['Content-Type'] = 'application/json'
        request.body = JSON.generate(body)
      end
      request
    end

    def perform(http, request)
      http.start unless http.started?
      reply = nil
      http.request(request) do |response|
        body = +''
        response.read_body do |chunk|
          body << chunk
          next if body.bytesize <= MAX_REPLY_BYTES

          raise ReplyTooLarge, Reply.new(response.code.to_i, body.byteslice(0, MAX_REPLY_BYTES))
        end
        reply = Reply.new(response.code.to_i, body)
      end
      reply
    end

    def checkout
      @lock.synchronize { @idle.pop } || new_connection
    end

    def checkin(http)
      kept = @lock.synchronize do
        next false if @idle.size >= MAX_IDLE_CONNECTIONS

        @idle.push(http)
        true
      end
      discard(http) unless kept
    end

    def discard(http)
      http.finish if http.started?
    rescue StandardError
      nil
    end

    def new_connection
      http = Net::HTTP.new(@uri.host, @uri.port)
      http.use_ssl = @uri.scheme == 'https'
      http.open_timeout = @timeout
      http.read_timeout = @timeout
      http.write_timeout = @timeout
      http
    end
  end
end
