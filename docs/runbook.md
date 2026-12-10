# Runbook

Operational procedures for keeping the service healthy and diagnosable during the
grading window. Platform: **Render**.

## Pre-grading checklist

Run this on the evening of the grading, before 10 PM. All three must be green before
the window opens.

```bash
URL=https://night-watch-oj1s.onrender.com

# 1. the public URL answers
curl -sS -o /dev/null -w '%{http_code}\n' "$URL/health"

# 2. the practice set passes against the live URL
BASE_URL="$URL" bash scripts/run_practice.sh

# 3. latency is within the spec's limit under concurrency
python3 scripts/decide_loadtest.py "$URL" --bursts 10 --events 30
```

Then confirm the service is healthy and warm: in the Render dashboard the
instance count must be ≥ 1 and the health check must be green. The free plan is
sufficient — PS §5 promises the grader waits up to 90 seconds for `/health`
before the first night, "so cold starts on free hosting are fine". Keep the
service warm during the evaluation window by having the health check probe it
regularly, which Render does on its own.

The deployed service is `night-watch-oj1s` in the `singapore` region, on the
free plan, built from `infra/Dockerfile` via the blueprint in `render.yaml`.
The public URL is recorded in `infra/public-url.txt`.

Measured on 2026-12-10 against the live URL: 310 concurrent `/decide` requests
across 10 simultaneous nights returned 310 × HTTP 200, with p50 0.11 s, p95
0.20 s, p99 0.79 s and a maximum of 1.10 s — against the 8-second contract.
Thirty concurrent deliveries of a single event produced one decision, one
distinct response body and one money effect.

`go test -race ./...` is part of the deploy gate: the stored-response map is
read on a fast path outside the session lock, and the race detector is the only
thing that catches that class of bug. The symptom without it — a corrupted map
— is silent and rare.

## Post-grader diagnosis

Render's log viewer is the primary artefact. Every request logs
`method path status duration_ms`. After a grading run:

1. Filter for non-2xx responses — those are the failing cases.
2. Sort by `duration_ms` — anything at or beyond the spec's limit is a timeout failure.
3. Note the request paths; compare against `specs/endpoints.md` to find which
   endpoints were exercised.

Pull logs from the CLI:

```bash
render logs --resources srv-dcda518m7kps73b19l00 --limit 200
```

## Common problems

| Symptom | Likely cause | Fix |
|---|---|---|
| 502 / connection refused | Container not running, or restarting on OOM | Check `render logs`; confirm the process starts; check the instance's memory limit |
| First request slow, subsequent ones fast | Cold start after deploy | Keep the instance warm before the window; minimise the base image |
| Service asleep after a quiet period | Free-tier auto-sleep | The 90 s readiness window covers it; keep the health check green so the instance stays warm |
| Intermittent timeouts | A request holding the session lock too long | Check `render logs` for `duration_ms`; the per-night lock is the only serialisation point |
| 500s only on specific payloads | Unhandled validation branch | Reproduce against the local instance |
| Wrong field names in responses | Schema drift | Compare byte-for-byte against `specs/endpoints.md` |
| Service gone after a month | Free-tier retirement | There is no database to expire; redeploy the service |
| Health check never goes green | Service binding the wrong port | Bind the injected `PORT`, not a hardcoded value |

## Deploying

```bash
# resolve the service id automatically
bash scripts/deploy.sh

# or set it explicitly
SERVICE_ID=srv-dcda518m7kps73b19l00 bash scripts/deploy.sh
```

This triggers a Render deploy, waits for it to complete (streaming build logs), then
gates on a practice-set replay against the live URL. Exit code is non-zero if the
practice set fails.

Deploy well before 10 PM. A deploy in flight during grading risks a brief window
where the edge has no ready instance.

## Creating the service (one-time)

The service was created from the blueprint in `render.yaml`. Blueprint
operations are a public alpha exposed as `render ea blueprints` (Render CLI
v2.35.0+); `render blueprints validate` is the local, read-only check.

```bash
# create the Blueprint and plan its first sync
render ea blueprints create \
  --repo https://github.com/bikash-20/ruet-preli \
  --branch main \
  --path render.yaml \
  --name night-watch \
  --auto-sync=false \
  --output json

# apply the newest planned sync
render ea blueprints approve exs-dcda4vmtlv9c73b5rlh0 --output json
```

`scripts/blueprint_launch.sh` runs exactly this sequence, waits for `/health`,
records the public URL and replays the practice set against the live URL.

The CLI's `services create` cannot set `dockerfilePath`, so a service created
that way must have its Dockerfile path set in the dashboard. The blueprint is
the source of truth and can set it.

The public URL is recorded in `infra/public-url.txt` (one line, no trailing
slash).

## Rollback

Render retains previous deploys for a service. Trigger a redeploy of an earlier commit
via the dashboard's deploy history, then re-run the practice set to confirm the
restored behaviour.
