package ledger

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Fury03/manivard/internal/deposits/intents"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/umbra"
)

//go:embed migrations/001_init.sql
var migration001 string

//go:embed migrations/002_users.sql
var migration002 string

//go:embed migrations/003_financial_core.sql
var migration003 string

//go:embed migrations/004_webhooks.sql
var migration004 string

//go:embed migrations/005_task_resolution.sql
var migration005 string

//go:embed migrations/006_treasury_sweeps.sql
var migration006 string

// migrations run in order, each once, recorded in schema_migrations.
var migrations = []struct {
	version int
	name    string
	sql     string
}{
	{1, "001_init", migration001},
	{2, "002_users", migration002},
	{3, "003_financial_core", migration003},
	{4, "004_webhooks", migration004},
	{5, "005_task_resolution", migration005},
	{6, "006_treasury_sweeps", migration006},
}

// Postgres is a Store in a Postgres database. Its cursor is kept under name, so one
// database can serve several watchers.
type Postgres struct {
	pool *pgxpool.Pool
	name string
	now  func() time.Time
}

// OpenPostgres connects to url, applies the migrations it has not applied yet, and
// keeps the cursor under name (the deposit contract's id).
func OpenPostgres(ctx context.Context, url, name string) (*Postgres, error) {
	return openPostgres(ctx, url, name, len(migrations))
}

// PoolConfig is the connection pool every Manivard process uses. A database that stops answering must fail a
// request in seconds, not hold it for ever: connecting gives up after 5 s, a statement after 30 s, a transaction left
// open after 60 s, and a connection is replaced after 30 minutes so a half-dead one does not linger.
func PoolConfig(url string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "30000"
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "60000"
	cfg.MaxConns = 8
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnLifetimeJitter = 5 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	return cfg, nil
}

// Ping reports whether the database answers.
func (p *Postgres) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

func openPostgres(ctx context.Context, url, name string, upTo int) (*Postgres, error) {
	cfg, err := PoolConfig(url)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := migrate(ctx, pool, upTo); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool, name: name, now: time.Now}, nil
}

// migrate applies migrations 1..upTo that are not yet recorded, in one transaction,
// holding a lock so two processes starting together do not both apply one.
func migrate(ctx context.Context, pool *pgxpool.Pool, upTo int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('manivard migrate ' || current_schema()))`); err != nil {
		return fmt.Errorf("migrate: lock: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	for _, m := range migrations {
		if m.version > upTo {
			break
		}
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.version).Scan(&done); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		if done {
			continue
		}
		if _, err := tx.Exec(ctx, m.sql); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// Close closes the connection pool.
func (p *Postgres) Close() { p.pool.Close() }

func (p *Postgres) stamp() time.Time { return p.now().UTC().Truncate(time.Microsecond) }

// Cursor implements Store.
func (p *Postgres) Cursor(ctx context.Context) (Cursor, bool, error) {
	var c Cursor
	var l int64
	err := p.pool.QueryRow(ctx, `SELECT ledger, event_id FROM cursors WHERE name = $1`, p.name).Scan(&l, &c.EventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Cursor{}, false, nil
	}
	if err != nil {
		return Cursor{}, false, fmt.Errorf("read cursor: %w", err)
	}
	c.Ledger = uint32(l)
	return c, true, nil
}

func advance(ctx context.Context, tx pgx.Tx, name string, next Cursor) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO cursors (name, ledger, event_id) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET ledger = EXCLUDED.ledger, event_id = EXCLUDED.event_id
		WHERE (cursors.ledger, cursors.event_id) < (EXCLUDED.ledger, EXCLUDED.event_id)`,
		name, int64(next.Ledger), next.EventID)
	if err != nil {
		return fmt.Errorf("advance cursor: %w", err)
	}
	return nil
}

// Advance implements Store.
func (p *Postgres) Advance(ctx context.Context, next Cursor) error {
	return p.inTx(ctx, func(tx pgx.Tx) error { return advance(ctx, tx, p.name, next) })
}

