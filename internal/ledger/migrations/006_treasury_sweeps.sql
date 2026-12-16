-- A sweep moves the contract's holding of one asset to the treasury. It belongs to no
-- deposit, so deposit_id may be null; it is unique per transaction and asset instead.
ALTER TABLE journal_entries ALTER COLUMN deposit_id DROP NOT NULL;
ALTER TABLE journal_entries DROP CONSTRAINT journal_entries_kind_check;
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_kind_check
    CHECK (kind IN ('credit', 'hold', 'quarantine', 'unattributed', 'refund', 'sweep'));
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_sweep_has_no_deposit
    CHECK ((kind = 'sweep') = (deposit_id IS NULL));
CREATE UNIQUE INDEX journal_entries_sweep_tx ON journal_entries (tx_hash, asset) WHERE kind = 'sweep';
