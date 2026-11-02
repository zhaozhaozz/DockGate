#!/usr/bin/env bash
# Browser end-to-end tests of the web UI with Playwright (web/e2e). Builds the
# UI and a throwaway binary (temp/dockgate-e2e), installs headless Chromium into
# temp/ms-playwright on the first run, then runs the specs against an instance
# on :27190 with fresh data (see web/playwright.config.ts). Needs the local
# Docker daemon, which the specs only read. Screenshots: temp/e2e/shots.
# Usage: scripts/e2e.sh [playwright test args, e.g. -g "grants"]
set -euo pipefail
cd "$(dirname "$0")/.."
echo "== web build"; (cd web && npm run build >/dev/null)
rm -rf internal/webembed/dist && cp -r web/dist internal/webembed/dist && touch internal/webembed/dist/.gitkeep
echo "== binary"; CGO_ENABLED=0 go build -o temp/dockgate-e2e ./cmd/dockgate
export PLAYWRIGHT_BROWSERS_PATH=$PWD/temp/ms-playwright
rm -rf temp/e2e/shots temp/e2e/results
cd web
npx playwright install --only-shell chromium >/dev/null
npx playwright test "$@"
