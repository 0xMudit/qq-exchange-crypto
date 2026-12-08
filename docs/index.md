# QQ Exchange · Engineering Handbook

<p align="center"><strong>A paper exchange built around deterministic markets, exact balances, and explicit recovery.</strong></p>

| [Architecture](ARCHITECTURE.md) | [Operations](OPERATIONS.md) | [Supabase setup](SUPABASE_SETUP.md) | [README](../README.md) | [Open roadmap issue](https://github.com/0xMudit/qq-exchange-crypto/issues/1) |
|:--|:--|:--|:--|

## Product and engineering goals

QQ Exchange is a Kite-inspired crypto paper-trading terminal. Its purpose is to demonstrate how an exchange can preserve price-time ordering, reserve balances before accepting orders, settle with ACID ledger transactions, and recover after a process restart. Every displayed balance is simulated. The project does not accept deposits, connect to a chain, or handle real money.

```mermaid
flowchart LR
  Client --> API[HTTP API + auth + risk]
  API --> PG[(Postgres: accounts + double-entry ledger)]
  API --> WAL[fsynced command journal]
  WAL --> Engine[Per-market deterministic books]
  Engine --> Projector[ACID settlement projection]
  Projector --> PG
  Engine --> REST[Book and trade snapshots]
  Engine -. target: sequenced deltas .-> WS[WebSocket gateways]
  WAL -. target: replicated log .-> Quorum[Market shard quorum]
  PG --> Progress[XP, levels, achievements]
```

## What works now

- Go price-time limit matching with integer tick/atom units and a separate lock/sequence per symbol.
- JSON command journal synced before order/cancel acknowledgement; startup replays commands deterministically.
- Optional Postgres paper ledger enabled by `DATABASE_URL` (Compose enables it by default): random paper-account API key, available/reserved wallets, balance-checked holds, double-entry reserve and trade settlement, ownership-checked cancels, and account balances.
- Order idempotency per running process; journal replay rebuilds the key cache after restart.
- Paper progress endpoint derives XP, levels, and badges from persisted order and settlement records. XP never changes the wallet and cannot be redeemed.
- REST book/trade reads and a React/Vite terminal built with Tailwind and shadcn/ui.

## Honest scaling boundary

One API process owns the WAL and in-memory market books. Postgres ledger writes are transactional, but the WAL and database are not a replicated distributed commit protocol. There is no distributed market lease/consensus, horizontal matching, WebSocket delta service, sequence-based reconnect, journal snapshot compaction, or measured 1M connection / 50k order-per-second result yet. Current Compose is a single-node development setup. The 1M scale goal is a design target, not a benchmark claim.

## End-to-end order lifecycle

1. Client generates an `Idempotency-Key`, submits symbol/side/price/quantity with its `X-API-Key`.
2. API authenticates the hashed key and computes a canonical request fingerprint. A repeated key with a different body is rejected; a repeated matching request replays the prior response in this process.
3. Ledger opens a serializable transaction, moves the limit notional (buy) or base quantity (sell) from available to reserved, inserts the order and reserve journal entries, checks non-negative wallet constraints, and commits. Insufficient balance rejects before the matching book changes.
4. Market book serializes matching on that symbol, assigns its monotonic sequence, runs price-time priority, and returns executions in deterministic order.
5. API appends the complete accepted command and deterministic response to the local WAL, fsyncs it, then applies fill settlement in a serializable DB transaction. Ledger settlement is keyed by trade ID; a replay after crash is idempotent.
6. Only after the durable log and ledger projection succeed does API acknowledge. If projection fails after WAL fsync, API enters degraded mode; restart replays and retries the projection. Cancellation similarly releases only the owner’s remaining reservation.

> **Operations note:** the WAL and Postgres currently use separate durability systems. Replay repairs a lagging ledger projection, but this is not atomic cross-system commit. A production exchange must use a replicated, quorum-committed market log with deterministic projection/reconciliation and defined failover fencing before acknowledging financially meaningful orders.

## ACID ledger invariants

- Wallet balances are integer atoms. Floating point is excluded from the write path.
- `available_atoms >= 0` and `reserved_atoms >= 0` are database-enforced constraints.
- A buy reserves `limit_price × quantity` quote atoms; a sell reserves base atoms.
- A fill debits buyer/seller holds and credits the opposite assets in one transaction. Buyer price improvement is returned to available quote.
- Every transaction has per-asset entries summing to zero. Reserve, settlement, release, and paper mint are uniquely keyed to make retries safe.
- The HTTP risk gate accepts only BTC-USDT, ETH-USDT, SOL-USDT, and XRP-USDT paper markets and rejects a notional above `1,000,000,000,000` integer atoms.
- Order ownership is checked before cancel and balance access requires a valid API key.
- Paper mint is a demo convenience and must never be confused with fiat/crypto deposits.

## Gamification that preserves financial correctness

The API derives progress from persisted orders and settled trades: accepted paper order = 10 XP, settled paper trade = 25 XP; level grows from total XP; badges unlock at first order, first fill, five fills, and 25 fills. New accounts receive simulated balances for USDT, BTC, ETH, SOL, and XRP. These are display-only achievements. They do not affect matching priority, fees, balances, risk limits, or withdrawability. Production-ready gamification should use an append-only achievement ledger with unique `(account_id, achievement_id)` grants, abuse-resistant definitions, and a clear opt-out; do not reward raw request volume or encourage risky trading.

## Data-intensive scale plan

| Plane | Data | Primary consistency rule | Scale direction |
|---|---|---|---|
| Market command | Orders, cancels, executions | One ordered writer per symbol | Partition by symbol; replicate a command log; leader fencing and deterministic replay |
| Money | Wallets and ledger entries | ACID, serializable postings | Postgres partitioning by account, bounded connection pools, ledger archive + reconciliation |
| Market read | Book snapshots and deltas | Monotonic market sequence | Snapshot + incremental feed, regional gateways, bounded client queues |
| Product analytics | Order latency, XP, usage | Eventual and replayable | Outbox/log to ClickHouse; aggregate asynchronously |
| Browser/API | Authenticated user actions | Per-account quota and idempotency | Stateless gateways, rate limits, edge protection |

Never fan out each execution synchronously to every socket from the matching critical section. Publish sequenced deltas after commit, batch/coalesce market updates, cap per-client queues, and disconnect slow consumers with a snapshot-resume cursor. On reconnect, client asks for snapshot at sequence `S`; server streams deltas strictly greater than `S`, or forces a fresh snapshot if retention has expired.

## Low-latency and throughput strategy

- Keep the order path short: authenticate, validate, reserve, append/commit, match, settle. Avoid remote market-data, analytics, or recommendation calls in that path.
- Keep one writer and one sequence per market; unrelated symbols execute independently. Cross-market operations need an explicit saga or remain unsupported.
- Pre-allocate request buffers carefully, bound JSON bodies, use fixed-point integers, and avoid allocation-heavy order-book scans; profile before optimizing.
- Cache read-only public snapshots in memory and push deltas; route private balances only to authenticated account reads.
- Batch observability and analytical writes away from the matching critical path. Use histograms with bounded labels.
- At 50k orders/s, storage and replication fsyncs dominate. Benchmark WAL batching/group commit, but never acknowledge before the configured durability quorum; publish the exact durability/latency tradeoff.
- At 1M concurrent clients, split WebSocket gateways from matching shards. A 40 KiB connection budget implies ~40 GB baseline memory before buffers and runtime overhead; load test TLS, fan-out, reconnect storms, and egress by region.
- 1M concurrent connections and 50k orders/s are targets only. Publish p50/p95/p99 latency, accepted/rejected rates, recovery time, and test hardware with any future capacity claim.

## Failure modes and recovery

| Failure | Safe behavior |
|---|---|
| Retry with same idempotency key | Return prior response; mismatched body is `409` |
| Insufficient hold | Reject before book mutation |
| Duplicate ledger projection after restart | Unique reserve/trade event keys make it no-op |
| Process dies after WAL fsync, before settlement | Replay rebuilds market and reapplies ledger transaction |
| Process dies before WAL fsync | Request was not acknowledged; on restart command is absent |
| WAL append/sync fails | Stop acknowledging writes and expose degraded health |
| Slow WebSocket consumer (target) | Bound queue; coalesce or disconnect and require snapshot |
| Market leader fails (target) | Fence old leader, elect from quorum log, replay to committed sequence before accepting orders |

## Roadmap to production-like evidence

1. Add bounded price/quantity/notional risk limits and explicit supported market/asset registry.
2. Persist idempotency results and ownership metadata transactionally; add user key rotation/revocation and rate limits.
3. Replace local WAL with replicated quorum log; add checkpoints, checksum verification, deterministic replay and crash-injection drills.
4. Add sequenced WebSocket snapshots/deltas and reconnect recovery; test slow consumers and reconnect storms.
5. Add matching shards by symbol with leader fencing, replay retention, and cross-shard operational tooling.
6. Add reconciliation jobs comparing wallet projections to ledger sums; alert and halt on invariant drift.
7. Add load tests for one market hot spot, many independent markets, Postgres contention, and gateway fan-out. Publish measured evidence rather than extrapolating.

See [Operations](OPERATIONS.md) for account setup, environment, endpoints, and rollout guidance.
