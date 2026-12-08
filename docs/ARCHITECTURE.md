# Architecture — QQ Exchange Crypto

Deep-dive companion to the [README](../README.md). This is the source of truth for deterministic execution,
ledger postings, recovery, and the market-data protocol.

## Implemented slice and boundary

The current code implements integer ticks/atoms, price-time matching with per-symbol locks and sequences,
REST placement/cancel/book/trade endpoints, process-local idempotency keys, and a single-node JSON command
WAL. When `DATABASE_URL` is configured, it also enables API-key paper accounts, balance reservations, and
double-entry settlement/release in Postgres transactions. The API fsyncs accepted commands before reply and
replays the log to rebuild books and idempotently retry ledger projections on startup. Gamification progress
is derived from recorded paper orders and fills. See the [Engineering Handbook](index.md) and [Operations
guide](OPERATIONS.md) for the exact path and limits.

Quorum replication, atomic distributed commit across the WAL and database, WebSocket market-data recovery,
multinode market leadership, risk collars, and measured 1M concurrency are not implemented. The local WAL
demonstrates single-node recovery only and is not a consensus system or production financial ledger.

---

## 1. Design principles

1. **The WAL is the truth.** Everything else — the in-memory book, the Postgres ledger, the analytics
   tables, the dashboards — is a deterministic function of the log. If a projection is wrong, delete it and
   rebuild; do not patch it.
2. **One deterministic writer per symbol.** No shared mutable state across goroutines in the match path.
3. **Money is an integer.** `int64` minor units + explicit `decimals` per asset. Floats are banned at the
   type level (`domain.Money` has no `float64` conversion constructor).
4. **Durability before acknowledgement.** An ack means "committed to a quorum of the WAL", never "probably
   fine".
5. **Halt before you lie.** Any invariant violation halts the affected asset and pages on-call.
6. **Fail closed.** Unknown order state, missing leader lease, or failed risk check ⇒ reject. Never "assume".

---

## 2. Component responsibilities

| Component | Owns | Scaling axis |
|---|---|---|
| `gateway` | TLS, auth, rate limits, connection registry | connections |
| `risk` | pre-trade checks, bands, limits, self-trade policy | orders/s |
| `engine` | sequencer, order book, matching, WAL, snapshots | **symbol** (1 core each) |
| `raft` | replication, leader lease, membership | symbols per node |
| `projector` | WAL → ledger postings, reconciliation | ledger write rate |
| `mdsvc` | serialize market data once, relay tree | subscribers |
| `walletsvc` | deposit watchers, withdrawal signing, custody | chains × assets |

---

## 3. Order book

### 3.1 Data structure

```
OrderBook (per symbol)
├── bids: MaxHeap by (price DESC, seq ASC)
├── asks: MinHeap by (price ASC,  seq ASC)
├── orders: map[OrderID]*Order        // O(1) cancel lookup
├── priceIdx: map[Price]*PriceLevel   // price-time FIFO list per level
└── seq: uint64                        // gapless, monotonic, per symbol
```

- **Price-time priority** falls out of the comparator: better price first; ties broken by ascending `seq`.
- Cancel is `O(1)` lookup + `O(1)` removal from a doubly-linked level (splice), which is why cancels are cheap
  even at 50k/s.
- Amortised best-price peek is `O(1)`; the heap is only rebuilt when a level empties.
- A symbol's book is single-threaded. **That is the design.** 50k orders/s in a tight loop is well under a
  single core.

### 3.2 Matching (deterministic pseudocode)

```
func (b *Book) Submit(o Order) []Event {
    if o.Type == Limit && crosses(o, bestOpposite(o)) {
        fills := b.matchAggressive(o)        // consumes resting orders, emits Fill
    }
    if remaining(o) > 0 && o.TimeInForce == GTC {
        b.rest(o)                            // price-time insert
    }
    if o.TimeInForce == IOC || FOK && unfilled(o) > 0 {
        cancelRemainder(o)
    }
    return events                            // appended to WAL in this exact order
}
```

Rules that make it deterministic:

- No `map` iteration in the match path. Levels are traversed by ordered linked list.
- No wall clock. Every event carries the sequencer's `seq`; timestamps are metadata only.
- No `float`. Prices and quantities are `int64` minor units.
- No randomness. Self-trade prevention uses an explicit, configured policy — never "whichever came first".
- Self-trade modes: `CANCEL_RESTING`, `CANCEL_TAKER`, `CANCEL_BOTH`, `ALLOW` (only for configured MM accounts).

### 3.3 Order types

| Type | Behaviour |
|---|---|
| `LIMIT GTC` | Match what crosses, rest the remainder |
| `LIMIT IOC` | Match what crosses, cancel remainder |
| `LIMIT FOK` | All-or-nothing; pre-checked against available depth |
| `MARKET` | Match against book up to a slippage cap; reject if the cap would be breached |
| `STOP` / `STOP_LIMIT` | Triggered by last trade price crossing the stop; then behaves as limit/market |
| `POST_ONLY` | Reject if it would cross (maker-only) |

---

## 4. WAL and recovery

