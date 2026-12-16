-- Reconciliation tasks record when and how they were closed.
ALTER TABLE reconciliation_tasks ADD COLUMN closed_at timestamptz;
ALTER TABLE reconciliation_tasks ADD COLUMN resolution text NOT NULL DEFAULT '';
