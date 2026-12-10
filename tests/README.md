# Tests

| Kind | Where | What it covers |
|---|---|---|
| Unit | `app/**/*_test.go` (or `tests/test_*.py`) | Domain rules, validation, error mapping |
| Integration | `tests/integration_test.*` | Real database, real router, end-to-end request |
| Contract | `scripts/run_practice.sh` | The provided practice set, diffed against expected answers |

## Contract tests are the ones that matter

The grader only sees HTTP. `scripts/run_practice.sh` replays the practice set and
compares response bodies exactly. It must be green before every deploy.

## Priorities when time is short

1. Practice set passes — 100%
2. Every documented error path returns the spec's exact status and body
3. Time limit met under concurrent load
4. Unit tests for domain rules

Items 1–3 are what the grader scores. Item 4 is what keeps a refactor from breaking
them.
