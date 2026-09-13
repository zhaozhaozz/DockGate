#!/usr/bin/env bash
# Ship a change set: run checks, commit everything, and redeploy the local
# Compose stack with the commit hash stamped into the image version.
#
#   scripts/ship.sh "commit message"      # commit + redeploy
#   scripts/ship.sh                       # redeploy only (fails if uncommitted changes exist)
set -euo pipefail
cd "$(dirname "$0")/.."
msg="${1:-}"

go vet ./... && go test ./... >/dev/null && echo "go checks ok"
if [ -d web/node_modules ]; then (cd web && npx tsc -b) && echo "web type check ok"; fi

if [ -n "$(git status --porcelain)" ]; then
  [ -n "$msg" ] || { echo "uncommitted changes but no commit message given"; git status --short; exit 2; }
  git add -A
  if git diff --cached --stat | grep -qE '\bBin\b|\.db(-wal|-shm)?\b'; then
    echo "refusing to commit binary or database files:"; git diff --cached --stat | grep -E '\bBin\b|\.db'; exit 1
  fi
  git commit -q -m "$msg"
  echo "committed $(git rev-parse --short HEAD)"
else
  echo "nothing to commit"
fi

set -a; [ -f .env ] && . ./.env; set +a
export DOCKGATE_VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
docker compose up -d --build 2>&1 | grep -E 'Built|Started|Recreated|Running|ERROR|error' || true
for i in $(seq 1 30); do
  if out=$(curl -sf "http://127.0.0.1:${DOCKGATE_PORT:-27180}/api/health" 2>/dev/null); then echo "deployed: $out"; exit 0; fi
  sleep 0.5
done
echo "service did not become healthy; see: docker compose logs dockgate"; exit 1
