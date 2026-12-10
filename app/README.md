# Service source

Stack TBD — decided once the problem statement is read (see `architecture.md`).

## Intended layout

```
app/
  main.go        (Go)      entrypoint: config, router, server lifecycle
  http/          (Go)      transport layer — routing, decode, encode
  domain/        (Go)      business rules, pure
  store/         (Go)      persistence, the only place touching the database
  config/        (Go)      env parsing
```

For Python/FastAPI the same separation maps to `main.py`, `api/`, `services/`,
`repositories/`, `config.py`.

## Rules

- The domain layer must not import HTTP types. Business rules are unit-testable
  without a server.
- One error mapper produces the spec's exact status + body. No inline error JSON.
- Validation happens at the boundary, before the store is called.
- No speculative abstractions: only what the spec requires.
