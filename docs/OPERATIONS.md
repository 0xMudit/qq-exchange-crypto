# Operations · QQ Exchange

## Local startup

```powershell
docker compose up --build
```

Compose starts a local Postgres instance, applies the embedded paper-ledger schema at API startup, and stores the command journal on a persistent volume. It is a single-node development environment. For quick engine-only work, `go run ./cmd/api` runs without `DATABASE_URL`; that legacy mode has no accounts or ACID wallet ledger.

## Create and use a practice account

Creating an account returns a one-time API key. Save it in a password manager; the database stores only its SHA-256 digest.

```powershell
curl.exe -X POST http://localhost:8080/api/accounts
```

```powershell
$env:QQ_PAPER_KEY = "qqp_REPLACE_WITH_RETURNED_KEY"
curl.exe http://localhost:8080/api/accounts/me/balances -H "X-API-Key: $env:QQ_PAPER_KEY"
curl.exe http://localhost:8080/api/accounts/me/progress -H "X-API-Key: $env:QQ_PAPER_KEY"
curl.exe -X POST http://localhost:8080/api/orders `
  -H "Content-Type: application/json" `
  -H "Idempotency-Key: demo-001" `
  -H "X-API-Key: $env:QQ_PAPER_KEY" `
  -d '{"symbol":"BTC-USDT","side":"BUY","price_ticks":65000,"quantity_atoms":2}'
```

This is paper money only. A created account has simulated USDT and BTC starting balances; no deposits, withdrawals, or chain integration exist.

## HTTP API

| Method | Path | Auth | Purpose |
|---|---|---|---|
| `GET` | `/healthz` | none | Liveness and degraded journal status |
| `POST` | `/api/accounts` | none | Create practice account; returns API key once |
| `GET` | `/api/accounts/me/balances` | `X-API-Key` | Available and reserved integer atoms by asset |
| `GET` | `/api/accounts/me/progress` | `X-API-Key` | Derived XP, level, and badge list |
| `POST` | `/api/orders` | `Idempotency-Key`, and `X-API-Key` when DB ledger is configured | Reserve, match, journal, settle |
| `DELETE` | `/api/orders/{id}` | `X-API-Key` when DB is enabled | Cancel own open order and release hold |
| `GET` | `/api/book?symbol=BTC-USDT` | none | Current aggregate book and market sequence |
| `GET` | `/api/trades?symbol=BTC-USDT` | none | Recent process-local trade projection |

## Configuration

| Variable | Default | Notes |
|---|---|---|
| `PORT` | `8080` | HTTP listener |
| `WAL_PATH` | `./data/exchange.wal` | Single-node command journal; persist this volume |
| `DATABASE_URL` | empty | Empty disables accounts/ledger; Compose sets local Postgres URL |
| `POSTGRES_PASSWORD` | `local-dev-only` in Compose | Override for local environments; never use default remotely |
| `CORS_ALLOWED_ORIGIN` | empty | Exact browser origin; do not use wildcard with credentials |

## Operational invariants

- Keep one process as the writer for the WAL and market books. Never mount one WAL file read/write on multiple API replicas.
- Use durable encrypted storage and backups for the database and WAL; periodically verify restore and replay in staging.
- Alert on `/healthz` becoming degraded, WAL fsync failures, reserve/settlement errors, wallet invariant drift, DB pool saturation, and order p99.
- Keep labels bounded in metrics. Account IDs/order IDs belong in access-controlled logs or traces, never Prometheus labels.
- Apply database backups and schema migration review even for paper environments; accounting correctness is part of the demo.

## Production boundary

Before internet exposure, add key revocation/rotation, strict rate limits, explicit risk limits, supported-market configuration, TLS, secret management, audit logs, and abuse protections. Before horizontal matching, add replicated consensus and leader fencing. Do not treat the current local WAL as consensus, the Postgres ledger as atomic with the WAL, or one node as a 1M-connection deployment.

The static terminal can be hosted on Vercel. The matching API and Postgres need long-running hosting and managed durable storage.
