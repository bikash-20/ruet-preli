# Practice set format

The practice set ships with the problem statement. Drop it in `specs/practice/`.

## Expected layout

```
specs/practice/
  cases.jsonl        one JSON object per line
  expected/          optional: <name>.json per case with the exact expected body
```

## `cases.jsonl` fields

```jsonl
{"name": "list-empty", "method": "GET", "path": "/items", "expect_status": 200, "expect_body": {"items": []}}
{"name": "create-1",    "method": "POST", "path": "/items", "body": {"name": "x"}, "expect_status": 201, "expect_body": {"id": "1", "name": "x"}}
{"name": "bad-input",   "method": "POST", "path": "/items", "body": {"name": ""}, "expect_status": 400, "expect_body": {"error": "invalid_name"}}
```

| Field | Required | Meaning |
|---|---|---|
| `name` | yes | Case id; used in the report and for `expected/<name>.json` |
| `method` | no | HTTP method, default `GET` |
| `path` | no | Path, default `/` |
| `body` | no | Request body, sent as JSON |
| `expect_status` | no | Expected HTTP status, default `200` |
| `expect_body` | no | Expected response body — compared exactly after trimming trailing whitespace |

If `expect_body` is omitted, only the status code is checked.

## Running it

```bash
# against the deployed instance
BASE_URL=https://your-url.example bash scripts/run_practice.sh

# against a locally running instance (once the start command is wired in)
bash scripts/run_practice.sh
```

Exit code is `0` when every case passes, `1` on any failure, `2` when the practice set
itself is missing or malformed.
