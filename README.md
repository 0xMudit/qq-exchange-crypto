# QQ Exchange Crypto

**A paper-trading exchange prototype designed toward 1,000,000 concurrent connections and 50,000 orders/second.**

Most "exchange" projects are a CRUD app with a `balances` table and a `price` float. This one starts from the
two things that actually make an exchange hard: **determinism under failure** and **the impossibility of
"almost correct" money**. Every design decision below is defensible to an auditor, and the load model is
stated up front so the scaling claims can be checked.

> **Status:** A local paper-trading API, per-market price-time books, fsynced single-node journal, and optional Postgres-backed paper accounts with reserved balances and double-entry settlement are implemented. XP/levels/badges are derived from paper-trade records. The 1M connection and throughput figures below are design targets; they have not been measured. This prototype has no distributed consensus, real funds, or production exchange support.

> **Engineering docs:** Start at [docs/index.md](docs/index.md) for the complete system handbook, order lifecycle, ledger invariants, scale plan, and gamification rules. See [Operations](docs/OPERATIONS.md) for account setup and API runbooks.

## Run locally

Requires Go 1.26 or newer.

```powershell
go run ./cmd/api
```

Run the correctness suite with `go test ./...`.

Or run the API as a container with a persistent local WAL volume:

```powershell
docker compose up --build
```

Submit a paper limit order (prices are integer ticks and quantities are integer atoms):

```powershell
curl.exe -X POST http://localhost:8080/api/orders `
  -H "Content-Type: application/json" `
  -H "Idempotency-Key: order-001" `
  -d '{"symbol":"BTC-USDT","side":"BUY","price_ticks":65000,"quantity_atoms":2}'
