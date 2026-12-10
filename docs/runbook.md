# Runbook

Operational procedures for keeping the service healthy and diagnosable during the
grading window. Platform: **Render**.

## Pre-grading checklist

Run this on the evening of the grading, before 10 PM. All three must be green before
the window opens.

```bash
URL=https://<service>.onrender.com

# 1. the public URL answers
curl -sS -o /dev/null -w '%{http_code}\n' "$URL/health"

# 2. the practice set passes against the live URL
BASE_URL="$URL" bash scripts/run_practice.sh

# 3. latency is within the spec's limit under concurrency
bash scripts/loadtest.sh "$URL"
```

Then confirm the service is healthy and warm: in the Render dashboard the
instance count must be ≥ 1 and the health check must be green. The free plan is
sufficient — PS §5 promises the grader waits up to 90 seconds for `/health`
before the first night, "so cold starts on free hosting are fine". Keep the
service warm during the evaluation window by having the health check probe it
regularly, which Render does on its own.

## Post-grader diagnosis

Render's log viewer is the primary artefact. Every request logs
`method path status duration_ms`. After a grading run:

1. Filter for non-2xx responses — those are the failing cases.
2. Sort by `duration_ms` — anything at or beyond the spec's limit is a timeout failure.
3. Note the request paths; compare against `specs/endpoints.md` to find which
   endpoints were exercised.

Pull logs from the CLI:

```bash
render logs <SERVICE_ID> --output text | tail -200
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
SERVICE_ID=srv-xxx bash scripts/deploy.sh
```

This triggers a Render deploy, waits for it to complete (streaming build logs), then
gates on a practice-set replay against the live URL. Exit code is non-zero if the
practice set fails.

Deploy well before 10 PM. A deploy in flight during grading risks a brief window
where the edge has no ready instance.

## Creating the service (one-time)

Either via the blueprint:

```bash
render blueprint launch
```

or via the CLI:

```bash
render services create \
  --name night-watch \
  --type web_service \
  --runtime docker \
  --plan free \
  --region singapore \
  --num-instances 1 \
  --health-check-path /health \
  --repo https://github.com/bikash-20/ruet-preli \
  --branch main \
  --root-directory . \
  --auto-deploy=false
```

The CLI's `services create` cannot set `dockerfilePath`, so a service created
that way must have its Dockerfile path set in the dashboard (or be created from
the blueprint, which can). The blueprint is the source of truth.

Then record the resulting public URL in `infra/public-url.txt` (one line, no trailing
slash).

## Rollback

Render retains previous deploys for a service. Trigger a redeploy of an earlier commit
via the dashboard's deploy history, then re-run the practice set to confirm the
restored behaviour.
