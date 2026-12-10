# Skill

> What this service does, how to work on it, and the rules that must not be broken.
> Read this before changing code.

## What this is
An HTTP API service built to an external problem statement. The grader only sees HTTP:
endpoints, JSON, status codes, and timing. There is no frontend and no UI to polish.

**The spec is the contract.** Where the spec and this repo's habits disagree, the spec
wins. When the spec is ambiguous, quote it in `specs/spec.md` and ask — do not invent
behaviour.

## Layout

```
app/       service source
specs/     the problem statement, transcribed verbatim + endpoint table
tests/     unit/integration tests, and the practice-set harness
scripts/   local run, practice replay, load test, deploy helpers
infra/     Dockerfile, platform config, migrations
docs/      notes: postmortems, runbook, decisions
```

## Working rules

1. **Spec-first.** Read `specs/spec.md` before writing a handler. If the behaviour isn't
   in the spec, don't add it. If the spec says something surprising, follow it.
2. **No speculative abstractions.** Build what the spec requires. Don't add plugin
   systems, config layers, or multi-provider support for requirements that don't exist.
3. **One error mapper.** All errors go through a single helper that emits the spec's
   exact status + body. No inline error JSON anywhere else.
4. **Validate at the boundary.** Reject bad input before it reaches the database.
5. **Measure against the time limit.** A spec with a time limit is a performance
   requirement, not a suggestion. Benchmark before deploying.
6. **Verify against the practice set** before every deploy. `scripts/run_practice.sh`
   must be green.
7. **No secrets in the repo.** Env vars and platform secret store only. `.env` stays
   gitignored.
8. **Don't break the contract for aesthetics.** Extra response fields, renamed keys,
   or a different error envelope will fail hidden tests even if the logic is right.

## Commands

```bash
# local run
go run ./app/...            # or: python -m app  (stack TBD)

# tests
go test ./...               # unit + integration
bash scripts/run_practice.sh  # replay practice set, diff vs expected

# load / latency check
bash scripts/loadtest.sh <url>

# deploy
bash scripts/deploy.sh
```

## Definition of done

- [ ] Every endpoint in the spec implemented and reachable
- [ ] Every error code in the spec reachable and byte-exact
- [ ] Practice set passes 100%
- [ ] Public HTTPS URL verified end-to-end with `curl`
- [ ] No cold-start sleeps during the grading window
- [ ] `README.md` records the live URL and how to redeploy
