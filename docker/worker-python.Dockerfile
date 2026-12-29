FROM python:3.15-slim AS base

WORKDIR /app

# Install uv
COPY --from=ghcr.io/astral-sh/uv:0.14.0 /uv /usr/local/bin/uv

# Copy the workspace root and the Worker package
COPY pyproject.toml uv.lock ./
COPY workflows/python/ workflows/python/

# make test: lint the Worker and run its tests, with the workspace's dev
# dependencies. The tests download Temporal's test server and dev server.
FROM base AS test
RUN uv sync --frozen --all-packages
RUN uv run --frozen ruff check workflows/python \
    && uv run --frozen --package banking-demo-workflows pytest workflows/python/tests

FROM base

# Install the Worker's dependencies now, so the container starts without
# downloading them. UV_NO_DEV keeps `uv run` from adding the test tools.
ENV UV_FROZEN=1 \
    UV_NO_DEV=1 \
    PYTHONUNBUFFERED=1
RUN uv sync --package banking-demo-workflows

# Run as a non-root user. It owns /app, so `uv run` (the codec server's
# command) can check the environment.
RUN useradd --uid 10001 --create-home --shell /usr/sbin/nologin app \
    && chown -R 10001:10001 /app
USER 10001

# Run the Worker directly, not through uv, so it gets SIGTERM from `docker stop`.
# BANKING_BACKEND_URL is set in docker-compose.yml
CMD ["/app/.venv/bin/worker"]