curl.exe "http://localhost:8080/api/book?symbol=BTC-USDT"
```

| Endpoint | Purpose |
|---|---|
| `POST /api/orders` | Place an integer-unit limit order; requires `Idempotency-Key` |
| `DELETE /api/orders/{id}` | Cancel a resting order |
| `GET /api/book?symbol=BTC-USDT` | Read aggregated bids and asks with the current sequence |
| `GET /api/trades?symbol=BTC-USDT` | Read the latest in-memory trade projection |
| `GET /healthz` | Liveness and journal health |

The journal defaults to `./data/exchange.wal`; set `WAL_PATH` to move it. Accepted order commands are fsynced before the API acknowledges them and replayed on restart. `docker compose up --build` also starts local Postgres for account balances and double-entry paper settlement. This remains single-node durability, not replicated consensus or a production financial ledger. Vercel can host a demo UI, while the matching engine needs a long-running backend and replicated storage before production use.

### Demo UI and deployment

`web/` is a React + Vite trading terminal styled with Tailwind CSS and shadcn/ui components. Run it locally with `cd web && npm ci && npm run dev`; create a production bundle with `npm run build`. The shadcn component source lives in `web/src/components/ui/`. GitHub Pages builds and publishes `web/dist`, while `vercel.json` points Vercel at the same output. The demo labels its market snapshot as illustrative; enter a separately hosted paper-trading API URL to send paper orders. Set `CORS_ALLOWED_ORIGIN` on the API to the exact frontend origin. Keep the WAL on durable storage and run the Go API as a long-lived container; Vercel is only the UI host for this prototype.

### Load scenario

Install k6 and run the included order-entry scenario against a deployed backend. Start at a modest load and increase gradually; each run writes orders to the WAL and grows the book, so use a disposable environment.

```powershell
$env:BASE_URL = "http://localhost:8080"
$env:VUS = "25"
$env:DURATION = "30s"
k6 run loadtest/orders.js
```

The default scenario is not a 1M-connection benchmark. Publish measured latency and throughput separately from the target table above.

---

## The target

| Dimension | Target | Why this number |
|---|---|---|
| Concurrent WebSocket clients | **1,000,000** | Market data is the dominant connection class by 10× |
| Order throughput | **50,000 orders/s peak** (5,000/s sustained) | Realistic for a mid-tier venue; proves the engine has headroom |
| Matching latency | **p99 < 1 ms** in-engine | In-memory, single-writer, no I/O on the hot path |
| Order ack latency | **p99 < 5 ms** (same region) | Includes WAL durability — this is the honest number |
| Market data fan-out | **1M subscribers × 100 updates/s** | ~100M msg/s delivered, but *serialized once per relay tier* |
| Trades settled | **50,000/s** | Each trade = 2 ledger postings minimum |
| Ledger correctness | **Invariant-checked every 60 s** | `SUM(debits) = SUM(credits)` per account, globally |
| Recovery point objective | **0 committed orders** | WAL fsync before ack — nothing acked is ever lost |
| Recovery time objective | **< 30 s** | Leader election + log replay + snapshot |
| Availability | **99.99%** | 4.3 min/month — money infra earns a tighter target |
| Data loss tolerance | **Zero** | Non-negotiable |

**The single most important architectural fact:** an exchange is a **state machine replicated from a log**,
not a web app that happens to move numbers. The order book is deterministic. The ledger is double-entry. The
WAL is the truth. Everything else — Postgres, Kafka, the dashboard — is a *projection* that can be rebuilt
from the log. This is what makes crash recovery a 30-second operation instead of a forensic investigation.

---

## Features

### V1 — Core exchange (in progress)
- [ ] Accounts, 2FA (TOTP), session management, device fingerprinting
- [ ] **Double-entry ledger** with `available` / `reserved` balances, integer minor units only
- [ ] Pre-trade risk checks: balance, notional limits, price bands, self-trade prevention
- [x] In-memory limit-order matching with integer price/quantity units and price-time priority
- [ ] Market / stop / IOC / FOK / POST_ONLY orders
- [x] Basic order lifecycle: `OPEN → PARTIALLY_FILLED → FILLED | CANCELED`
- [x] Cancel open limit orders
- [x] Single-node append-only JSON WAL with fsync-before-ack and deterministic replay
- [ ] Replicated WAL, periodic snapshots, and automated recovery failover
- [ ] WebSocket market data: order book (L2 diff + periodic snapshot), trades, ticker, user channel
- [x] REST paper-order entry with process-local **idempotency keys**
- [ ] WebSocket order entry and durable idempotency storage
- [ ] Deposits: chain watcher, confirmation policy, credit only after N confirmations
- [ ] Withdrawals: whitelist, 2FA, hot-wallet float + cold storage, per-asset daily caps
- [ ] Admin console with dual-control for sensitive actions

### V2 — Production hardening
- [ ] **Raft-replicated engine cluster** — one leader per symbol, deterministic follower replay
- [ ] Settlement projector: WAL → ledger transactions, idempotent apply, divergence alarm
- [ ] **Proof of Reserves**: Merkle tree of liabilities + on-chain attestation
- [ ] Fee engine: maker/taker tiers, fee in quote asset, deterministic rounding rules
- [ ] KYC/AML hooks (provider-agnostic interface), sanctions screening, travel-rule data capture
- [ ] Circuit breakers: price bands, volatility halts, trading pause per symbol
- [ ] Sequence-gap detection on the client with automatic resync (no silent divergence)
- [ ] Multi-region read replicas for API; single-writer region per symbol
- [ ] Reconciliation jobs: engine log ↔ ledger ↔ chain ↔ custody
- [ ] Chaos suite: kill engine leader mid-match, partition Raft, corrupt a snapshot, replay from zero

### V3 — Scale & product
- [ ] Sharded engine fleet: 1,000+ symbols, consistent-hashed placement, automatic rebalancing
- [ ] Margin / perpetual futures (portfolio-margin risk engine — a different book)
- [ ] Market-maker program with rebates and connection quotas
- [ ] Sub-account architecture for institutional clients
- [ ] Real-time risk dashboard (exposure, VaR, open interest)
- [ ] Public audit endpoint + downloadable ledger proofs

---

## Architecture

```mermaid
flowchart TB
    subgraph clients[Clients]
        WEB[Web / Mobile]
        MM[Market Makers<br/>co-located WS]
        BOT[API Bots]
    end

    subgraph edge[Edge]
        LB[L7 LB + TLS<br/>connection sharding]
        WAF[WAF / DDoS]
    end

    subgraph gw[Gateway Tier — stateless Go]
        WSG[WebSocket Gateway<br/>1M conns, fan-out tree]
        API[REST API<br/>orders, wallet, account]
    end

    subgraph risk[Risk & Admission]
        RISK[Pre-trade Risk<br/>limits, bands, self-trade, rate]
    end

    subgraph engine[Matching Engine — the core]
        SEQ[Sequencer<br/>single writer per symbol]
        MATCH[Order Book<br/>price-time priority, in-memory]
        WAL[(WAL<br/>fsync before ack)]
        SNAP[(Snapshots)]
    end

    subgraph repl[Raft Replication]
        R1[Leader]
        R2[Follower]
        R3[Follower]
    end

    subgraph settle[Settlement & Ledger]
        PROJ[Projector<br/>WAL → ledger]
        PG[(PostgreSQL<br/>double-entry ledger<br/>SERIALIZABLE)]
        CH[(ClickHouse<br/>trades, analytics)]
    end

    subgraph chain[Blockchain]
        WATCH[Deposit Watchers]
        CUST[Custody<br/>hot float / cold vault]
        SIG[Withdrawal Signer<br/>HSM, 2-of-3]
    end

    subgraph mktdata[Market Data Plane]
        PUB[Publisher<br/>serialize once]
        RLY[Relay Tier<br/>1 : 10,000 fan-out]
    end

    WEB & MM & BOT --> WAF --> LB
    LB --> WSG & API
    API --> RISK --> SEQ
    SEQ --> MATCH --> WAL
    WAL --> R1 --> R2 & R3
    WAL --> PUB --> RLY --> WSG
    WAL --> PROJ --> PG
    PROJ --> CH
    WATCH --> PG
    API --> SIG --> CUST
