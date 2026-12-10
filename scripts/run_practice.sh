#!/usr/bin/env bash
# Replay the practice set against a local instance and diff against expected answers.
#
#   bash scripts/run_practice.sh                 # start server, run, tear down
#   BASE_URL=https://... bash scripts/run_practice.sh   # run against a deployed URL
#
# Expects the practice set in specs/practice/:
#   cases.jsonl        one JSON object per line: {"name","method","path","body","expect_status","expect_body"}
#   expected/          optional: one file per case named <name>.json holding the exact expected body
#
# A case passes when: status matches AND the response body equals expected_body exactly
# (byte-for-byte, after normalising only trailing whitespace).

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CASES="${ROOT}/specs/practice/cases.jsonl"
BASE_URL="${BASE_URL:-}"
STARTED_LOCAL=0
SERVER_PID=""

cleanup() {
  if [[ "$STARTED_LOCAL" == "1" && -n "$SERVER_PID" ]]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT

if [[ ! -f "$CASES" ]]; then
  echo "FAIL: no practice set at $CASES"
  echo "      Add the practice cases there (see scripts/README-practice.md)."
  exit 2
fi

# Start a local server if no BASE_URL was supplied.
if [[ -z "$BASE_URL" ]]; then
  PORT="${PORT:-8080}"
  BASE_URL="http://127.0.0.1:${PORT}"
  echo "Starting local server on :$PORT ..."
  # TODO: adjust to the chosen stack, e.g.
  #   go run ./app/... &
  #   uvicorn app.main:app --port "$PORT" &
  echo "FAIL: no run command wired up yet. Set BASE_URL to test a deployed instance," >&2
  echo "      or wire the local start command in scripts/run_practice.sh." >&2
  exit 2
fi

echo "Base URL: $BASE_URL"

PASS=0
FAIL=0
FAILED_CASES=()
TMP_BODY="$(mktemp)"
TMP_EXP="$(mktemp)"

while IFS= read -r line; do
  [[ -z "$line" || "$line" == \#* ]] && continue

  name="$(printf '%s' "$line" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("name","case"))')"
  method="$(printf '%s' "$line" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("method","GET"))')"
  path="$(printf '%s' "$line" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("path","/"))')"
  exp_status="$(printf '%s' "$line" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("expect_status",200))')"
  body="$(printf '%s' "$line" | python3 -c 'import json,sys; d=json.load(sys.stdin); print("" if "body" not in d else json.dumps(d["body"]))')"
  exp_body="$(printf '%s' "$line" | python3 -c 'import json,sys; d=json.load(sys.stdin); print("" if "expect_body" not in d else json.dumps(d["expect_body"]))')"

  args=(-sS -X "$method" "${BASE_URL}${path}" -o "$TMP_BODY" -w '%{http_code}' --max-time 30)
  if [[ -n "$body" ]]; then
    args+=(-H 'Content-Type: application/json' --data "$body")
  fi

  got_status="$(curl "${args[@]}" 2>/dev/null || echo "000")"

  if [[ "$got_status" != "$exp_status" ]]; then
    echo "FAIL  $name: status $got_status, expected $exp_status"
    echo "      body: $(head -c 500 "$TMP_BODY")"
    FAIL=$((FAIL+1)); FAILED_CASES+=("$name"); continue
  fi

  if [[ -n "$exp_body" ]]; then
    printf '%s' "$exp_body" > "$TMP_EXP"
    # Normalise only trailing whitespace; anything else must match exactly.
    if ! diff -q <(sed -e 's/[[:space:]]*$//' "$TMP_BODY") <(sed -e 's/[[:space:]]*$//' "$TMP_EXP") >/dev/null; then
      echo "FAIL  $name: body mismatch"
      echo "      expected: $(head -c 500 "$TMP_EXP")"
      echo "      actual:   $(head -c 500 "$TMP_BODY")"
      FAIL=$((FAIL+1)); FAILED_CASES+=("$name"); continue
    fi
  fi

  echo "ok    $name"
  PASS=$((PASS+1))
done < "$CASES"

rm -f "$TMP_BODY" "$TMP_EXP"

echo
echo "passed: $PASS   failed: $FAIL"
if [[ "$FAIL" -gt 0 ]]; then
  echo "failing cases: ${FAILED_CASES[*]}"
  exit 1
fi
