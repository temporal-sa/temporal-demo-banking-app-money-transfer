FROM python:3.13-slim AS base

WORKDIR /app

# Install uv
COPY --from=ghcr.io/astral-sh/uv:latest /uv /usr/local/bin/uv

# Copy the workspace root and the Worker package
COPY pyproject.toml uv.lock ./
COPY workflows/python/ workflows/python/

# Lints the Worker with the workspace's dev dependencies: `make test`
FROM base AS test
RUN uv sync --frozen --all-packages \
    && uv run --frozen ruff check workflows/python

FROM base

# Install dependencies
RUN uv sync --frozen --no-dev

# BANKING_BACKEND_URL is set in docker-compose.yml
CMD ["uv", "run", "--package", "banking-demo-workflows", "worker"]
