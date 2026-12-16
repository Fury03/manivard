// Package umbra decides what happens to each deposit: credit, hold or quarantine. It
// fails closed: anything it cannot decide is a hold, never a credit, and every verdict
// carries reason codes, sentences, and the evidence it used.
//
// A decision is a pure function of a versioned Policy, the deposit, the evidence and
// the time. The Engine fetches evidence (Horizon flags, Assay reports) and records each
// piece, so a stored Decision can be re-evaluated later with Reevaluate and must give
// the same verdict.
//
// The rules, in order:
//
//  1. No customer, a non-positive amount, or no time left: hold.
//  2. An asset on the allow list (issuer and code): credit, unless the amount is over
//     its ceiling (hold). Regulated issuers that keep a freeze or clawback power for
//     compliance, such as Circle's USDC, are trusted only through this list.
//  3. An asset whose code matches an allow-listed asset but whose issuer does not
//     (a look-alike "USDC"): quarantine.
//  4. Native XLM that is not on the allow list: hold (Assay does not scan XLM).
//  5. Read the issuer's flags from Horizon (Manivard's own check, independent of
//     Assay). AUTH_CLAWBACK_ENABLED or AUTH_REVOCABLE: quarantine. A failed read or
//     flags older than the policy allows: hold.
//  6. Otherwise ask Assay. Error, timeout, degraded scan, a report older than the policy
//     allows, stale or unknown state: hold. An issuer that can claw back or revoke, or
//     severity high or critical: quarantine. Severity medium: hold for an operator.
//     Clear or low: credit, unless over the default ceiling.
package umbra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

// Kind is a verdict.
type Kind string

const (
	Credit     Kind = "credit"
	Hold       Kind = "hold"
	Quarantine Kind = "quarantine"
	// Refund is not a verdict Umbra gives; it marks deposits returned on chain in
	// records written before the lifecycle existed.
	Refund Kind = "refund"
)

// Reason codes. Every verdict carries at least one.
const (
	CodeDeadline           = "deadline"
	CodeNoCustomer         = "no_customer"
	CodeAmountNotPositive  = "amount_not_positive"
	CodeAllowListed        = "allow_listed"
	CodeOverCeiling        = "over_ceiling"
	CodeLookAlike          = "look_alike"
	CodeNativeNotAllowed   = "native_not_allowed"
	CodeIssuerClawback     = "issuer_clawback"
	CodeIssuerRevocable    = "issuer_revocable"
	CodeEvidenceMissing    = "evidence_missing"
	CodeEvidenceStale      = "evidence_stale"
	CodeAssayNotConfigured = "assay_not_configured"
	CodeAssayNotCurrent    = "assay_not_current"
	CodeAssaySeverity      = "assay_severity_" // followed by the severity
)

// Verdict is a decision and why.
type Verdict struct {
	Kind Kind `json:"decision"`
	// Codes are machine-readable reasons; Reasons say the same in sentences.
	Codes   []string `json:"reason_codes"`
	Reasons []string `json:"reasons"`
	// Source is the evidence that settled it (SourceAllowList, SourceHorizonFlags, ...).
	Source string `json:"evidence_source"`
	// Retry is true for a hold that may clear by itself once evidence can be fetched.
	Retry bool `json:"retry"`
}

// Input is what Umbra knows about a deposit.
type Input struct {
	Asset  asset.Asset
	Amount *big.Int
	// Customer is who the deposit is attributed to; empty when nobody.
	Customer string
}

// Decision is a verdict with everything needed to reproduce it.
type Decision struct {
	Verdict
	Asset         string   `json:"asset"`
	Amount        string   `json:"amount"`
	Customer      string   `json:"customer"`
	PolicyID      string   `json:"policy_id"`
	PolicyVersion int      `json:"policy_version"`
	PolicyHash    string   `json:"policy_hash"`
	Evidence      Evidence `json:"evidence"`
	EvidenceHash  string   `json:"evidence_hash"`
	// EvaluatedAt is when the decision started: the time evidence ages are measured
	// against, so evidence fetched during the decision can be a little later.
	EvaluatedAt time.Time `json:"evaluated_at"`
	// EvidenceFetchedAt is when the evidence that settled it was fetched; the
	// evaluation time when the policy alone settled it.
	EvidenceFetchedAt time.Time `json:"evidence_fetched_at"`
}

