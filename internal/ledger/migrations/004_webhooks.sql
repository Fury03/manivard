-- M6: webhook subscriptions, deliveries and attempts. The outbox becomes append-only too.

CREATE TABLE webhook_subscriptions (
    id          text PRIMARY KEY,
    url         text NOT NULL,
    secret      text NOT NULL,
    event_types text[] NOT NULL DEFAULT '{}', -- empty: every type
    disabled    boolean NOT NULL DEFAULT false,
    after_seq   bigint NOT NULL,               -- receives only outbox events after this position
    created_at  timestamptz NOT NULL
);

-- Outbox events the dispatcher has turned into deliveries.
CREATE TABLE outbox_fanned_out (
    event_id text PRIMARY KEY REFERENCES outbox_events (id),
    at       timestamptz NOT NULL
);

CREATE TABLE webhook_deliveries (
    id              bigserial PRIMARY KEY,
    event_id        text NOT NULL REFERENCES outbox_events (id),
    subscription_id text NOT NULL REFERENCES webhook_subscriptions (id),
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    lease_until     timestamptz,
    last_error      text NOT NULL DEFAULT '',
    delivered_at    timestamptz,
    created_at      timestamptz NOT NULL,
    UNIQUE (event_id, subscription_id)
);
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (next_attempt_at, id) WHERE status = 'pending';

CREATE TABLE webhook_attempts (
    id          bigserial PRIMARY KEY,
    delivery_id bigint NOT NULL REFERENCES webhook_deliveries (id),
    n           integer NOT NULL,
    at          timestamptz NOT NULL,
    status_code integer NOT NULL, -- 0: no response
    error       text NOT NULL,
    duration_us bigint NOT NULL
);
CREATE INDEX webhook_attempts_delivery ON webhook_attempts (delivery_id, id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['outbox_events', 'outbox_fanned_out', 'webhook_attempts'] LOOP
        EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION manivard_append_only()', t || '_append_only', t);
        EXECUTE format('CREATE TRIGGER %I BEFORE TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION manivard_append_only()', t || '_no_truncate', t);
        EXECUTE format('REVOKE UPDATE, DELETE, TRUNCATE ON %I FROM PUBLIC', t);
    END LOOP;
END $$;