```

### Why the engine is a single goroutine per symbol

The order book is the one component where parallelism is a *bug*, not a feature. Two concurrent writers to
one book is a race; a mutex is a latency cliff; optimistic concurrency is a retry storm. A single writer per
symbol gives:

- **Determinism** — same input log ⇒ same output, bit for bit, on every follower.
- **No locks on the hot path** — the match loop is a tight in-memory loop, ~sub-microsecond per order.
- **A trivially correct WAL** — append order *is* commit order.
- **Cheap horizontal scale** — 1,000 symbols = 1,000 independent state machines.

CPU is irrelevant here; 50k orders/s is a rounding error for a tight loop. The real bottleneck is **durability**
and **sequencing**, and both are solved by batching.

---

## Order placement — the money path

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant A as API Gateway
    participant K as Risk
    participant E as Engine (leader)
    participant W as WAL
    participant R as Raft followers
    participant P as Ledger Projector
    participant M as Market Data

    C->>A: POST /orders (idempotency-key: uuid)
    A->>A: auth, rate limit, replay idempotency key
    A->>K: pre-trade checks (balance, limits, bands)
    K-->>A: OK / reject(code)
    A->>E: submit(order, seq)
    E->>E: match in memory (price-time priority)
    E->>W: append events (order_accepted, fills)
    W->>W: fsync  ◀── durability boundary
    W-->>R: replicate to quorum
    E-->>A: ack + fills
    A-->>C: 200 {order_id, status, fills}
    Note over W,P: async, ordered, idempotent
    W->>P: stream events
    P->>P: apply double-entry postings (SERIALIZABLE)
    P->>P: assert SUM(debits) = SUM(credits)
    W->>M: publisher serializes update once
    M-->>C: fan-out to 1M subscribers
```

**The ack is honest.** We never tell a client "filled" before the fill is durable in a quorum of the WAL.
Everything downstream of the WAL is asynchronous and rebuildable — which is precisely why it can be fast.

---

## ACID — and why this is the part that gets graded

This is where a crypto exchange differs from a normal service: **every number is someone's money, and there
are no "eventually consistent" balances.**

### The ledger

Double-entry, append-only, in **integer minor units** (`int64` per asset with an explicit `decimals`; never
`float64`, never `REAL`).

```sql
-- Accounts are (user, asset) pairs. Balances are DERIVED, never assigned.
CREATE TABLE ledger_accounts (
    account_id  BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL,
    asset       TEXT   NOT NULL,
    kind        SMALLINT NOT NULL,   -- 1 available, 2 reserved, 3 fee, 4 system
    UNIQUE (user_id, asset, kind)
);

CREATE TABLE ledger_entries (
    entry_id    BIGSERIAL PRIMARY KEY,
    tx_id       UUID   NOT NULL,           -- one business event = one tx
    account_id  BIGINT NOT NULL REFERENCES ledger_accounts(account_id),
    asset       TEXT   NOT NULL,
    amount      BIGINT NOT NULL,           -- signed, minor units
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (amount <> 0)
);
CREATE INDEX ledger_tx ON ledger_entries (tx_id);
CREATE INDEX ledger_account ON ledger_entries (account_id, entry_id);

-- Every tx must balance to zero, per asset. Enforced by the projector + a periodic global check:
--   SELECT asset, SUM(amount) FROM ledger_entries GROUP BY asset HAVING SUM(amount) <> 0;  -- must be empty
```

