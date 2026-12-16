-- Deposits seen by the watcher, one row per SAC transfer or mint event into the deposit
-- contract. (tx_hash, event_index) is unique: replaying an event inserts nothing.
CREATE TABLE IF NOT EXISTS deposits (
    id             bigserial PRIMARY KEY,
    tx_hash        text        NOT NULL,
    event_index    bigint      NOT NULL,
    event_id       text        NOT NULL,
    ledger         bigint      NOT NULL,
    closed_at      timestamptz NOT NULL,
    contract       text        NOT NULL,
    asset          text        NOT NULL,
    asset_contract text        NOT NULL,
    from_address   text        NOT NULL,
    user_id        numeric(20, 0),
    amount         numeric(39, 0) NOT NULL CHECK (amount >= 0),
    verdict        text        NOT NULL CHECK (verdict IN ('credit', 'hold', 'quarantine', 'refund')),
    reasons        jsonb       NOT NULL,
    recorded_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tx_hash, event_index)
);

-- Credited balances per user and asset ("native" or "CODE:ISSUER").
CREATE TABLE IF NOT EXISTS balances (
    user_id numeric(20, 0) NOT NULL,
    asset   text           NOT NULL,
    amount  numeric(39, 0) NOT NULL CHECK (amount >= 0),
    PRIMARY KEY (user_id, asset)
);

-- Where the watcher resumes. Event ids are zero-padded digits, so byte order ("C") is
-- stream order.
CREATE TABLE IF NOT EXISTS cursors (
    name     text   PRIMARY KEY,
    ledger   bigint NOT NULL,
    event_id text   COLLATE "C" NOT NULL
);
