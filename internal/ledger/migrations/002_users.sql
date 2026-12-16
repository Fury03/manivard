-- Demo exchange accounts. A user's id is the mux id in their W... address. New ids
-- start at 10001 so they never collide with the ids used in the M1 to M4 testnet runs.
CREATE SEQUENCE IF NOT EXISTS user_ids START 10001;
CREATE TABLE IF NOT EXISTS users (
    id         numeric(20, 0) PRIMARY KEY DEFAULT nextval('user_ids'),
    created_at timestamptz NOT NULL DEFAULT now()
);
