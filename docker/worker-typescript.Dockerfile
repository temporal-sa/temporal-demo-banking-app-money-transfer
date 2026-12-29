FROM node:26-slim AS build

WORKDIR /app
COPY workflows/typescript/package.json workflows/typescript/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY workflows/typescript/ .
RUN npm run build

# make test: type-check and run the tests. The test environment downloads
# Temporal's test server and dev server over HTTPS, so it needs ca-certificates.
FROM build AS test
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
RUN npm test

FROM build AS runtime-deps
RUN npm prune --omit=dev

FROM node:26-slim
# ca-certificates verifies Temporal Cloud's TLS certificate.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=runtime-deps /app/lib ./lib
COPY --from=runtime-deps /app/node_modules ./node_modules
COPY --from=runtime-deps /app/package.json .

# The image's unprivileged user, by number so Kubernetes' runAsNonRoot can check it.
USER 1000
CMD ["node", "lib/worker.js"]
