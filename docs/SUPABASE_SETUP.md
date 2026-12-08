# Supabase setup · QQ Exchange

## Configure authentication

1. Create one Supabase project and enable Email provider in **Authentication → Providers**.
2. Choose whether email confirmation is required in **Authentication → Settings**.
3. In both repositories, add GitHub Actions secrets `VITE_SUPABASE_URL` and `VITE_SUPABASE_ANON_KEY` from the Supabase project settings. These two values are intended for browser use; never put a database password or service-role key in Vite variables.
4. In the exchange API host, configure `DATABASE_URL`, `SUPABASE_URL`, and `SUPABASE_ANON_KEY` as server secrets. The shared `qq-portfolio-beta` project's ledger tables have been created. For a fresh project, apply `supabase/migrations/202612080001_exchange_ledger.sql` before the first API boot.
5. Configure `CORS_ALLOWED_ORIGIN=https://0xmudit.github.io`, deploy the API, then set that API base URL in the exchange terminal.
6. Sign up, confirm email if enabled, sign in, and select **Create paper account**. The endpoint is idempotent per Supabase user; the first account is seeded with exactly 1,000,000 simulated USDT and demo asset inventory.

The Go API verifies bearer tokens against Supabase Auth and binds the UUID returned by Supabase to one paper account. Wallet state, order holds, and ledger postings live in Postgres and use transactional constraints. The API uses the database connection server-side; never expose `DATABASE_URL` or a service-role key to the browser.

## Deployment boundary

The static GitHub Pages workflow builds signup when the two frontend secrets are configured. `render.yaml` describes the Go API but does not provision your Supabase project or deploy automatically until you create the Render service and add its secrets. Free API hosting may sleep, so it is suitable for a portfolio demo rather than latency or availability claims.

The matching engine is still a single process and its order book is in memory. Postgres-backed ledger durability does not make matching multi-replica safe. See [architecture](ARCHITECTURE.md) before scaling replicas.
