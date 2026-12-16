-- 003: the financial core (M5). Deposits get a lifecycle state; payment intents,
-- decision records, an append-only journal with a balance projection, an outbox and
-- reconciliation tasks are added; deposits recorded before this migration get opening
-- entries; the old balances table is checked against the projection and dropped.
-- Spec: docs/deposit-lifecycle.md.

-- Refuses UPDATE, DELETE and TRUNCATE on the append-only tables.
CREATE FUNCTION manivard_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% is append-only: % refused', TG_TABLE_NAME, TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;

-- The transition table, as in lifecycle.Transitions (a test keeps them equal). '' is "new".
CREATE TABLE allowed_transitions (
    from_state text NOT NULL,
    to_state   text NOT NULL,
    actor      text NOT NULL,
    PRIMARY KEY (from_state, to_state, actor)
);
INSERT INTO allowed_transitions (from_state, to_state, actor) VALUES
    ('', 'detected', 'watcher'),
    ('detected', 'attributed', 'watcher'),
    ('detected', 'unattributed', 'watcher'),
    ('attributed', 'verification_pending', 'umbra'),
    ('verification_pending', 'verified', 'umbra'),
    ('verification_pending', 'held', 'umbra'),
    ('verification_pending', 'quarantined', 'umbra'),
    ('held', 'verification_pending', 'umbra'),
    ('verified', 'credit_pending', 'ledger'),
    ('credit_pending', 'credited', 'ledger'),
    ('credit_pending', 'credit_failed', 'ledger'),
    ('credit_failed', 'credit_pending', 'reconciler'),
    ('credit_failed', 'reconciliation_required', 'reconciler'),
    ('held', 'credit_pending', 'operator'),
    ('quarantined', 'credit_pending', 'operator'),
    ('quarantined', 'refunded', 'operator'),
    ('unattributed', 'reconciliation_required', 'reconciler'),
    ('held', 'reconciliation_required', 'reconciler'),
    ('quarantined', 'reconciliation_required', 'reconciler'),
    ('', 'credited', 'migration'),
    ('', 'held', 'migration'),
    ('', 'quarantined', 'migration'),
    ('', 'unattributed', 'migration');

-- Payment intents. Their mux ids start at 2^32, above every top-up account id.
CREATE SEQUENCE intent_mux_ids START 4294967296 MINVALUE 4294967296;
CREATE TABLE payment_intents (
    id          text PRIMARY KEY,
    mux_id      numeric(20, 0) NOT NULL UNIQUE DEFAULT nextval('intent_mux_ids') CHECK (mux_id >= 4294967296),
    customer_id text NOT NULL,
    order_id    text NOT NULL DEFAULT '',
    asset       text NOT NULL,
    amount      numeric(39, 0) NOT NULL CHECK (amount > 0),
    received    numeric(39, 0) NOT NULL DEFAULT 0 CHECK (received >= 0),
    status      text NOT NULL CHECK (status IN ('open', 'partially_paid', 'paid', 'expired')),
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL,
    paid_at     timestamptz
);
CREATE UNIQUE INDEX payment_intents_order ON payment_intents (customer_id, order_id) WHERE order_id <> '';
CREATE INDEX payment_intents_open ON payment_intents (expires_at) WHERE status IN ('open', 'partially_paid');

-- Deposits: the mux id keeps its column under its real name; the verdict becomes the
-- latest decision's, empty for a deposit Umbra never saw.
ALTER TABLE deposits RENAME COLUMN user_id TO mux_id;
ALTER TABLE deposits ALTER COLUMN verdict DROP NOT NULL;
ALTER TABLE deposits
    ADD COLUMN state          text,
    ADD COLUMN customer_id    text,
    ADD COLUMN intent_id      text REFERENCES payment_intents (id),
    ADD COLUMN intent_match   text,
    ADD COLUMN holding        text NOT NULL DEFAULT '',
    ADD COLUMN decision_id    bigint,
    ADD COLUMN reason_codes   jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN policy_id      text,
    ADD COLUMN policy_version integer,
    ADD COLUMN decided_at     timestamptz,
    ADD COLUMN retry          boolean NOT NULL DEFAULT false;
CREATE INDEX deposits_intent ON deposits (intent_id) WHERE intent_id IS NOT NULL;
CREATE INDEX deposits_mux ON deposits (mux_id);

