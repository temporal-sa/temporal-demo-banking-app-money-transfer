FROM golang:1.26-alpine AS build

WORKDIR /app
COPY workflows/go/go.mod workflows/go/go.sum ./
RUN go mod download
COPY workflows/go/ .
RUN CGO_ENABLED=0 go build -o /worker .

FROM alpine:3.22
# ca-certificates verifies Temporal Cloud's TLS certificate.
RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 worker
COPY --from=build /worker /worker

# A numeric UID lets Kubernetes' runAsNonRoot check it without a lookup.
USER 10001
CMD ["/worker"]