**Reserve → settle is two phases.** Placing a buy order moves quote currency from `available` to
`reserved` in one transaction. On fill, `reserved` is consumed and the base asset is credited. Cancellation
returns the remainder to `available`. There is no moment in time when a user can spend money twice, because
the reservation is committed before the order ever reaches the engine.

### Isolation levels — chosen per operation, not globally

| Operation | Isolation | Why |
|---|---|---|
| Place order (reserve funds) | `READ COMMITTED` + `SELECT ... FOR UPDATE` on the account rows | Row-level serialization; deadlock-free by ordering account IDs ascending |
| Settle a fill | `SERIALIZABLE` | Cross-account transfer; retry on `40001` is deterministic and bounded |
| Withdrawal | `SERIALIZABLE` + idempotency unique index | Cannot over-withdraw under any interleaving |
| Fee accrual | `READ COMMITTED`, append-only | Insert-only, no read-modify-write |
| Balance display | Replica read, `REPEATABLE READ` | Never block the hot path for a screen refresh |

### The invariants the system will page you about

| Invariant | Check | Frequency |
|---|---|---|
| Global balance | `SUM(amount) = 0` per asset | 60 s |
| No negative balances | `available >= 0 AND reserved >= 0` for every account | 60 s |
| Engine↔ledger agreement | Σ fills in WAL == Σ settled entries | 5 min |
| Custody↔ledger agreement | On-chain balance ≥ ledger liabilities for each asset | 5 min |
| Order state monotonicity | No `FILLED → CANCELED`, no fill after expiry | Continuous |
| Sequence continuity | WAL `seq` has no gaps per symbol | Continuous |

Any violation pages on-call and **halts new orders for the affected asset** until resolved. Halting is a
feature: an exchange that keeps trading while its books disagree is committing a crime.

### Idempotency everywhere

- Client-supplied `Idempotency-Key` on every mutating REST call; unique index, cached response replayed.
- Engine events carry `(symbol, seq)`; projector dedupes on it before applying.
- Chain deposits keyed on `(tx_hash, log_index)`; reorgs handled by confirmation depth + rollback window.
- Withdrawals keyed on `(user_id, client_request_id)`.

---

## The hard problems

Every row here is something that has caused real exchanges to lose real money.

| # | Problem | What actually happens | Defense |
|---|---|---|---|
| 1 | **Double-spend via concurrent orders** | Two requests read the same balance and both reserve it | Reservation committed before sequencing; `FOR UPDATE` in ascending account order; `SERIALIZABLE` on settle |
| 2 | **Lost order on crash** | Ack returned, process dies, WAL not flushed → phantom fill | **fsync before ack**, and ack only after quorum replication |
| 3 | **Non-deterministic replay** | Follower diverges from leader after restart (map iteration, float, clock) | No floats, no wall-clock in match logic, no map-order dependence, deterministic ordering, hash-compare snapshots every N events |
| 4 | **Duplicate fills on retry** | Network retry re-applies a fill | Projector dedupe on `(symbol, seq)`; ledger `tx_id` unique |
| 5 | **Ledger drift** | Bugs accumulate silently until the books don't balance | Per-minute global invariant check + halt-on-violation |
| 6 | **Wash trading / self-trade** | Two orders from the same beneficial owner match and fake volume | Self-trade prevention modes (cancel-resting / cancel-taker / cancel-both), maker identity on every order |
| 7 | **Market-data divergence** | Client's book drifts from exchange because a diff was dropped | Sequence numbers on every message; client detects gap and resyncs from snapshot |
| 8 | **Fan-out meltdown** | 100M msg/s if you serialize per connection | Serialize **once** per symbol, relay tree 1 → 10k, write raw bytes; slow clients are disconnected, never buffered unboundedly |
| 9 | **Hot symbol** | BTC-USDT gets 80% of traffic | Symbol is the shard key; the hot symbol owns a whole core and its own WAL segment — *that is fine by design* |
| 10 | **Withdrawal drain** | Key compromise or logic bug empties the hot wallet | Hot float capped (e.g. 5% of assets), 2-of-3 HSM signing, velocity limits, manual approval above threshold, anomaly alerts |
| 11 | **Chain reorg** | Deposit credited, then the block is orphaned | Credit only after N confirmations; reorg rollback window; clawback as a ledger tx, never a DELETE |
| 12 | **Clock-based ordering** | Two fills ordered differently on two nodes | Sequence numbers are authoritative; timestamps are metadata only |
| 13 | **Raft split-brain** | Two leaders accept orders | Terms + quorum write; engine refuses to match without a valid leader lease |
| 14 | **Backpressure collapse** | Market data spike starves order entry | Separate CPU pools, separate NIC queues, order entry gets priority; market data may be shed, orders may not |
| 15 | **Silent rounding loss** | Fees computed in float; 0.00000001 vanishes per trade × 50M trades | Integer minor units, explicit rounding direction documented per fee rule, dust ledger account to absorb remainders |
| 16 | **Regulatory "where is the money"** | Can't prove solvency | Proof of Reserves: Merkle tree of (user, balance), root published on-chain, reproducible by anyone |
| 17 | **Fat-finger order** | Market order with 1000× intended size | Notional limits per tier, price bands vs. index, max order size, cancel-on-disconnect |
| 18 | **Snapshot corruption** | Restore from a corrupt snapshot → wrong book | Snapshots are hash-chained; replay verifies against the WAL from the last known-good seq |

