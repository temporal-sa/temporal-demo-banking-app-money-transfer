FROM golang:1.27.5-alpine3.25 AS build

WORKDIR /app
COPY workflows/go/go.mod workflows/go/go.sum ./
RUN go mod download
COPY workflows/go/ .
RUN CGO_ENABLED=0 go build -o /worker .

# make test: vet and test. -short skips the tests that start a Temporal dev server.
FROM build AS test
RUN go vet ./... && go test -short ./...

FROM alpine:3.25.1
# ca-certificates verifies Temporal Cloud's TLS certificate.
RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 worker
COPY --from=build /worker /worker

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
USER 10001
CMD ["/worker"]
