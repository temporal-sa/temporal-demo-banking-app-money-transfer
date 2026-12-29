FROM ruby:4.0.10-slim AS gems

# json, pulled in by temporalio, compiles a native extension.
RUN apt-get update \
    && apt-get install -y --no-install-recommends build-essential \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
ENV BUNDLE_FROZEN=1
COPY workflows/ruby/Gemfile workflows/ruby/Gemfile.lock ./
RUN BUNDLE_WITHOUT=test bundle install

# make test: run the Worker's tests with the test gems. The tests download
# Temporal's test server and dev server.
FROM gems AS test
RUN bundle install
# Download both servers in their own layer, so a code change doesn't fetch them again.
RUN bundle exec ruby -e "require 'temporalio/testing'; \
    Temporalio::Testing::WorkflowEnvironment.start_time_skipping {}; \
    Temporalio::Testing::WorkflowEnvironment.start_local {}"
COPY workflows/ruby/ .
RUN bundle exec rake test

FROM ruby:4.0.10-slim

WORKDIR /app
ENV BUNDLE_FROZEN=1 \
    BUNDLE_WITHOUT=test
COPY --from=gems /usr/local/bundle/ /usr/local/bundle/
# Only what the Worker runs: no tests or saved histories.
COPY workflows/ruby/Gemfile workflows/ruby/Gemfile.lock workflows/ruby/worker.rb ./
COPY workflows/ruby/lib/ lib/

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
RUN useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin app
USER 10001

# Run Ruby directly, not through bundle exec, so it gets SIGTERM from
# `docker stop`. worker.rb loads the bundle itself.
# BANKING_BACKEND_URL is set in docker-compose.yml
CMD ["ruby", "worker.rb"]
