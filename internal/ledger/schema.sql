CREATE TABLE IF NOT EXISTS paper_accounts (
    id TEXT PRIMARY KEY,
    api_key_sha256 BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS paper_wallets (
    account_id TEXT NOT NULL REFERENCES paper_accounts(id),
    asset TEXT NOT NULL,
    available_atoms BIGINT NOT NULL DEFAULT 0 CHECK (available_atoms >= 0),
    reserved_atoms BIGINT NOT NULL DEFAULT 0 CHECK (reserved_atoms >= 0),
    PRIMARY KEY (account_id, asset)
);

CREATE TABLE IF NOT EXISTS ledger_transactions (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    reference_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS ledger_entries (
    transaction_id TEXT NOT NULL REFERENCES ledger_transactions(id),
    line_no SMALLINT NOT NULL,
    account_id TEXT NOT NULL,
    asset TEXT NOT NULL,
    bucket TEXT NOT NULL CHECK (bucket IN ('AVAILABLE', 'RESERVED', 'SYSTEM')),
    delta_atoms BIGINT NOT NULL CHECK (delta_atoms <> 0),
    PRIMARY KEY (transaction_id, line_no)
);
CREATE INDEX IF NOT EXISTS ledger_entries_account_asset_idx ON ledger_entries(account_id, asset, transaction_id);

CREATE TABLE IF NOT EXISTS exchange_orders (
    order_id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES paper_accounts(id),
    symbol TEXT NOT NULL,
    side TEXT NOT NULL CHECK (side IN ('BUY', 'SELL')),
    limit_price BIGINT NOT NULL CHECK (limit_price > 0),
    quantity BIGINT NOT NULL CHECK (quantity > 0),
    remaining BIGINT NOT NULL CHECK (remaining >= 0),
    status TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS exchange_orders_account_created_idx ON exchange_orders(account_id, created_at DESC);

CREATE TABLE IF NOT EXISTS ledger_events (
    event_id TEXT PRIMARY KEY,
    event_kind TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
