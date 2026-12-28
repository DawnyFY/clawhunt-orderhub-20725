#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TMP_BIN="$(mktemp -d)"
cleanup() {
  local pids=("${INV_PID:-}" "${ORD_PID:-}" "${GW_PID:-}")
  for pid in "${pids[@]}"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
    fi
  done
  rm -rf "$TMP_BIN"
}
trap cleanup EXIT INT TERM

go build -o "$TMP_BIN/inventory" ./cmd/inventory
go build -o "$TMP_BIN/order" ./cmd/order
go build -o "$TMP_BIN/gateway" ./cmd/gateway

PORT=18082 SEED_FILE="$ROOT_DIR/data/inventory_seed.json" "$TMP_BIN/inventory" &
INV_PID=$!
PORT=18081 SEED_FILE="$ROOT_DIR/data/orders_seed.json" INVENTORY_BASE_URL="http://127.0.0.1:18082" UPSTREAM_TIMEOUT_MS=1500 "$TMP_BIN/order" &
ORD_PID=$!
PORT=18080 ORDER_BASE_URL="http://127.0.0.1:18081" INVENTORY_BASE_URL="http://127.0.0.1:18082" UPSTREAM_TIMEOUT_MS=1500 "$TMP_BIN/gateway" &
GW_PID=$!

echo "OrderHub running: gateway=http://127.0.0.1:18080 order=http://127.0.0.1:18081 inventory=http://127.0.0.1:18082"
wait
