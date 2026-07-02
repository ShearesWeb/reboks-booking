#!/usr/bin/env bash
# Apply the facilities reconcile plan (mirrors intranet/scripts/apply-data.sh, one dataset).
set -euo pipefail

ENV="${ENV:-}"
HOST="${DB_HOST:-}"
PORT="${DB_PORT:-5432}"
USER="${DB_USER:-postgres}"
PASSWORD="${DB_PASSWORD:-}"
DBNAME="${DB_NAME:-postgres}"
DATA_DIR="${DATA_DIR:-config/facilities}"

usage() { echo "usage: ENV=qa DB_HOST=.. DB_PASSWORD=.. $0" >&2; exit 2; }
[ -n "$ENV" ] && [ -n "$HOST" ] && [ -n "$PASSWORD" ] || usage

go run ./cmd/apply-facilities \
  --host "$HOST" --port "$PORT" --user "$USER" --password "$PASSWORD" \
  --dbname "$DBNAME" --env "$ENV" --data-dir "$DATA_DIR"
