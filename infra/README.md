# Infrastructure

| File | Purpose |
|---|---|
| `Dockerfile` | Production image build (multi-stage, minimal runtime) |
| `../render.yaml` | Render blueprint: web service, managed Postgres, health check, env wiring |
| `public-url.txt` | The deployed public HTTPS URL. Read by `scripts/deploy.sh` |
| `migrations/` | Versioned database migrations |
| `platform/` | Additional platform-specific config, if needed |

## Deploy target: Render

Chosen because it provides a persistent public HTTPS hostname with TLS termination at
the edge, a managed Postgres option co-located with the web service, and a CLI that
drives the deployment from the same machine as the code. Ephemeral tunnels are
disqualified by the challenge rules; Render's `*.onrender.com` hostname is permanent.

### Constraints the deployment must satisfy

**The service must not sleep.** The grader runs overnight against a public URL. A
free-tier Render web service spins down after a period of inactivity, and the first
request after a spin-down pays a cold start — the exact conditions under which a
latency-sensitive hidden test would fail. Use a paid instance type with a minimum
instance count of 1.

**The database must persist.** Render's free Postgres instances expire after 30 days.
Use a paid plan so state survives past the grading window and any re-grading.

**The container must start fast.** Render's edge routes to a ready instance only, but
the cold-start penalty lands on the first request after each deploy. A compiled
binary on a distroless base image is startable in seconds.

**Connections are capped.** Render's managed Postgres enforces a per-instance
connection limit. The application's pool size must stay under that limit, and the
limit applies to the total across instances. This is the failure mode most likely to
surface only under the grader's concurrent load.

**The port is injected.** Render sets `PORT`; the service binds it. Do not hardcode
`8080`.

### Deployment sequence

```bash
render login                 # once
render blueprint launch      # creates the service and the database
bash scripts/deploy.sh       # build, deploy, then replay the practice set against the live URL
```

### Verification after deploy

```bash
curl -sS -o /dev/null -w '%{http_code}\n' https://<url>/healthz
BASE_URL=https://<url> bash scripts/run_practice.sh
bash scripts/loadtest.sh https://<url>
```

## Secrets

No credentials in the image or the repository. Everything comes from Render's
environment configuration:

- `DATABASE_URL` — connection string, injected from the managed Postgres
- `PORT` — listen port, injected by the platform

`.env` is gitignored and only ever used for local development.
