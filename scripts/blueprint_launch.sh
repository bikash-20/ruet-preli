#!/usr/bin/env bash
# Create (or reuse) the Render service from render.yaml, then verify it.
#
#   bash scripts/blueprint_launch.sh
#
# The blueprint in render.yaml is the source of truth for the service: the
# plan, the region, the health check path and the Docker build. This script
# applies it, waits for the first deploy, writes the public URL into
# infra/public-url.txt and runs the practice set against the live service.
#
# Requires an authenticated Render CLI: `render login`.
#
# Blueprint operations are a public alpha and live under `render ea blueprints`
# (Render CLI v2.35.0+). `render blueprints validate` is the local, read-only
# check and is available on older CLIs.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

URL_FILE="${ROOT}/infra/public-url.txt"
SERVICE_NAME="${SERVICE_NAME:-night-watch}"
REPO="${REPO:-https://github.com/bikash-20/ruet-preli}"
BRANCH="${BRANCH:-main}"

command -v render >/dev/null || { echo "FAIL: render CLI not found" >&2; exit 1; }
command -v curl   >/dev/null || { echo "FAIL: curl not found" >&2; exit 1; }

echo "==> Validating render.yaml"
render blueprints validate render.yaml

echo
echo "==> Applying render.yaml"

# `render ea blueprints create` saves the Blueprint and plans its first sync;
# it does not apply resource changes. `approve` applies the newest planned
# sync. Both are safe to re-run: an existing Blueprint is planned again and
# re-approved rather than duplicated.
BLUEPRINT_ID="$(render ea blueprints list --output json 2>/dev/null \
  | python3 -c "
import json,sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(0)
items = data if isinstance(data, list) else data.get('data', data.get('blueprints', []))
for b in items:
    if b.get('name') == '$SERVICE_NAME':
        print(b.get('id') or b.get('blueprintId') or '')
        break
")"

if [[ -n "$BLUEPRINT_ID" ]]; then
  echo "    Blueprint '$SERVICE_NAME' exists; planning a sync"
  render ea blueprints plan "$BLUEPRINT_ID" --output json > "${ROOT}/infra/blueprint-plan.json" || true
else
  render ea blueprints create \
    --repo "$REPO" \
    --branch "$BRANCH" \
    --path render.yaml \
    --name "$SERVICE_NAME" \
    --auto-sync=false \
    --output json > "${ROOT}/infra/blueprint-create.json"
  BLUEPRINT_ID="$(python3 -c "
import json
data = json.load(open('${ROOT}/infra/blueprint-create.json'))
data = data.get('data', data)
print(data.get('id') or data.get('blueprintId') or '')
")"
fi

if [[ -z "$BLUEPRINT_ID" ]]; then
  echo "FAIL: could not resolve the Blueprint id" >&2
  exit 1
fi
echo "    blueprint $BLUEPRINT_ID"

echo
echo "==> Approving the planned sync"
# Approval targets the Blueprint's newest saved sync. If the plan found no
# infrastructure changes there is nothing to approve and Render answers 409
# ("its latest sync is in state success; expected created"). That is a
# no-op, not a failure: the service is already in the intended state.
if ! APPROVE_OUT="$(render ea blueprints approve "$BLUEPRINT_ID" --output json 2>&1)"; then
  if printf '%s' "$APPROVE_OUT" | grep -q 'cannot be approved'; then
    echo "    nothing to approve: the last sync already applied"
  else
    printf '%s\n' "$APPROVE_OUT" >&2
    echo "FAIL: could not approve the planned sync" >&2
    exit 1
  fi
else
  printf '%s\n' "$APPROVE_OUT"
fi

echo
echo "==> Resolving the service"
# `render services --output json` returns a list of {"service": {...}} wrappers.
# The Blueprint suffixes the service name (e.g. night-watch-oj1s), so match on
# the prefix.
SERVICE_JSON="$(render services --output json 2>/dev/null \
  | python3 -c "
import json,sys
data = json.load(sys.stdin)
items = data if isinstance(data, list) else list(data.values())[0]
for w in items:
    s = w.get('service', w)
    if (s.get('name') or '').split('-oj1s')[0] == '$SERVICE_NAME' or (s.get('name') or '') == '$SERVICE_NAME':
        print(json.dumps({'id': s.get('id'), 'url': (s.get('serviceDetails') or {}).get('url')}))
        break
")"

SERVICE_ID="$(printf '%s' "$SERVICE_JSON" | python3 -c "
import json,sys
try:
    print(json.load(sys.stdin).get('id') or '')
except Exception:
    print('')
")"
BASE_URL="$(printf '%s' "$SERVICE_JSON" | python3 -c "
import json,sys
try:
    print((json.load(sys.stdin).get('url') or '').rstrip('/'))
except Exception:
    print('')
")"

if [[ -z "$SERVICE_ID" ]]; then
  echo "FAIL: could not resolve service '$SERVICE_NAME'" >&2
  exit 1
fi
echo "    $SERVICE_ID"

if [[ -z "$BASE_URL" ]]; then
  echo "FAIL: could not resolve the public URL of '$SERVICE_ID'" >&2
  echo "      find it at https://dashboard.render.com and write it into $URL_FILE" >&2
  exit 1
fi
BASE_URL="${BASE_URL%/}"
echo "$BASE_URL" > "$URL_FILE"
echo "    $BASE_URL"

echo
echo "==> Waiting for GET /health"
STATUS=000
for _ in $(seq 1 60); do
  STATUS="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 "${BASE_URL}/health" || echo 000)"
  if [[ "$STATUS" == "200" ]]; then
    echo "    ready"
    break
  fi
  sleep 5
done

if [[ "${STATUS:-000}" != "200" ]]; then
  echo "FAIL: the service never became healthy (last status ${STATUS:-000})" >&2
  render logs "$SERVICE_ID" 2>/dev/null | tail -60 >&2 || true
  exit 1
fi

echo
echo "==> Replaying the practice set against the live URL"
BASE_URL="$BASE_URL" bash "${ROOT}/scripts/run_practice.sh"

echo
echo "Deployed and verified: $BASE_URL"
