#!/usr/bin/env bash
# Deploy the service to Render and verify the public URL.
#
#   bash scripts/deploy.sh              # deploy, wait, verify
#   SERVICE_ID=srv-xxx bash scripts/deploy.sh
#   bash scripts/deploy.sh --no-verify   # skip the practice-set gate
#
# The service must already exist (created once from the blueprint in
# render.yaml, or via the Render dashboard). This script runs the tests
# locally, triggers a deploy of the current code, and then gates on a
# practice-set replay against the live URL — the deployed artefact is what
# the grader sees, so verifying the deployed instance matters more than
# verifying it locally.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

URL_FILE="${ROOT}/infra/public-url.txt"
SERVICE_ID="${SERVICE_ID:-}"
SERVICE_NAME="${SERVICE_NAME:-night-watch}"
VERIFY=1
SKIP_TESTS=0

for arg in "$@"; do
  case "$arg" in
    --no-verify) VERIFY=0 ;;
    --skip-tests) SKIP_TESTS=1 ;;
    *) echo "unknown flag: $arg" >&2; exit 2 ;;
  esac
done

command -v render >/dev/null || { echo "FAIL: render CLI not found" >&2; exit 1; }
command -v curl   >/dev/null || { echo "FAIL: curl not found" >&2; exit 1; }

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  echo "==> Running the tests (with the race detector)"
  # The race detector is part of the gate, not an extra: the stored-response
  # map is read on a fast path outside the session lock, and a corrupted map
  # is silent and rare.
  ( cd "${ROOT}/app" && go vet ./... && go test -race ./... )
  echo
fi

# Resolve the service id if it was not supplied explicitly.
if [[ -z "$SERVICE_ID" ]]; then
  echo "==> Resolving service '$SERVICE_NAME'"
  # `render services --output json` returns a list of {"service": {...}}
  # wrappers. The Blueprint suffixes the service name (e.g. night-watch-oj1s),
  # so match on the prefix.
  SERVICE_ID="$(render services --output json 2>/dev/null \
    | python3 -c "
import json,sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(1)
items = data if isinstance(data, list) else list(data.values())[0]
for w in items:
    s = w.get('service', w)
    name = s.get('name') or ''
    if name == '$SERVICE_NAME' or name.split('-oj1s')[0] == '$SERVICE_NAME':
        print(s.get('id') or '')
        break
" 2>/dev/null || true)"

  if [[ -z "$SERVICE_ID" ]]; then
    echo "FAIL: could not resolve service '$SERVICE_NAME'. Set SERVICE_ID explicitly:" >&2
    echo "      render services --output json" >&2
    exit 1
  fi
  echo "    $SERVICE_ID"
fi

echo "==> Triggering deploy for $SERVICE_ID"
# --wait streams the build logs and exits non-zero if the deploy fails.
render deploys create "$SERVICE_ID" --wait --confirm

if [[ "$VERIFY" -eq 0 ]]; then
  echo
  echo "Deploy triggered (verification skipped)."
  exit 0
fi

if [[ ! -f "$URL_FILE" ]]; then
  echo
  echo "FAIL: no URL recorded in $URL_FILE" >&2
  echo "      write the service's public URL there (one line, no trailing slash)" >&2
  exit 1
fi

BASE_URL="$(tr -d '[:space:]' < "$URL_FILE")"

echo
echo "==> Verifying $BASE_URL"

# The edge routes to a ready instance only, but give the first request room.
HEALTH_PATH="${HEALTH_PATH:-/health}"
HEALTH_STATUS="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 30 "${BASE_URL}${HEALTH_PATH}" || echo 000)"
echo "    GET ${HEALTH_PATH} -> $HEALTH_STATUS"
if [[ "$HEALTH_STATUS" != "200" ]]; then
  echo "    WARNING: health check did not return 200. Recent logs: " >&2
  render logs --resources "$SERVICE_ID" --limit 40 2>/dev/null | tail -40 >&2 || true
  exit 1
fi

echo
echo "==> Replaying practice set against the live URL"
BASE_URL="$BASE_URL" bash "${ROOT}/scripts/run_practice.sh"

echo
echo "==> Measuring /decide latency under concurrency"
python3 "${ROOT}/scripts/decide_loadtest.py" "$BASE_URL" --bursts 10 --events 30

echo
echo "Deploy verified. Public URL: $BASE_URL"
