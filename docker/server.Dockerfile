# The banking demo's server: the SPA and the browser API on 8000, the Worker's
# callbacks on 8001. Build from the repository root.

FROM node:26-slim AS frontend
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ .
RUN npm run build

# The build above has already type-checked; this adds the linter: `make test`
FROM frontend AS frontend-test
RUN npm run lint

FROM golang:1.27.5-alpine3.25 AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ .
COPY --from=frontend /app/dist ./web/spa
# The build cache keeps the rebuild after a save in `make dev` quick.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server .

# The race detector needs cgo, which the Alpine image lacks: `make test`
FROM golang:1.27.5-trixie AS test
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ .
RUN go vet ./... && go test -race ./...

FROM alpine:3.25.1
# ca-certificates verifies Temporal Cloud's TLS certificate.
RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 server
COPY --from=build /server /server

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
USER 10001
EXPOSE 8000 8001
CMD ["/server"]
