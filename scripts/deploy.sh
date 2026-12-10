#!/usr/bin/env bash
# Deploy the service to Render and verify the public URL.
#
#   bash scripts/deploy.sh              # deploy, wait, verify
#   SERVICE_ID=srv-xxx bash scripts/deploy.sh
#   bash scripts/deploy.sh --no-verify   # skip the practice-set gate
#
# The service must already exist (created once via `render services create` or the
# Render dashboard / blueprint). This script triggers a deploy of the current code and
# then gates on a practice-set replay against the live URL — the deployed artefact is
# what the grader sees, so verifying the deployed instance matters more than verifying
# it locally.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

URL_FILE="${ROOT}/infra/public-url.txt"
SERVICE_ID="${SERVICE_ID:-}"
SERVICE_NAME="${SERVICE_NAME:-ruet-preli-api}"
VERIFY=1

for arg in "$@"; do
  case "$arg" in
    --no-verify) VERIFY=0 ;;
    *) echo "unknown flag: $arg" >&2; exit 2 ;;
  esac
done

command -v render >/dev/null || { echo "FAIL: render CLI not found" >&2; exit 1; }
command -v curl   >/dev/null || { echo "FAIL: curl not found" >&2; exit 1; }

# Resolve the service id if it was not supplied explicitly.
if [[ -z "$SERVICE_ID" ]]; then
  echo "==> Resolving service '$SERVICE_NAME'"
  SERVICE_ID="$(render services --output json 2>/dev/null \
    | python3 -c "
import json,sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(1)
items = data if isinstance(data, list) else data.get('services', data.get('data', []))
for s in items:
    name = s.get('name','')
    if name == '$SERVICE_NAME':
        print(s.get('id') or s.get('serviceID') or '')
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
  render logs "$SERVICE_ID" 2>/dev/null | tail -40 >&2 || true
  exit 1
fi

echo
echo "==> Replaying practice set against the live URL"
BASE_URL="$BASE_URL" bash "${ROOT}/scripts/run_practice.sh"

echo
echo "Deploy verified. Public URL: $BASE_URL"
