// Package umbra decides what happens to each deposit: credit, hold, quarantine or
// refund. It fails closed: anything it cannot decide is a hold, never a credit, and
// every verdict carries the reasons for it.
//
// The rules, in order:
//
//  1. No user id, a non-positive amount, or no time left: hold.
//  2. An asset on the allow list (issuer and code): credit, unless the amount is over
//     its ceiling (hold). Regulated issuers that keep a freeze or clawback power for
//     compliance, such as Circle's USDC, are trusted only through this list.
//  3. An asset whose code matches an allow-listed asset but whose issuer does not
//     (a look-alike "USDC"): quarantine.
//  4. Native XLM that is not on the allow list: hold (Assay does not scan XLM).
//  5. Read the issuer's flags from Horizon (Manivard's own check, independent of
//     Assay). AUTH_CLAWBACK_ENABLED or AUTH_REVOCABLE: quarantine. A failed read: hold.
//  6. Otherwise ask Assay. Error, timeout, degraded scan, stale or unknown state:
//     hold. An issuer that can claw back or revoke, or severity high or critical:
//     quarantine. Severity medium: hold for an operator. Clear or low: credit, unless
//     over the default ceiling.
package umbra

import (
	"context"
	"fmt"
	"math/big"
	"strings"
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
	Refund     Kind = "refund"
)

// Verdict is a decision and why.
type Verdict struct {
	Kind    Kind
	Reasons []string
}

// Input is what Umbra knows about a deposit.
type Input struct {
	Asset  asset.Asset
	Amount *big.Int
	// UserID is the deposit's mux id; nil when it was sent to the plain contract address.
	UserID *uint64
}

// Decider returns a verdict for a deposit.
type Decider interface {
	Decide(ctx context.Context, in Input) Verdict
}

// Scanner is the Assay call Umbra makes; *assayclient.Client implements it.
type Scanner interface {
	Scan(ctx context.Context, code, issuer string) (assayclient.Report, error)
}

// Issuers reads an issuer's authorization flags; *horizon.Client implements it.
type Issuers interface {
	Flags(ctx context.Context, account string) (horizon.Flags, error)
}

// Policy configures an Engine.
type Policy struct {
	// Allow lists the assets credited without asking Assay.
	Allow []asset.Asset
	// Ceiling caps a single credited deposit per asset, in stroops; larger ones are
	// held. Assets not listed use DefaultCeiling. Nil means no cap.
	Ceiling        map[asset.Asset]*big.Int
	DefaultCeiling *big.Int
	// CacheTTL is how long an Assay report or an issuer's flags are reused. Errors are
	// never cached. Zero means 60 s.
	CacheTTL time.Duration
}

// Engine applies a Policy, asking Assay about assets the policy does not settle.
type Engine struct {
	policy  Policy
	allow   map[asset.Asset]bool
	assay   Scanner
	issuers Issuers
	now     func() time.Time

	mu    sync.Mutex
	cache map[asset.Asset]cached
	flags map[string]cachedFlags
}

type cachedFlags struct {
	flags horizon.Flags
	at    time.Time
}

type cached struct {
	report assayclient.Report
	at     time.Time
}

// New returns an Engine. A nil scanner means Assay is not configured, so every asset
// that is not on the allow list or quarantined by its issuer's flags is held. A nil
// issuers skips the Horizon flag check.
func New(p Policy, assay Scanner, issuers Issuers) *Engine {
	if p.CacheTTL <= 0 {
		p.CacheTTL = time.Minute
	}
	allow := make(map[asset.Asset]bool, len(p.Allow))
	for _, a := range p.Allow {
		allow[a] = true
	}
	return &Engine{policy: p, allow: allow, assay: assay, issuers: issuers, now: time.Now,
		cache: map[asset.Asset]cached{}, flags: map[string]cachedFlags{}}
}

func hold(reasons ...string) Verdict       { return Verdict{Kind: Hold, Reasons: reasons} }
func quarantine(reasons ...string) Verdict { return Verdict{Kind: Quarantine, Reasons: reasons} }