---

## Scaling plan by phase

The engine is not the scaling problem — it never will be at 50k orders/s. The problems are **connections,
fan-out, ledger write amplification, and sequencing**.

| Phase | Concurrency | Bottleneck | Move |
|---|---|---|---|
| **P0** | 10k | Single process | Add WAL + snapshots, separate market data publisher |
| **P1** | 100k | Market data fan-out | Relay tree, serialize-once, binary protocol, diff updates |
| **P2** | 400k | Ledger write rate + API CPU | Batch settlement, shard ledger by asset, read replicas, connection sharding |
| **P3** | **1M** | Socket memory, sequencing, cross-region | Relay tier at 10k conns/pod, per-symbol gapless sequencer, regional read replicas, co-located MM ingress |

### Capacity math

- **Connections:** 1M × ~15 KB/conn ≈ 15 GB across the relay fleet. Go netpoller handles ~100k idle conns
  per core, but we provision **10k conns/pod** so a pod failure disturbs 1% of clients, not 10%.
- **Market data:** 100 updates/s × 1M subscribers = 100M msgs/s delivered. Serialized **once per symbol**
  (~1 KB), then copied as bytes by the relay tree: 100 MB/s of *origin* serialization for the whole exchange.
- **Orders:** 50k/s × ~200 B WAL record = 10 MB/s of WAL. Group-commit at 1 ms intervals turns 50k fsyncs/s
  into 1,000 fsyncs/s. That is the entire trick to low-latency durability.
- **Settlement:** 50k trades/s × 2 postings = 100k ledger inserts/s. Batched `COPY` into partitioned tables
  per asset; partitioned by month; the projection is ~30 s behind and that is acceptable because the WAL is
  the truth.
- **Storage:** 50k trades/s × 86,400 s ≈ 4.3B trades/day worst case → partition, compress, and tier to
  ClickHouse/object storage after 30 days. Realistically far lower.

---

## SLOs

| Service | SLI | Target |
|---|---|---|
| Order entry | p99 ack latency (same region) | < 5 ms |
| Engine | p99 match latency | < 1 ms |
| Market data | p99 publish→client | < 50 ms |
| Market data | sequence gap rate | 0 (gaps trigger resync, never tolerated) |
| Ledger | invariant violations | 0 |
| Withdrawals | p99 time-to-broadcast | < 60 s |
| Availability | order entry | 99.99% |
| Recovery | RTO / RPO | 30 s / 0 |

Error-budget policy: any ledger invariant violation consumes the **entire** monthly budget and freezes
feature releases until a written post-mortem ships.

---

## Tech stack