// Evidence is every outside fact a decision looked at, in the order it asked.
type Evidence struct {
	// Interrupted is set when the deadline passed before Umbra started.
	Interrupted string `json:"interrupted,omitempty"`
	Items       []Item `json:"items"`
}

// Item is one piece of evidence.
type Item struct {
	Source string `json:"source"`
	// Subject is the issuer (flags) or the asset (Assay) it is about.
	Subject   string    `json:"subject"`
	FetchedAt time.Time `json:"fetched_at"`
	// Skipped is set when the source is not configured on this server.
	Skipped bool   `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
	// Undetermined is set with Error when Assay answered but one of its checks could not
	// conclude; Report then holds that incomplete report.
	Undetermined bool                `json:"undetermined,omitempty"`
	Flags        *horizon.Flags      `json:"flags,omitempty"`
	Report       *assayclient.Report `json:"report,omitempty"`
}

// Hash is the SHA-256 of the evidence's JSON.
func (e Evidence) Hash() string {
	b, _ := json.Marshal(e)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Decider returns a decision for a deposit.
type Decider interface {
	Decide(ctx context.Context, in Input) Decision
}

// Scanner is the Assay call Umbra makes; *assayclient.Client implements it.
type Scanner interface {
	Scan(ctx context.Context, code, issuer string) (assayclient.Report, error)
}

// Issuers reads an issuer's authorization flags; *horizon.Client implements it.
type Issuers interface {
	Flags(ctx context.Context, account string) (horizon.Flags, error)
}

// Engine applies a Policy, fetching the evidence the policy asks for.
type Engine struct {
	policy  Policy
	hash    string
	assay   Scanner
	issuers Issuers
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]Item // by source + subject; errors are never cached
}

// New returns an Engine. A nil scanner means Assay is not configured, so every asset
// that is not on the allow list or quarantined by its issuer's flags is held. A nil
// issuers skips the Horizon flag check.
func New(p Policy, assay Scanner, issuers Issuers) *Engine {
	if p.CacheTTL <= 0 {
		p.CacheTTL = time.Minute
	}
	return &Engine{policy: p, hash: p.Hash(), assay: assay, issuers: issuers, now: time.Now, cache: map[string]Item{}}
}

// SetNow replaces the engine's clock, for tests.
func (e *Engine) SetNow(now func() time.Time) { e.now = now }

// Policy returns the engine's policy.
func (e *Engine) Policy() Policy { return e.policy }

// Decide implements Decider.
func (e *Engine) Decide(ctx context.Context, in Input) Decision {
	at := stamp(e.now())
	var ev Evidence
	if err := ctx.Err(); err != nil {
		ev.Interrupted = err.Error()
	}
	src := &liveSource{ctx: ctx, e: e, ev: &ev}
	v := evaluate(e.policy, in, src, at, ev.Interrupted)
	return e.record(in, v, ev, at)
}

func (e *Engine) record(in Input, v Verdict, ev Evidence, at time.Time) Decision {
	d := Decision{
		Verdict: v, Asset: in.Asset.String(), Customer: in.Customer,
		PolicyID: e.policy.ID, PolicyVersion: e.policy.Version, PolicyHash: e.hash,
		Evidence: ev, EvidenceHash: ev.Hash(), EvaluatedAt: at, EvidenceFetchedAt: at,
	}
	if in.Amount != nil {
		d.Amount = in.Amount.String()
	}
	for _, it := range ev.Items {
		if it.Source == v.Source {
			d.EvidenceFetchedAt = it.FetchedAt
		}
	}
	return d
}

// Reevaluate runs a stored decision again with policy p and the decision's own
// evidence and time. p must be the policy the decision names, with the same hash.
func Reevaluate(p Policy, d Decision) (Verdict, error) {
	if p.ID != d.PolicyID || p.Version != d.PolicyVersion {
		return Verdict{}, fmt.Errorf("decision was made with policy %s v%d, not %s v%d", d.PolicyID, d.PolicyVersion, p.ID, p.Version)
	}
	if h := p.Hash(); h != d.PolicyHash {
		return Verdict{}, fmt.Errorf("policy %s v%d has hash %s, but the decision recorded %s: the policy file was changed", p.ID, p.Version, h, d.PolicyHash)
	}
	if h := d.Evidence.Hash(); h != d.EvidenceHash {
		return Verdict{}, fmt.Errorf("evidence hash %s does not match the recorded %s", h, d.EvidenceHash)
	}
	in := Input{Customer: d.Customer}
	if d.Asset != "" {
		a, err := asset.Parse(d.Asset)
		if err != nil {
			return Verdict{}, fmt.Errorf("recorded asset: %w", err)
		}
		in.Asset = a
	}
	if d.Amount != "" {
		n, ok := new(big.Int).SetString(d.Amount, 10)
		if !ok {
			return Verdict{}, fmt.Errorf("recorded amount %q is not a number", d.Amount)
		}
		in.Amount = n
	}
	return evaluate(p, in, replaySource(d.Evidence), d.EvaluatedAt, d.Evidence.Interrupted), nil
}

// stamp drops what Postgres cannot store (below a microsecond, the zone), so a decision
// read back from the database re-evaluates at exactly the same instant.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// liveSource fetches evidence, through the engine's cache, and records each piece.
type liveSource struct {
	ctx context.Context
	e   *Engine
	ev  *Evidence
}

func (s *liveSource) flags(issuer string) Item {
	if s.e.issuers == nil {
		return s.add(Item{Source: SourceHorizonFlags, Subject: issuer, Skipped: true})
	}
	return s.add(s.e.fetch(SourceHorizonFlags, issuer, func() (Item, error) {
		f, err := s.e.issuers.Flags(s.ctx, issuer)
		return Item{Flags: &f}, err
	}))
}

func (s *liveSource) report(a asset.Asset) Item {
	if s.e.assay == nil {
		return s.add(Item{Source: SourceAssay, Subject: a.String(), Skipped: true})
	}
	return s.add(s.e.fetch(SourceAssay, a.String(), func() (Item, error) {
		r, err := s.e.assay.Scan(s.ctx, a.Code, a.Issuer)
		return Item{Report: &r}, err
	}))
}

func (s *liveSource) add(it Item) Item {
	s.ev.Items = append(s.ev.Items, it)
	return it
}

func (e *Engine) fetch(source, subject string, get func() (Item, error)) Item {
	key := source + " " + subject
	e.mu.Lock()
	c, ok := e.cache[key]
	e.mu.Unlock()
	if ok && e.now().Sub(c.FetchedAt) < e.policy.CacheTTL {
		return c
	}
	it, err := get()
	it.Source, it.Subject, it.FetchedAt = source, subject, stamp(e.now())
	if err != nil {
		failed := Item{Source: source, Subject: subject, FetchedAt: it.FetchedAt, Error: err.Error()}
		if errors.Is(err, assayclient.ErrUndetermined) && it.Report != nil {
			failed.Undetermined, failed.Report = true, it.Report
		}
		return failed
	}
	e.mu.Lock()
	e.cache[key] = it
	e.mu.Unlock()
	return it
}

// replaySource answers from recorded evidence only.
type replaySource Evidence

func (r replaySource) find(source, subject string) Item {
	for _, it := range r.Items {
		if it.Source == source && it.Subject == subject {
			return it
		}
	}
	return Item{Source: source, Subject: subject, Error: "not in the recorded evidence"}
}

func (r replaySource) flags(issuer string) Item  { return r.find(SourceHorizonFlags, issuer) }
func (r replaySource) report(a asset.Asset) Item { return r.find(SourceAssay, a.String()) }