CREATE TABLE deposit_transitions (
    id         bigserial PRIMARY KEY,
    deposit_id bigint NOT NULL REFERENCES deposits (id),
    from_state text NOT NULL,
    to_state   text NOT NULL,
    actor      text NOT NULL,
    reason     text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (from_state, to_state, actor) REFERENCES allowed_transitions
);
CREATE INDEX deposit_transitions_deposit ON deposit_transitions (deposit_id, id);

-- Umbra's decision records. record is the whole umbra.Decision, evidence included.
CREATE TABLE decisions (
    id                  bigserial PRIMARY KEY,
    deposit_id          bigint NOT NULL REFERENCES deposits (id),
    decision            text NOT NULL CHECK (decision IN ('credit', 'hold', 'quarantine')),
    reason_codes        jsonb NOT NULL,
    evidence_source     text NOT NULL,
    evidence_hash       text NOT NULL,
    evidence_fetched_at timestamptz NOT NULL,
    policy_id           text NOT NULL,
    policy_version      integer NOT NULL,
    evaluated_at        timestamptz NOT NULL,
    record              jsonb NOT NULL
);
CREATE INDEX decisions_deposit ON decisions (deposit_id, id);
ALTER TABLE deposits ADD FOREIGN KEY (decision_id) REFERENCES decisions (id);

-- The journal. An entry is for one deposit and one asset; its kind is unique per deposit.
CREATE TABLE journal_entries (
    id             bigserial PRIMARY KEY,
    deposit_id     bigint NOT NULL REFERENCES deposits (id),
    kind           text NOT NULL CHECK (kind IN ('credit', 'hold', 'quarantine', 'unattributed', 'refund')),
    asset          text NOT NULL,
    memo           text NOT NULL,
    tx_hash        text NOT NULL,
    customer_id    text,
    intent_id      text REFERENCES payment_intents (id),
    decision_id    bigint REFERENCES decisions (id),
    policy_id      text,
    policy_version integer,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (deposit_id, kind)
);
CREATE TABLE journal_lines (
    id       bigserial PRIMARY KEY,
    entry_id bigint NOT NULL REFERENCES journal_entries (id),
    account  text NOT NULL,
    side     text NOT NULL CHECK (side IN ('debit', 'credit')),
    amount   numeric(39, 0) NOT NULL CHECK (amount > 0)
);
CREATE INDEX journal_lines_entry ON journal_lines (entry_id);

-- Every entry balances, checked when the transaction commits, whichever table was written.
CREATE FUNCTION journal_entry_balanced() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    eid bigint;
    debits numeric;
    credits numeric;
    n integer;
BEGIN
    IF TG_TABLE_NAME = 'journal_entries' THEN eid := NEW.id; ELSE eid := NEW.entry_id; END IF;
    SELECT coalesce(sum(amount) FILTER (WHERE side = 'debit'), 0),
           coalesce(sum(amount) FILTER (WHERE side = 'credit'), 0), count(*)
      INTO debits, credits, n
      FROM journal_lines WHERE entry_id = eid;
    IF n < 2 OR debits <> credits THEN
        RAISE EXCEPTION 'journal entry % does not balance: % lines, debits %, credits %', eid, n, debits, credits
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER journal_entries_balanced AFTER INSERT ON journal_entries
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION journal_entry_balanced();
CREATE CONSTRAINT TRIGGER journal_lines_balanced AFTER INSERT ON journal_lines
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION journal_entry_balanced();

-- Balances are a projection of the journal, kept in the same transaction as each line.
CREATE TABLE account_balances (
    account text NOT NULL,
    asset   text NOT NULL,
    debits  numeric(39, 0) NOT NULL DEFAULT 0,
    credits numeric(39, 0) NOT NULL DEFAULT 0,
    PRIMARY KEY (account, asset)
);
CREATE FUNCTION project_journal_line() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO account_balances (account, asset, debits, credits)
    SELECT NEW.account, e.asset,
           CASE WHEN NEW.side = 'debit' THEN NEW.amount ELSE 0 END,
           CASE WHEN NEW.side = 'credit' THEN NEW.amount ELSE 0 END
      FROM journal_entries e WHERE e.id = NEW.entry_id
    ON CONFLICT (account, asset) DO UPDATE
        SET debits = account_balances.debits + EXCLUDED.debits,
            credits = account_balances.credits + EXCLUDED.credits;
    RETURN NULL;
