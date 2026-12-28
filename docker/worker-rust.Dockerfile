FROM rust:1.100.1-slim-bookworm AS base

# temporalio-protos compiles the API protos at build time.
RUN apt-get update \
    && apt-get install -y --no-install-recommends protobuf-compiler libprotobuf-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app

# Dependencies first, built against stand-in sources, so a code change
# doesn't rebuild them.
FROM base AS deps
COPY workflows/rust/Cargo.toml workflows/rust/Cargo.lock ./
RUN mkdir src && echo "fn main() {}" > src/main.rs && touch src/lib.rs \
    && cargo build --release --locked \
    && rm -rf src

FROM deps AS build
COPY workflows/rust/ .
# Newer than the stand-ins, so Cargo rebuilds the Worker itself.
RUN touch src/main.rs src/lib.rs && cargo build --release --locked

# make test: rustfmt, Clippy and the tests. The Workflow tests start Temporal
# dev servers, with the same Temporal CLI the demo runs.
FROM base AS test-deps
RUN rustup component add clippy rustfmt
COPY --from=temporalio/temporal:1.9.1 /usr/local/bin/temporal /usr/local/bin/temporal
ENV TEMPORAL_CLI_PATH=/usr/local/bin/temporal
COPY workflows/rust/Cargo.toml workflows/rust/Cargo.lock ./
RUN mkdir src && echo "fn main() {}" > src/main.rs && touch src/lib.rs \
    && cargo test --locked --no-run \
    && rm -rf src

FROM test-deps AS test
COPY workflows/rust/ .
RUN touch src/main.rs src/lib.rs \
    && cargo fmt --check \
    && cargo clippy --all-targets --locked -- -D warnings \
    && cargo test --locked

FROM debian:12.15-slim
# ca-certificates verifies Temporal Cloud's TLS certificate.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin worker
COPY --from=build /app/target/release/banking-worker /worker

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
USER 10001
CMD ["/worker"]