// Rewind implements Store.
func (p *Postgres) Rewind(ctx context.Context, c Cursor) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO cursors (name, ledger, event_id) VALUES ($1, $2, $3)
		ON CONFLICT (name) DO UPDATE SET ledger = EXCLUDED.ledger, event_id = EXCLUDED.event_id`,
		p.name, int64(c.Ledger), c.EventID)
	if err != nil {
		return fmt.Errorf("rewind cursor: %w", err)
	}
	return nil
}

// inTx runs f in a transaction, and runs it again (up to three times) if Postgres
// aborts it as a deadlock or serialization failure. f must be safe to re-run.
func (p *Postgres) inTx(ctx context.Context, f func(pgx.Tx) error) error {
	var err error
	for range 3 {
		if err = p.tryTx(ctx, f); !retryable(err) {
			return err
		}
	}
	return err
}

func (p *Postgres) tryTx(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func retryable(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "40P01" || pe.Code == "40001")
}

// Attribute implements lifecycle.Store.
func (p *Postgres) Attribute(ctx context.Context, mux uint64) (lifecycle.Attribution, bool, error) {
	id := strconv.FormatUint(mux, 10)
	if intents.IsIntentMux(mux) {
		var a lifecycle.Attribution
		err := p.pool.QueryRow(ctx, `SELECT id, customer_id FROM payment_intents WHERE mux_id = $1::numeric`, id).Scan(&a.IntentID, &a.CustomerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return a, false, nil
		}
		if err != nil {
			return a, false, fmt.Errorf("read intent by mux id: %w", err)
		}
		return a, true, nil
	}
	ok, err := p.UserExists(ctx, mux)
	if err != nil || !ok {
		return lifecycle.Attribution{}, false, err
	}
	return lifecycle.Attribution{CustomerID: id}, true, nil
}

const depositCols = `id, tx_hash, event_index, event_id, ledger, closed_at, contract, asset, asset_contract,
	from_address, mux_id::text, amount::text, state, coalesce(customer_id, ''), coalesce(intent_id, ''),
	coalesce(intent_match, ''), holding, coalesce(decision_id, 0), coalesce(verdict, ''), reason_codes, reasons,
	coalesce(policy_id, ''), coalesce(policy_version, 0), decided_at, retry`

func scanDeposit(row pgx.Row) (Deposit, error) {
	var (
		d              Deposit
		index, l       int64
		mux            *string
		amount         string
		state, match   string
		verdict        string
		codes, reasons []byte
		decided        *time.Time
		policyVersion  int32
	)
	err := row.Scan(&d.ID, &d.TxHash, &index, &d.EventID, &l, &d.ClosedAt, &d.Contract, &d.Asset, &d.AssetContract,
		&d.From, &mux, &amount, &state, &d.CustomerID, &d.IntentID, &match, &d.Holding, &d.DecisionID, &verdict,
		&codes, &reasons, &d.PolicyID, &policyVersion, &decided, &d.Retry)
	if err != nil {
		return Deposit{}, err
	}
	d.EventIndex, d.Ledger, d.PolicyVersion = uint32(index), uint32(l), int(policyVersion)
	d.State, d.Match, d.Verdict = lifecycle.State(state), intents.Match(match), umbra.Kind(verdict)
	if decided != nil {
		d.DecidedAt = *decided
	}
	if mux != nil {
		u, err := strconv.ParseUint(*mux, 10, 64)
		if err != nil {
			return Deposit{}, fmt.Errorf("mux id %q: %w", *mux, err)
		}
		d.MuxID = &u
	}
	if d.Amount, err = parseInt(amount); err != nil {
		return Deposit{}, err
	}
	if err := json.Unmarshal(codes, &d.ReasonCodes); err != nil {
		return Deposit{}, fmt.Errorf("decode reason codes: %w", err)
	}
	if err := json.Unmarshal(reasons, &d.Reasons); err != nil {
		return Deposit{}, fmt.Errorf("decode reasons: %w", err)
	}
	return d, nil
}

func (p *Postgres) queryDeposits(ctx context.Context, where string, args ...any) ([]Deposit, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+depositCols+` FROM deposits `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list deposits: %w", err)
	}
	defer rows.Close()
	var out []Deposit
	for rows.Next() {
		d, err := scanDeposit(rows)
		if err != nil {
			return nil, fmt.Errorf("scan deposit: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Observe implements lifecycle.Store.
func (p *Postgres) Observe(ctx context.Context, d Deposit, changes []lifecycle.Change, next Cursor) (Deposit, bool, error) {
	if d.Amount == nil || d.Amount.Sign() < 0 {
		return Deposit{}, false, fmt.Errorf("deposit %s/%d: amount %v", d.TxHash, d.EventIndex, d.Amount)
	}
	if len(changes) == 0 || changes[0].From != lifecycle.New || changes[0].To != lifecycle.Detected {
		return Deposit{}, false, fmt.Errorf("%w: a new deposit's first change is (new) -> detected", lifecycle.ErrIllegal)
	}
	for i, c := range changes {
		if err := lifecycle.Check(c.From, c.To, c.Actor); err != nil {
			return Deposit{}, false, err
		}
		if i > 0 && c.From != changes[i-1].To {
			return Deposit{}, false, fmt.Errorf("%w: change from %s follows a change to %s", lifecycle.ErrConflict, c.From, changes[i-1].To)
		}
	}
	var mux *string
	if d.MuxID != nil {
		s := strconv.FormatUint(*d.MuxID, 10)
		mux = &s
	}
	var out Deposit
	inserted := false
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		inserted = false
		var id int64
		err := tx.QueryRow(ctx, `
			INSERT INTO deposits (tx_hash, event_index, event_id, ledger, closed_at, contract, asset, asset_contract,
			                      from_address, mux_id, amount, reasons, state, customer_id, intent_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::numeric, $11::numeric, '[]', 'detected', $12, $13)
			ON CONFLICT (tx_hash, event_index) DO NOTHING
			RETURNING id`,
			d.TxHash, int64(d.EventIndex), d.EventID, int64(d.Ledger), d.ClosedAt, d.Contract, d.Asset, d.AssetContract,
			d.From, mux, d.Amount.String(), nullable(d.CustomerID), nullable(d.IntentID)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// Seen before: nothing changes but the cursor.
			if out, err = scanDeposit(tx.QueryRow(ctx, `SELECT `+depositCols+` FROM deposits WHERE tx_hash = $1 AND event_index = $2`,
				d.TxHash, int64(d.EventIndex))); err != nil {
				return fmt.Errorf("read stored deposit: %w", err)
			}
			return advance(ctx, tx, p.name, next)
		}
		if err != nil {
			return fmt.Errorf("insert deposit: %w", err)
		}
		inserted = true
		cur := d
		cur.ID, cur.State, cur.Holding = id, lifecycle.New, ""
		for _, c := range changes {
			c.DepositID = id
			if err := p.applyTx(ctx, tx, c, &cur); err != nil {
				return err
			}
		}
		out = cur
		return advance(ctx, tx, p.name, next)
	})
	if err != nil {
		return Deposit{}, false, err
	}
	return out, inserted, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Apply implements lifecycle.Store.
func (p *Postgres) Apply(ctx context.Context, c lifecycle.Change) (Deposit, error) {
	if err := lifecycle.Check(c.From, c.To, c.Actor); err != nil {
		return Deposit{}, err
	}
	if c.From == lifecycle.New {
		return Deposit{}, fmt.Errorf("%w: new deposits are stored with Observe", lifecycle.ErrIllegal)
	}
	var out Deposit
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		d, err := scanDeposit(tx.QueryRow(ctx, `SELECT `+depositCols+` FROM deposits WHERE id = $1 FOR UPDATE`, c.DepositID))
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("deposit %d: %w", c.DepositID, lifecycle.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("read deposit %d: %w", c.DepositID, err)
		}
		if d.State != c.From {
			return fmt.Errorf("%w: deposit %d is %s, not %s", lifecycle.ErrConflict, d.ID, d.State, c.From)
		}
		if err := p.applyTx(ctx, tx, c, &d); err != nil {
			return err
		}
		out = d
		return nil
	})
	return out, err
}

// applyTx writes one checked change of deposit d (locked, or just inserted) and
// updates d to match.
func (p *Postgres) applyTx(ctx context.Context, tx pgx.Tx, c lifecycle.Change, d *Deposit) error {
	now := p.stamp()
	// Lock order, the same in every transaction: deposit (by the caller), intent,
	// balance rows by account name. The journal entry's foreign key to the intent takes
	// a share lock, so the intent is locked for update before that.
	var in intents.Intent
	if c.Pay && d.IntentID != "" {
		var err error
		if in, err = scanIntent(tx.QueryRow(ctx, `SELECT `+intentCols+` FROM payment_intents WHERE id = $1 FOR UPDATE`, d.IntentID)); err != nil {
			return fmt.Errorf("read intent %s: %w", d.IntentID, err)
		}
	}
	if c.Decision != nil {
		rec, err := json.Marshal(c.Decision)
		if err != nil {
			return fmt.Errorf("encode decision: %w", err)
		}
		codes, _ := json.Marshal(nonNil(c.Decision.Codes))
		if err := tx.QueryRow(ctx, `
			INSERT INTO decisions (deposit_id, decision, reason_codes, evidence_source, evidence_hash, evidence_fetched_at,
			                       policy_id, policy_version, evaluated_at, record)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			d.ID, string(c.Decision.Kind), codes, c.Decision.Source, c.Decision.EvidenceHash, c.Decision.EvidenceFetchedAt,
			c.Decision.PolicyID, c.Decision.PolicyVersion, c.Decision.EvaluatedAt, rec).Scan(&d.DecisionID); err != nil {
			return fmt.Errorf("store decision: %w", err)
		}
		d.Verdict, d.ReasonCodes, d.Reasons = c.Decision.Kind, c.Decision.Codes, c.Decision.Reasons
		d.PolicyID, d.PolicyVersion, d.DecidedAt, d.Retry = c.Decision.PolicyID, c.Decision.PolicyVersion, c.Decision.EvaluatedAt, c.Decision.Retry
	}
	if c.Entry != nil {
		e := *c.Entry
		if err := e.Balanced(); err != nil {
			return err
		}
		if c.Decision != nil {
			e.DecisionID, e.PolicyID, e.PolicyVersion = d.DecisionID, d.PolicyID, d.PolicyVersion
		}
		var decision *int64
		var policyVersion *int
		if e.DecisionID != 0 {
			decision, policyVersion = &e.DecisionID, &e.PolicyVersion
		}
		accounts := make([]string, len(e.Lines))
		for i, l := range e.Lines {
			accounts[i] = l.Account
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO account_balances (account, asset) SELECT a, $2 FROM unnest($1::text[]) AS a ORDER BY a
			ON CONFLICT DO NOTHING`, accounts, e.Asset); err != nil {
			return fmt.Errorf("open balance rows: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM account_balances WHERE asset = $2 AND account = ANY($1) ORDER BY account FOR UPDATE`,
			accounts, e.Asset); err != nil {
			return fmt.Errorf("lock balance rows: %w", err)
		}
		var entryID int64
		err := tx.QueryRow(ctx, `
			INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash, customer_id, intent_id, decision_id,
			                             policy_id, policy_version, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
			d.ID, e.Kind, e.Asset, e.Memo, e.TxHash, nullable(e.CustomerID), nullable(e.IntentID), decision,
			nullable(e.PolicyID), policyVersion, now).Scan(&entryID)
		if err != nil {
			return fmt.Errorf("post %s entry for deposit %d: %w", e.Kind, d.ID, err)
		}
		for _, l := range e.Lines {
			if _, err := tx.Exec(ctx, `INSERT INTO journal_lines (entry_id, account, side, amount) VALUES ($1, $2, $3, $4::numeric)`,
				entryID, l.Account, string(l.Side), l.Amount.String()); err != nil {
				return fmt.Errorf("post line: %w", err)
			}
			if l.Side == lifecycle.Credit {
				d.Holding = l.Account
			}
		}
	}
	if c.Pay {
		d.Match = intents.TopUp
		if d.IntentID != "" {
			r := lifecycle.PayIntent(in, *d, now)
			if _, err := tx.Exec(ctx, `UPDATE payment_intents SET received = $2::numeric, status = $3, paid_at = $4 WHERE id = $1`,
				in.ID, r.Intent.Received.String(), string(r.Intent.Status), r.Intent.PaidAt); err != nil {
				return fmt.Errorf("update intent: %w", err)
			}
			d.Match = r.Match
			for _, ev := range r.Events {
				if err := insertEvent(ctx, tx, ev); err != nil {
					return err
				}
			}
			if r.Task != nil {
				if _, err := tx.Exec(ctx, `INSERT INTO reconciliation_tasks (type, deposit_id, intent_id, detail, created_at) VALUES ($1, $2, $3, $4, $5)`,
					r.Task.Type, d.ID, nullable(r.Task.IntentID), r.Task.Detail, now); err != nil {
					return fmt.Errorf("open task: %w", err)
				}
			}
		}
	}
	d.State = c.To
	codes, _ := json.Marshal(nonNil(d.ReasonCodes))
	reasons, _ := json.Marshal(nonNil(d.Reasons))
	var decision *int64
	var decided *time.Time
	var policyVersion *int
	if d.DecisionID != 0 {
		decision, decided, policyVersion = &d.DecisionID, &d.DecidedAt, &d.PolicyVersion
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deposits SET state = $2, holding = $3, intent_match = $4, decision_id = $5, verdict = $6,
		       reason_codes = $7, reasons = $8, policy_id = $9, policy_version = $10, decided_at = $11, retry = $12
		WHERE id = $1`,
		d.ID, string(d.State), d.Holding, nullable(string(d.Match)), decision, nullable(string(d.Verdict)), codes, reasons,
		nullable(d.PolicyID), policyVersion, decided, d.Retry); err != nil {
		return fmt.Errorf("update deposit: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO deposit_transitions (deposit_id, from_state, to_state, actor, reason, at) VALUES ($1, $2, $3, $4, $5, $6)`,
		d.ID, string(c.From), string(c.To), string(c.Actor), c.Reason, now); err != nil {
		return fmt.Errorf("record transition: %w", err)
	}
	for _, typ := range c.Events {
		if err := insertEvent(ctx, tx, lifecycle.DepositEvent(typ, *d, now)); err != nil {
			return err
		}
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func insertEvent(ctx context.Context, tx pgx.Tx, ev lifecycle.Event) error {
	var dep *int64
	if ev.DepositID != 0 {
		dep = &ev.DepositID
	}
	_, err := tx.Exec(ctx, `INSERT INTO outbox_events (id, type, deposit_id, intent_id, data, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		ev.ID, ev.Type, dep, nullable(ev.IntentID), []byte(ev.Data), ev.CreatedAt)
	if err != nil {
		return fmt.Errorf("write %s event: %w", ev.Type, err)
	}
	return nil
}

// Deposit implements lifecycle.Store.
func (p *Postgres) Deposit(ctx context.Context, id int64) (Deposit, error) {
	d, err := scanDeposit(p.pool.QueryRow(ctx, `SELECT `+depositCols+` FROM deposits WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Deposit{}, fmt.Errorf("deposit %d: %w", id, lifecycle.ErrNotFound)
	}
	return d, err
}

// DepositsIn implements lifecycle.Store.
func (p *Postgres) DepositsIn(ctx context.Context, states ...lifecycle.State) ([]Deposit, error) {
	s := make([]string, len(states))
	for i, x := range states {
		s[i] = string(x)
	}
	return p.queryDeposits(ctx, `WHERE state = ANY($1)`, s)
}

// Deposits implements Store.
func (p *Postgres) Deposits(ctx context.Context) ([]Deposit, error) { return p.queryDeposits(ctx, "") }

// IntentDeposits implements Store.
func (p *Postgres) IntentDeposits(ctx context.Context, intentID string) ([]Deposit, error) {
	return p.queryDeposits(ctx, `WHERE intent_id = $1`, intentID)
}

const intentCols = `id, mux_id::text, customer_id, order_id, asset, amount::text, received::text, status, expires_at, created_at, paid_at`

func scanIntent(row pgx.Row) (intents.Intent, error) {
	var (
		in                    intents.Intent
		mux, amount, received string
		status                string
	)
	if err := row.Scan(&in.ID, &mux, &in.CustomerID, &in.OrderID, &in.Asset, &amount, &received, &status,
		&in.ExpiresAt, &in.CreatedAt, &in.PaidAt); err != nil {
		return in, err
	}
	var err error
	if in.MuxID, err = strconv.ParseUint(mux, 10, 64); err != nil {
		return in, fmt.Errorf("intent mux id %q: %w", mux, err)
	}
	if in.Amount, err = parseInt(amount); err != nil {
		return in, err
	}
	if in.Received, err = parseInt(received); err != nil {
		return in, err
	}
	in.Status = intents.Status(status)
	return in, nil
}

// CreateIntent implements lifecycle.Store.
func (p *Postgres) CreateIntent(ctx context.Context, in intents.Intent) (intents.Intent, error) {
	out, err := scanIntent(p.pool.QueryRow(ctx, `
		INSERT INTO payment_intents (id, customer_id, order_id, asset, amount, received, status, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5::numeric, $6::numeric, $7, $8, $9)
		RETURNING `+intentCols,
		in.ID, in.CustomerID, in.OrderID, in.Asset, in.Amount.String(), in.Received.String(), string(in.Status),
		in.ExpiresAt, in.CreatedAt))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "payment_intents_order" {
		return in, intents.ErrDuplicateOrder
	}
	if err != nil {
		return in, fmt.Errorf("create intent: %w", err)
	}
	return out, nil
}

// Intent implements lifecycle.Store.
func (p *Postgres) Intent(ctx context.Context, id string) (intents.Intent, error) {
	in, err := scanIntent(p.pool.QueryRow(ctx, `SELECT `+intentCols+` FROM payment_intents WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return in, fmt.Errorf("intent %s: %w", id, lifecycle.ErrNotFound)
	}
	return in, err
}

// Intents implements Store.
func (p *Postgres) Intents(ctx context.Context) ([]intents.Intent, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+intentCols+` FROM payment_intents ORDER BY created_at DESC, id LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []intents.Intent
	for rows.Next() {
		in, err := scanIntent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// ExpireIntents implements lifecycle.Store.
func (p *Postgres) ExpireIntents(ctx context.Context, now time.Time) ([]intents.Intent, error) {
	var out []intents.Intent
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+intentCols+` FROM payment_intents
			WHERE status IN ('open', 'partially_paid') AND expires_at < $1 ORDER BY id FOR UPDATE`, now)
		if err != nil {
			return fmt.Errorf("list expiring intents: %w", err)
		}
		var due []intents.Intent
		for rows.Next() {
			in, err := scanIntent(rows)
			if err != nil {
				rows.Close()
				return fmt.Errorf("scan intent: %w", err)
			}
			due = append(due, in)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, in := range due {
			in, ok := intents.Expire(in, now)
			if !ok {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE payment_intents SET status = $2 WHERE id = $1`, in.ID, string(in.Status)); err != nil {
				return fmt.Errorf("expire intent: %w", err)
			}
			if err := insertEvent(ctx, tx, lifecycle.IntentEvent(lifecycle.EventIntentExpired, in, 0, p.stamp())); err != nil {
				return err
			}
			out = append(out, in)
		}
		return nil
	})
	return out, err
}

func parseInt(s string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("not an integer: %q", s)
	}
	return n, nil
}

// NewUser implements Store.
func (p *Postgres) NewUser(ctx context.Context) (uint64, error) {
	var id string
	if err := p.pool.QueryRow(ctx, `INSERT INTO users DEFAULT VALUES RETURNING id::text`).Scan(&id); err != nil {
		return 0, fmt.Errorf("new user: %w", err)
	}
	return strconv.ParseUint(id, 10, 64)
}

// UserExists implements Store.
func (p *Postgres) UserExists(ctx context.Context, userID uint64) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1::numeric)`,
		strconv.FormatUint(userID, 10)).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("read user: %w", err)
	}
	return ok, nil
}

// Balances implements Store.
func (p *Postgres) Balances(ctx context.Context, customerID string) (map[string]*big.Int, error) {
	rows, err := p.pool.Query(ctx, `SELECT asset, (credits - debits)::text FROM account_balances WHERE account = $1`,
		lifecycle.CustomerAccount(customerID))
	if err != nil {
		return nil, fmt.Errorf("list balances: %w", err)
	}
	defer rows.Close()
	out := map[string]*big.Int{}
	for rows.Next() {
		var asset, amount string
		if err := rows.Scan(&asset, &amount); err != nil {
			return nil, fmt.Errorf("scan balance: %w", err)
		}
		if out[asset], err = parseInt(amount); err != nil {
			return nil, err
		}
	}
	return out, rows.Err()
}

// Entries implements Store.
func (p *Postgres) Entries(ctx context.Context, depositID int64) ([]lifecycle.Entry, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT e.id, coalesce(e.deposit_id, 0), e.kind, e.asset, e.memo, e.tx_hash, coalesce(e.customer_id, ''), coalesce(e.intent_id, ''),
		       coalesce(e.decision_id, 0), coalesce(e.policy_id, ''), coalesce(e.policy_version, 0), e.created_at,
		       l.account, l.side, l.amount::text
		FROM journal_entries e JOIN journal_lines l ON l.entry_id = e.id
		WHERE $1::bigint = 0 OR e.deposit_id = $1
		ORDER BY e.id, l.id`, depositID)
	if err != nil {
		return nil, fmt.Errorf("list entries: %w", err)
	}
	defer rows.Close()
	var out []lifecycle.Entry
	for rows.Next() {
		var (
			e            lifecycle.Entry
			version      int32
			l            lifecycle.Line
			side, amount string
		)
		if err := rows.Scan(&e.ID, &e.DepositID, &e.Kind, &e.Asset, &e.Memo, &e.TxHash, &e.CustomerID, &e.IntentID,
			&e.DecisionID, &e.PolicyID, &version, &e.CreatedAt, &l.Account, &side, &amount); err != nil {
			return nil, fmt.Errorf("scan entry: %w", err)
		}
		e.PolicyVersion, l.Side = int(version), lifecycle.Side(side)
		if l.Amount, err = parseInt(amount); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].ID != e.ID {
			out = append(out, e)
		}
		out[len(out)-1].Lines = append(out[len(out)-1].Lines, l)
	}
	return out, rows.Err()
}

// AccountBalances implements Store.
func (p *Postgres) AccountBalances(ctx context.Context) ([]AccountBalance, error) {
	rows, err := p.pool.Query(ctx, `SELECT account, asset, debits::text, credits::text FROM account_balances`)
	if err != nil {
		return nil, fmt.Errorf("list account balances: %w", err)
	}
	defer rows.Close()
	var out []AccountBalance
	for rows.Next() {
		var b AccountBalance
		var debits, credits string
		if err := rows.Scan(&b.Account, &b.Asset, &debits, &credits); err != nil {
			return nil, fmt.Errorf("scan account balance: %w", err)
		}
		if b.Debits, err = parseInt(debits); err != nil {
			return nil, err
		}
		if b.Credits, err = parseInt(credits); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	sortBalances(out)
	return out, rows.Err()
}

// Transitions implements Store.
func (p *Postgres) Transitions(ctx context.Context, depositID int64) ([]TransitionRecord, error) {
	rows, err := p.pool.Query(ctx, `SELECT deposit_id, from_state, to_state, actor, reason, at FROM deposit_transitions
		WHERE deposit_id = $1 ORDER BY id`, depositID)
	if err != nil {
		return nil, fmt.Errorf("list transitions: %w", err)
	}
	defer rows.Close()
	var out []TransitionRecord
	for rows.Next() {
		var t TransitionRecord
		var from, to, actor string
		if err := rows.Scan(&t.DepositID, &from, &to, &actor, &t.Reason, &t.At); err != nil {
			return nil, fmt.Errorf("scan transition: %w", err)
		}
		t.From, t.To, t.Actor = lifecycle.State(from), lifecycle.State(to), lifecycle.Actor(actor)
		out = append(out, t)
	}
	return out, rows.Err()
}

// Decisions implements Store.
func (p *Postgres) Decisions(ctx context.Context, depositID int64) ([]DecisionRecord, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, deposit_id, record FROM decisions WHERE deposit_id = $1 ORDER BY id`, depositID)
	if err != nil {
		return nil, fmt.Errorf("list decisions: %w", err)
	}
	defer rows.Close()
	var out []DecisionRecord
	for rows.Next() {
		var r DecisionRecord
		var rec []byte
		if err := rows.Scan(&r.ID, &r.DepositID, &rec); err != nil {
			return nil, fmt.Errorf("scan decision: %w", err)
		}
		if err := json.Unmarshal(rec, &r.Decision); err != nil {
			return nil, fmt.Errorf("decode decision %d: %w", r.ID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Events implements Store.
func (p *Postgres) Events(ctx context.Context) ([]lifecycle.Event, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, type, coalesce(deposit_id, 0), coalesce(intent_id, ''), data, created_at
		FROM outbox_events ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	defer rows.Close()
	var out []lifecycle.Event
	for rows.Next() {
		var e lifecycle.Event
		var data []byte
		if err := rows.Scan(&e.ID, &e.Type, &e.DepositID, &e.IntentID, &data, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		e.Data = data
		out = append(out, e)
	}
	return out, rows.Err()
}

// Tasks implements Store.
func (p *Postgres) Tasks(ctx context.Context) ([]lifecycle.Task, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, type, coalesce(deposit_id, 0), coalesce(intent_id, ''), detail, created_at,
		status, coalesce(closed_at, 'epoch'::timestamptz), resolution
		FROM reconciliation_tasks ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	var out []lifecycle.Task
	for rows.Next() {
		var t lifecycle.Task
		if err := rows.Scan(&t.ID, &t.Type, &t.DepositID, &t.IntentID, &t.Detail, &t.CreatedAt,
			&t.Status, &t.ClosedAt, &t.Resolution); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		if t.Status == lifecycle.TaskOpen {
			t.ClosedAt = time.Time{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// OpenTask implements Store.
func (p *Postgres) OpenTask(ctx context.Context, t lifecycle.Task) (lifecycle.Task, bool, error) {
	var dep any
	if t.DepositID != 0 {
		dep = t.DepositID
	}
	var intent any
	if t.IntentID != "" {
		intent = t.IntentID
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return t, false, fmt.Errorf("open task: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	// One open task per type and deposit; the lock makes two reconcilers agree.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, t.Type+"/"+fmt.Sprint(t.DepositID)); err != nil {
		return t, false, fmt.Errorf("open task: %w", err)
	}
	err = tx.QueryRow(ctx, `SELECT id, detail, created_at FROM reconciliation_tasks
		WHERE type = $1 AND deposit_id IS NOT DISTINCT FROM $2::bigint AND status = 'open'`, t.Type, dep).
		Scan(&t.ID, &t.Detail, &t.CreatedAt)
	switch {
	case err == nil:
		t.Status = lifecycle.TaskOpen
		return t, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return t, false, fmt.Errorf("open task: %w", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO reconciliation_tasks (type, deposit_id, intent_id, detail, created_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, t.Type, dep, intent, t.Detail, t.CreatedAt).Scan(&t.ID); err != nil {
		return t, false, fmt.Errorf("open task: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return t, false, fmt.Errorf("open task: %w", err)
	}
	t.Status = lifecycle.TaskOpen
	return t, true, nil
}

// CloseTask implements Store.
func (p *Postgres) CloseTask(ctx context.Context, id int64, resolution string, at time.Time) error {
	if _, err := p.pool.Exec(ctx, `UPDATE reconciliation_tasks SET status = 'closed', closed_at = $2, resolution = $3
		WHERE id = $1 AND status = 'open'`, id, at, resolution); err != nil {
		return fmt.Errorf("close task: %w", err)
	}
	return nil
}

// RecordSweep implements lifecycle.Store.
func (p *Postgres) RecordSweep(ctx context.Context, s lifecycle.Sweep) (lifecycle.Entry, error) {
	e := lifecycle.SweepEntry(s)
	if err := e.Balanced(); err != nil {
		return lifecycle.Entry{}, err
	}
	now := p.stamp()
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		accounts := []string{lifecycle.AccountCustody, lifecycle.AccountTreasury, lifecycle.AccountHeld,
			lifecycle.AccountQuarantine, lifecycle.AccountUnattributed}
		if _, err := tx.Exec(ctx, `
			INSERT INTO account_balances (account, asset) SELECT a, $2 FROM unnest($1::text[]) AS a ORDER BY a
			ON CONFLICT DO NOTHING`, accounts, s.Asset); err != nil {
			return fmt.Errorf("open balance rows: %w", err)
		}
		rows, err := tx.Query(ctx, `SELECT account, (debits - credits)::text FROM account_balances
			WHERE asset = $2 AND account = ANY($1) ORDER BY account FOR UPDATE`, accounts, s.Asset)
		if err != nil {
			return fmt.Errorf("lock balance rows: %w", err)
		}
		net := map[string]*big.Int{}
		for rows.Next() {
			var a, n string
			if err := rows.Scan(&a, &n); err != nil {
				rows.Close()
				return err
			}
			if net[a], err = parseInt(n); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := lifecycle.CheckSweep(s, net[lifecycle.AccountCustody], net[lifecycle.AccountHeld],
			net[lifecycle.AccountQuarantine], net[lifecycle.AccountUnattributed]); err != nil {
			return err
		}
		var id int64
		err = tx.QueryRow(ctx, `
			INSERT INTO journal_entries (deposit_id, kind, asset, memo, tx_hash, created_at)
			VALUES (NULL, 'sweep', $1, $2, $3, $4) RETURNING id`, s.Asset, e.Memo, s.TxHash, now).Scan(&id)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return fmt.Errorf("%w: sweep tx %s is already recorded for %s", lifecycle.ErrConflict, s.TxHash, s.Asset)
		}
		if err != nil {
			return fmt.Errorf("post sweep entry: %w", err)
		}
		for _, l := range e.Lines {
			if _, err := tx.Exec(ctx, `INSERT INTO journal_lines (entry_id, account, side, amount) VALUES ($1, $2, $3, $4::numeric)`,
				id, l.Account, string(l.Side), l.Amount.String()); err != nil {
				return fmt.Errorf("post sweep line: %w", err)
			}
		}
		e.ID, e.CreatedAt = id, now
		return insertEvent(ctx, tx, lifecycle.SweepEvent(s, now))
	})
	if err != nil {
		return lifecycle.Entry{}, err
	}
	return e, nil
}