### 4.1 Record format

```
┌────────────┬──────────┬────────┬──────────────┬─────────────┐
│ seq (u64)  │ type u8  │ len u32│ payload      │ crc32c u32  │
└────────────┴──────────┴────────┴──────────────┴─────────────┘
```

Types: `ORDER_ACCEPTED`, `ORDER_REJECTED`, `FILL`, `ORDER_CANCELED`, `ORDER_EXPIRED`, `TRADING_HALT`,
`TRADING_RESUME`, `SNAPSHOT_MARKER`.

- `crc32c` per record catches torn writes.
- Appends are group-committed: the sequencer collects records for ~1 ms, does **one** `fsync`, then acks all
  of them. 50k orders/s becomes ~1,000 fsyncs/s.
- Segments rotate every 256 MB. Segments are immutable once sealed.

### 4.2 Snapshots

Every 100k events (configurable), the engine writes a snapshot: full book + open-order map + account
reservation summary + `snapshot_seq` + `snapshot_hash` (hash of canonical serialization).

Recovery:

```
1. Load newest snapshot whose hash verifies           → state @ seq S
2. Replay WAL segments from S+1                       → state @ seq N
3. Compare running hash against the hash recorded at N
4. Rebuild open-order index and verify no dangling refs
5. Acquire leader lease before accepting new orders
```

If step 3 mismatches, the node **refuses to become leader** and alarms. A divergent node is worse than a dead
node.

### 4.3 Why not let Postgres be the source of truth?

Because the hot path would then be a network round trip plus a WAL fsync plus MVCC overhead, and the match
would no longer be deterministic — two concurrent transactions could commit in different orders on primary
and replica. The engine's WAL is local, sequential, and totally ordered by construction. Postgres is where
we *account*, not where we *decide*.

---

## 5. Ledger postings

All amounts are signed integers in the asset's minor unit. Positive = debit to the account, negative =
credit. Every `tx_id` sums to zero per asset.

### 5.1 Place a BUY limit order (reserve quote)

| Account | Asset | Amount |
|---|---|---|
| user available | USDT | `-(price × qty)` |
| user reserved | USDT | `+(price × qty)` |

Balances are derived as `SUM(amount)` per account. There is no `UPDATE balances SET ...` anywhere in the
codebase.

### 5.2 Fill (taker buys 0.5 BTC @ 60,000, maker is seller)

| Account | Asset | Amount |
|---|---|---|
| taker reserved | USDT | `-30,000` |
| maker available | USDT | `+30,000` |
| maker reserved | BTC | `-0.5` |
| taker available | BTC | `+0.5` |
| taker fee account | USDT | `-fee` |
| exchange revenue | USDT | `+fee` |

Six postings, two assets, one `tx_id`, one `SERIALIZABLE` transaction. Maker fee is credited as a separate
posting pair (rebate) in the same tx so the fee is never double-counted.

### 5.3 Fee math

```
fee = round_half_up(notional × rate_bps / 10_000)
```

Rounding direction is documented per rule and any remainder is swept to a `dust` system account so the
global sum stays exactly zero. Fees are always charged in the **quote** asset for buys and the **base** asset
for sells, or in a configured fee asset — never silently converted at a guessed price.

### 5.4 Withdrawal

| Account | Asset | Amount |
|---|---|---|
| user available | BTC | `-qty` |
| user reserved | BTC | `+qty` |
| *(on broadcast)* user reserved | BTC | `-qty` |
| network fee account | BTC | `+network_fee` |
| custody outbound | BTC | `+(qty - network_fee)` |

If the broadcast fails, the reserved amount returns to available — as a *compensating transaction*, never
as a `DELETE`.

---

## 6. Risk checks (in order — cheap first)

```
1. auth + 2FA for withdrawals          O(1)
2. rate limit (token bucket)            O(1)
3. symbol enabled + not halted         O(1)
4. order shape valid                    O(1)
5. price band vs index (e.g. ±10%)     O(1)
6. max order notional                  O(1)
7. self-trade policy                    O(1)
8. available balance / reservation      O(1) w/ row lock
9. exposure limit (tier-based)          O(1)
10. cancel-on-disconnect registered     O(1)
```

Checks 1–7 never touch the database, so a garbage request is rejected in microseconds. Only a request that
could actually execute ever locks a balance row. This ordering is what keeps a DDoS of junk orders from
turning into a database problem.

**Circuit breakers:** price bands relative to a volume-weighted index, volatility halts on a % move within a
window, and a global "cancel all open orders" action per symbol. All are themselves WAL events so the halt
is replayable and auditable.

---

## 7. Market data protocol

### 7.1 Messages

| Message | Direction | Payload |
|---|---|---|
| `snapshot` | server→client | full L2 book (top 50 levels + checksum) |
| `diff` | server→client | level updates + **`seq`** |
| `trade` | server→client | price, qty, side, `seq` |
| `ticker` | server→client | rolling 24h stats |
| `order` | server→client | user's own order updates (private channel) |
| `subscribe` | client→server | channel list, auth token for private |

### 7.2 Fan-out