END $$;
CREATE TRIGGER journal_lines_project AFTER INSERT ON journal_lines
    FOR EACH ROW EXECUTE FUNCTION project_journal_line();

-- Events, written in the same transaction as the change that caused them (delivery: M6).
CREATE TABLE outbox_events (
    seq        bigserial UNIQUE, -- write order
    id         text PRIMARY KEY,
    type       text NOT NULL,
    deposit_id bigint REFERENCES deposits (id),
    intent_id  text REFERENCES payment_intents (id),
    data       jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE reconciliation_tasks (
    id         bigserial PRIMARY KEY,
    type       text NOT NULL,
    deposit_id bigint REFERENCES deposits (id),
    intent_id  text REFERENCES payment_intents (id),
    detail     text NOT NULL,
    status     text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    created_at timestamptz NOT NULL DEFAULT now()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['journal_entries', 'journal_lines', 'decisions', 'deposit_transitions'] LOOP
        EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION manivard_append_only()', t || '_append_only', t);
        EXECUTE format('CREATE TRIGGER %I BEFORE TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION manivard_append_only()', t || '_no_truncate', t);
        EXECUTE format('REVOKE UPDATE, DELETE, TRUNCATE ON %I FROM PUBLIC', t);
    END LOOP;
END $$;

-- Opening entries for deposits recorded before the lifecycle (M1 to M4 testnet runs).
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM deposits WHERE verdict = 'refund') THEN
        RAISE EXCEPTION 'a deposit has verdict refund; migration 003 does not know how to open it';
    END IF;
END $$;

UPDATE deposits SET
    state = CASE
        WHEN mux_id IS NULL THEN 'unattributed'
        WHEN verdict = 'credit' THEN 'credited'
        WHEN verdict = 'quarantine' THEN 'quarantined'
        ELSE 'held' END,
    customer_id = mux_id::text;
UPDATE deposits SET
    holding = CASE state
        WHEN 'credited' THEN 'customer:' || customer_id
        WHEN 'quarantined' THEN 'quarantine'
        WHEN 'held' THEN 'held'
        ELSE 'unattributed' END,
    intent_match = CASE WHEN state = 'credited' THEN 'top_up' END
WHERE amount > 0;

INSERT INTO deposit_transitions (deposit_id, from_state, to_state, actor, reason, at)
SELECT id, '', state, 'migration', 'recorded before the lifecycle existed; state from the old verdict ' || verdict, recorded_at
  FROM deposits ORDER BY id;

WITH e AS (
    INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash, customer_id, created_at)
    SELECT id,
           CASE state WHEN 'credited' THEN 'credit' WHEN 'held' THEN 'hold'
                      WHEN 'quarantined' THEN 'quarantine' ELSE 'unattributed' END,
           asset, 'opening entry (migration 003)', tx_hash, customer_id, recorded_at
      FROM deposits WHERE amount > 0 ORDER BY id
    RETURNING id, deposit_id
)
INSERT INTO journal_lines (entry_id, account, side, amount)
SELECT e.id, l.account, l.side, d.amount
  FROM e JOIN deposits d ON d.id = e.deposit_id
 CROSS JOIN LATERAL (VALUES (1, 'custody', 'debit'), (2, d.holding, 'credit')) AS l (n, account, side)
 ORDER BY e.id, l.n;

-- The projection must give every customer exactly the balance the old table had.
DO $$
DECLARE bad text;
BEGIN
    SELECT string_agg(coalesce(b.user_id::text, p.customer) || ' ' || coalesce(b.asset, p.asset), ', ') INTO bad
      FROM balances b
      FULL JOIN (SELECT substr(account, 10) AS customer, asset, credits - debits AS amount
                   FROM account_balances WHERE account LIKE 'customer:%') p
        ON p.customer = b.user_id::text AND p.asset = b.asset
     WHERE coalesce(b.amount, 0) <> coalesce(p.amount, 0);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'opening entries do not match the old balances for: %', bad;
    END IF;
END $$;
DROP TABLE balances;

ALTER TABLE deposits ALTER COLUMN state SET NOT NULL;
ALTER TABLE deposits ADD CHECK (state IN ('detected', 'attributed', 'unattributed', 'verification_pending',
    'verified', 'held', 'quarantined', 'credit_pending', 'credited', 'credit_failed', 'refunded',
    'reconciliation_required'));
CREATE INDEX deposits_state ON deposits (state) WHERE state NOT IN ('credited', 'refunded');