// Decide implements Decider.
func (e *Engine) Decide(ctx context.Context, in Input) Verdict {
	if err := ctx.Err(); err != nil {
		return hold("no decision before the deadline: " + err.Error())
	}
	if in.UserID == nil {
		return hold("sent to the contract address without a user id")
	}
	if in.Amount == nil || in.Amount.Sign() <= 0 {
		return hold(fmt.Sprintf("amount %v is not positive", in.Amount))
	}
	name := in.Asset.String()
	if e.allow[in.Asset] {
		return e.credit(in, name+" is on the allow list")
	}
	for _, a := range e.policy.Allow {
		if !a.IsNative() && strings.EqualFold(a.Code, in.Asset.Code) {
			return quarantine(fmt.Sprintf("look-alike: %s is issued by %s, but the %s Manivard accepts is issued by %s",
				in.Asset.Code, in.Asset.Issuer, a.Code, a.Issuer))
		}
	}
	if in.Asset.IsNative() {
		return hold("native XLM is not on the allow list")
	}
	if e.issuers != nil {
		f, err := e.issuerFlags(ctx, in.Asset.Issuer)
		if err != nil {
			return hold("could not read the flags of " + name + "'s issuer from Horizon: " + err.Error())
		}
		if f.AuthClawbackEnabled {
			return quarantine(fmt.Sprintf("issuer %s has AUTH_CLAWBACK_ENABLED (Horizon): it can take %s back after it is credited",
				in.Asset.Issuer, in.Asset.Code))
		}
		if f.AuthRevocable {
			return quarantine(fmt.Sprintf("issuer %s has AUTH_REVOCABLE (Horizon): it can freeze %s after it is credited",
				in.Asset.Issuer, in.Asset.Code))
		}
	}
	if e.assay == nil {
		return hold(name + " is not on the allow list and no Assay server is configured")
	}

	r, err := e.scan(ctx, in.Asset)
	if err != nil {
		return hold("Assay could not check " + name + ": " + err.Error())
	}
	return e.judge(in, name, r)
}

func (e *Engine) judge(in Input, name string, r assayclient.Report) Verdict {
	reasons := []string{fmt.Sprintf("Assay severity %s for %s (scanned %s)", r.Severity, name, r.ScannedAt.UTC().Format(time.RFC3339))}
	for _, f := range r.Findings {
		if f.Severity != assayclient.Clear && f.Reasoning != "" {
			reasons = append(reasons, fmt.Sprintf("Assay %s: %s", f.Check, f.Reasoning))
		}
	}
	switch {
	case r.Stale || r.State != "valid":
		return hold(append(reasons, fmt.Sprintf("Assay report is not current (state %q, stale %v %s)", r.State, r.Stale, r.StaleReason))...)
	case r.Has(assayclient.MechanicAuthClawbackEnabled):
		return quarantine(append([]string{"issuer can claw back " + name + " after it is credited"}, reasons...)...)
	case r.Has(assayclient.MechanicAuthRevocable):
		return quarantine(append([]string{"issuer can freeze " + name + " after it is credited"}, reasons...)...)
	case r.Severity == assayclient.High || r.Severity == assayclient.Critical:
		return quarantine(reasons...)
	case r.Severity == assayclient.Medium:
		return hold(append(reasons, "severity medium needs an operator")...)
	case r.Severity == assayclient.Clear || r.Severity == assayclient.Low:
		return e.credit(in, reasons...)
	default:
		return hold(append(reasons, fmt.Sprintf("severity %q is not one Umbra credits", r.Severity))...)
	}
}

func (e *Engine) credit(in Input, reasons ...string) Verdict {
	limit, ok := e.policy.Ceiling[in.Asset]
	if !ok {
		limit = e.policy.DefaultCeiling
	}
	if limit != nil && in.Amount.Cmp(limit) > 0 {
		return hold(append(reasons, fmt.Sprintf("amount %s is over the %s ceiling of %s", in.Amount, in.Asset, limit))...)
	}
	return Verdict{Kind: Credit, Reasons: reasons}
}

func (e *Engine) scan(ctx context.Context, a asset.Asset) (assayclient.Report, error) {
	e.mu.Lock()
	c, ok := e.cache[a]
	e.mu.Unlock()
	if ok && e.now().Sub(c.at) < e.policy.CacheTTL {
		return c.report, nil
	}
	r, err := e.assay.Scan(ctx, a.Code, a.Issuer)
	if err != nil {
		return r, err
	}
	e.mu.Lock()
	e.cache[a] = cached{report: r, at: e.now()}
	e.mu.Unlock()
	return r, nil
}

func (e *Engine) issuerFlags(ctx context.Context, issuer string) (horizon.Flags, error) {
	e.mu.Lock()
	c, ok := e.flags[issuer]
	e.mu.Unlock()
	if ok && e.now().Sub(c.at) < e.policy.CacheTTL {
		return c.flags, nil
	}
	f, err := e.issuers.Flags(ctx, issuer)
	if err != nil {
		return f, err
	}
	e.mu.Lock()
	e.flags[issuer] = cachedFlags{flags: f, at: e.now()}
	e.mu.Unlock()
	return f, nil
}