```
engine ──append──> mdsvc publisher ──serialize ONCE per symbol──> relay tier (1:10,000)
                                                                     └─> raw bytes to sockets
```

- The publisher serializes a `diff` frame exactly once per symbol and hands the same byte slice to every
  relay. No per-connection JSON encoding — that is the difference between 100 MB/s and 100 GB/s.
- Relays use bounded per-connection buffers (e.g. 256 KB). A slow client that fills its buffer is
  **disconnected**, not allowed to apply backpressure to the publisher. Market data is shed before order
  entry is ever starved.
- Every frame carries the symbol's `seq`. A client that sees a gap must resync from `snapshot`. The client
  library ships with gap detection built in and a conformance test that deliberately drops a frame.

### 7.3 Connection sharding

1M connections are spread across a relay fleet keyed by `hash(client_id) % N`, with each gateway advertising
its shard in a registry. Deploys drain at 5% with jitter and a resume token so clients reattach without
re-authenticating. A pod failure disturbs ~1% of clients.

---

## 8. Replication and failover

```mermaid
stateDiagram-v2
    [*] --> Follower
    Follower --> Candidate: leader lease expired
    Candidate --> Leader: quorum vote
    Leader --> Follower: higher term observed
    Leader --> Halting: invariant violation
    Halting --> Follower: manual clear + replay verify
```

- One Raft group per symbol (or per shard of symbols on one node). Leader lease must be valid to match.
- Writes require quorum ack **before** the client ack.
- A node that cannot verify its snapshot hash never becomes leader.
- On failover, the new leader replays to the last committed `seq` before serving — clients see a brief
  "engine resyncing" state rather than stale prices.

---

## 9. Custody and security threat model

| Threat | Control |
|---|---|
| Hot-wallet key compromise | Hot float capped (≈5% of assets), keys in HSM, 2-of-3 signing, velocity limits |
| Insider withdrawal | Dual control above threshold, 4-eyes approval, immutable audit log to WORM storage |
| Phishing / session theft | TOTP + device binding, withdrawal address whitelist with 24h cool-off on new addresses |
| Deposit spoofing | Verify against chain RPC, require N confirmations, dedupe on `(tx_hash, log_index)` |
| Reorg | Credit after depth threshold; rollback window; clawback as ledger tx |
| API key leak | Scoped keys (trade-only vs. withdraw), IP allowlist, instant revoke |
| Replay of signed requests | Nonce + timestamp window + idempotency key |
| Supply chain | Pinned deps, SBOM, reproducible builds, signed images |
| DoS on order entry | Rate limits per key, per IP, per account tier; junk orders rejected pre-DB |
| Solvency doubt | Proof of Reserves: Merkle tree of liabilities, published root, user-verifiable inclusion |

---

## 10. Observability

Per-order trace: `order_id` is the trace ID across gateway → risk → engine → WAL → projector → ledger.

Dashboards:

- **Engine** — events/s, match latency p50/p99/p999, book depth, snapshot age, WAL fsync latency
- **Ledger** — postings/s, projection lag, invariant status, dust account balance (should be ~0)
- **Market data** — subscribers, fan-out bytes/s, disconnect rate, sequence-gap alarms
- **Risk** — rejects by reason, band breaches, halt events
- **Custody** — hot float %, pending withdrawals, chain confirmation lag, signer latency

Alerts fire on **SLO burn** and on **invariant violations**; a `SUM(amount) != 0` is a page, not a log line.

---

## 11. Testing strategy (this is what makes it credible)

| Layer | Technique |
|---|---|
| Order book | Property-based tests: invariants (no crossed book, no negative qty, FIFO within level) over random order streams |
| Determinism | Same event log replayed on 2 nodes ⇒ identical state hash, every run, in CI |
| Ledger | Random transaction generator + global `SUM = 0` assertion after every batch |
| Matching | Golden-file tests: fixed input log ⇒ byte-exact expected output |
| Crash | `kill -9` at N random points; assert recovery produces the same hash |
| Raft | Jepsen-style partition injection; assert no committed order is lost and no split-brain accept |
| Market data | Drop-a-frame test asserting client resync |
| Load | 1M WS simulator + 50k orders/s generator, published capacity report |
| Fuzz | Order decoder, WAL record decoder, chain event parser |

---

## 12. ADR index

| ADR | Decision | Status |
|---|---|---|
| 0001 | WAL as system of truth; Postgres as projection | Accepted |
| 0002 | Single-writer, deterministic engine per symbol | Accepted |
| 0003 | Integer minor units; no floating point in domain | Accepted |
| 0004 | Double-entry ledger; balances derived, never assigned | Accepted |
| 0005 | Raft per symbol-shard with leader lease | Accepted |
| 0006 | Serialize-once + relay-tree market data | Accepted |
| 0007 | Group commit at 1 ms for WAL fsync | Accepted |
| 0008 | Reserve→settle two-phase balance model | Accepted |
| 0009 | Halt-on-invariant-violation policy | Accepted |
| 0010 | 2-of-3 HSM signing with capped hot float | Accepted |