| Layer | Choice | Why |
|---|---|---|
| Language | **Go 1.22+** | Predictable p99, cheap concurrency, no GC cliffs in the match loop (arena-friendly), single binary |
| Transport | WebSocket (binary), REST, gRPC internal | Binary framing for market data; gRPC for service contracts |
| Engine state | In-memory order book + **append-only WAL** | Determinism and replay; no I/O on the hot path |
| Replication | **Raft** (etcd/raft or Hashicorp raft) | Leader lease + quorum durability; no split-brain |
| Ledger | **PostgreSQL** (partitioned, `SERIALIZABLE`) | Real ACID, proven, auditable SQL |
| Analytics | **ClickHouse** | Trades, fills, tick-level queries at billions of rows |
| Cache / presence | **Redis** | Sessions, rate limits, connection registry — never balances |
| Custody | HSM-backed signer, 2-of-3, hot float + cold vault | Key compromise is the existential risk |
| Observability | OpenTelemetry, Prometheus, Grafana, Jaeger | Every order traced end-to-end by `order_id` |
| Local dev | Docker Compose | Full stack locally, including a fake chain |

### Decision records (ADR summary)

| Decision | Alternative rejected | Reason |
|---|---|---|
| Single-writer engine per symbol | Lock-free concurrent book | Determinism beats throughput we don't need |
| WAL as source of truth | Postgres as source of truth | fsync-batched log is faster *and* replayable; Postgres is a projection |
| Integer minor units | `decimal`/`float` everywhere | Rounding must be explicit and auditable, not implicit |
| Raft | Kafka as the log | We need leader leases and sub-ms local commit, not a 3-broker round trip |
| Event-sourced ledger | Mutable `balances` table | Balances must be *derivable and provable*, not asserted |
| Postgres for ledger | Custom storage engine | Teams that write their own storage engine lose money to their own bugs |
| Relay-tree fan-out | Per-connection serialization | 100M msg/s requires serialize-once |
| Halt on invariant violation | Log and continue | An exchange trading on bad books is a liability, not a product |

---

## Repository layout (planned)

```
qq-exchange-crypto/
├── cmd/
│   ├── gateway/         # REST + WebSocket edge
│   ├── engine/          # sequencer + order book + WAL
│   ├── projector/       # WAL → ledger
│   ├── walletsvc/       # deposits, withdrawals, chain watchers
│   └── mdsvc/           # market data publisher + relays
├── internal/
│   ├── orderbook/       # price-time priority, deterministic
│   ├── matching/        # order types, self-trade prevention
│   ├── ledger/          # double-entry, invariants
│   ├── risk/            # pre-trade checks, bands, limits
│   ├── wal/             # append, fsync, snapshot, replay
│   ├── raft/            # replication + leader lease
│   ├── marketdata/      # serialization, relay tree, gap detection
│   └── domain/          # money types (integer minor units), order state machine
├── migrations/
├── deploy/              # compose, k8s, terraform
├── loadtest/            # 1M-conn WS simulator, 50k orders/s generator
├── docs/
│   ├── ARCHITECTURE.md  # deep design, invariants, sequences
│   ├── LEDGER.md        # accounting rules, fee math, rounding
│   ├── SECURITY.md      # custody model, threat model
│   └── adr/
└── README.md
```

---

## Roadmap

| Milestone | Deliverable | Definition of done |
|---|---|---|
| M0 | Skeleton + Compose + CI | Postgres, Redis, engine, gateway up locally; CI green |
| M1 | Ledger + deposits + balances | Deposit credits a balance; invariant check passes |
| M2 | Order book + matching | Limit/market/IOC/FOK, price-time priority, property tests |
| M3 | WAL + crash recovery | `kill -9` mid-match → replay → identical book hash |
| M4 | Raft replication | Kill leader → failover < 30 s, zero committed orders lost |
| M5 | Market data + WebSocket fan-out | 100k concurrent clients, zero sequence gaps |
| M6 | Withdrawals + custody model | 2-of-3 signing, velocity limits, cold storage |
| M7 | Proof of Reserves | Merkle root published, balance provable by a user |
| M8 | 1M-connection + 50k orders/s load test | Published capacity report with real numbers |

---

## What this project demonstrates

- **Determinism as an engineering discipline** — no floats, no wall clocks, no map-order dependence in the match path
- **Real double-entry accounting**, not a `balances` table that gets `UPDATE`d
- Isolation levels chosen per operation, with the reasoning written down
- Recovery designed as replay from a log, with measurable RTO/RPO
- Security and custody treated as first-class (HSM, hot-float caps, Proof of Reserves)
- Correct identification of the *real* bottlenecks at scale: fan-out and sequencing, not the matcher

---

## License

MIT
