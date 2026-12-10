#!/usr/bin/env bash
# Replay the practice night against a local instance or a deployed URL.
#
#   bash scripts/run_practice.sh                        # start a local server, run, tear down
#   BASE_URL=https://... bash scripts/run_practice.sh   # run against a deployed URL
#
# The practice file is problem_set/Night_Watch_Night_0.json. It lists the
# deliveries in the order the grader sends them, each with its expected status
# and body. scripts/replay_practice.py does the replay and the diff; this
# wrapper only decides where the service is running.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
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

if [[ -z "$BASE_URL" ]]; then
  PORT="${PORT:-8080}"
  BASE_URL="http://127.0.0.1:${PORT}"
  echo "==> Starting a local server on :$PORT"
  ( cd "${ROOT}/app" && go run . ) &
  SERVER_PID=$!
  STARTED_LOCAL=1

  # Wait for the server to answer /health before replaying.
  for _ in $(seq 1 60); do
    if ! kill -0 "$SERVER_PID" 2>/dev/null; then
      echo "FAIL: the local server exited before becoming healthy" >&2
      echo "      (is something already listening on :$PORT?)" >&2
      exit 2
    fi
    if curl -sS -o /dev/null --max-time 2 "${BASE_URL}/health" 2>/dev/null; then
      break
    fi
    sleep 0.5
  done

  if ! curl -sS -o /dev/null --max-time 2 "${BASE_URL}/health" 2>/dev/null; then
    echo "FAIL: the local server never became healthy" >&2
    exit 2
  fi
fi

echo "==> Replaying the practice night against $BASE_URL"
python3 "${ROOT}/scripts/replay_practice.py" "$BASE_URL"
exit $?
