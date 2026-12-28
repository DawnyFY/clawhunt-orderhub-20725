FROM golang:1.23-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 go build -o /out/inventory ./cmd/inventory \
 && CGO_ENABLED=0 go build -o /out/order ./cmd/order \
 && CGO_ENABLED=0 go build -o /out/gateway ./cmd/gateway

FROM alpine:3.20

RUN adduser -D -H -u 10001 appuser
WORKDIR /app
COPY --from=builder /out/inventory /usr/local/bin/inventory
COPY --from=builder /out/order /usr/local/bin/order
COPY --from=builder /out/gateway /usr/local/bin/gateway
COPY data ./data

USER appuser
