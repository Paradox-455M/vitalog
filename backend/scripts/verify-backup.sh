#!/usr/bin/env bash
# Smoke-tests the DATABASE_URL connection by running a schema-only pg_dump.
# Exits 0 on success, non-zero on failure.
# Usage: DATABASE_URL=<url> ./scripts/verify-backup.sh
set -euo pipefail

if [ -z "${DATABASE_URL:-}" ]; then
  echo "ERROR: DATABASE_URL is not set" >&2
  exit 1
fi

echo "Verifying database connectivity via pg_dump..."
pg_dump "$DATABASE_URL" --schema-only --no-password -f /dev/null
echo "OK: database is reachable and pg_dump succeeded"
