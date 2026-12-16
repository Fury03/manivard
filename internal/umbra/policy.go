package umbra

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/asset"
)

// Evidence sources, as decision records name them.
const (
	SourceAllowList    = "allow_list"    // the policy's allow list settled it
	SourcePolicy       = "policy"        // another rule of the policy settled it, with no outside evidence
	SourceHorizonFlags = "horizon_flags" // the issuer's flags, read from Horizon
	SourceAssay        = "assay"         // Assay's report
	SourceNone         = "none"          // no evidence could be used
)

// Default evidence ages, used when a policy does not set them.
var defaultMaxAge = map[string]time.Duration{
	SourceHorizonFlags: 5 * time.Minute,
	SourceAssay:        time.Hour,
}

//go:embed policies/*/v*.json
var policyFiles embed.FS

// Policy is a versioned set of rules. Released versions live in policies/<id>/v<n>.json
// and are never edited.
type Policy struct {
	ID      string
	Version int
	// Allow lists the assets credited without asking Assay.
	Allow []asset.Asset
	// Ceiling caps a single credited deposit per asset, in stroops; larger ones are
	// held. Assets not listed use DefaultCeiling. Nil means no cap.
	Ceiling        map[asset.Asset]*big.Int
	DefaultCeiling *big.Int
	// MaxAge is how old each kind of evidence may be when a decision uses it. Sources
	// it does not list use the defaults (flags 5 min, Assay 1 h).
	MaxAge map[string]time.Duration
	// EvidenceOrder is the order outside evidence is consulted in. The default,
	// horizon_flags then assay, is policy v1's. With assay first, Horizon flags are the
	// fallback when Assay cannot be used: they can quarantine, never credit.
	EvidenceOrder []string
	// AssayIncomplete says what an Assay report in state "unknown" (a check could not
	// conclude) is worth. "hold" (the default) holds it. "use_determined" acts on what
	// the determined checks found: clawback, freeze or high severity quarantine; it
	// never credits on an incomplete report.
	AssayIncomplete string
	// CacheTTL is how long the engine reuses a fetched piece of evidence. Errors are
	// never cached. Zero means 60 s. An engine setting, not part of the policy's hash.
	CacheTTL time.Duration
}

type policyFile struct {
	ID              string            `json:"id"`
	Version         int               `json:"version"`
	Description     string            `json:"description,omitempty"`
	Allow           []string          `json:"allow"`
	Ceilings        map[string]string `json:"ceilings"`
	DefaultCeiling  string            `json:"default_ceiling"`
	MaxAgeSeconds   map[string]int64  `json:"max_evidence_age_seconds"`
	EvidenceOrder   []string          `json:"evidence_order,omitempty"`
	AssayIncomplete string            `json:"assay_incomplete,omitempty"`
}

// Values of AssayIncomplete.
const (
	AssayIncompleteHold          = "hold"
	AssayIncompleteUseDetermined = "use_determined"
)

// ParsePolicy reads a policy file.
func ParsePolicy(b []byte) (Policy, error) {
	var f policyFile
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Policy{}, fmt.Errorf("policy: %w", err)
	}
	if f.ID == "" || f.Version < 1 {
		return Policy{}, fmt.Errorf("policy: needs an id and a version of 1 or more")
	}
	p := Policy{ID: f.ID, Version: f.Version, Ceiling: map[asset.Asset]*big.Int{}, MaxAge: map[string]time.Duration{}}
	for _, s := range f.Allow {
		a, err := asset.Parse(s)
		if err != nil {
			return Policy{}, fmt.Errorf("policy %s v%d: allow: %w", f.ID, f.Version, err)
		}
		p.Allow = append(p.Allow, a)
	}
	for s, n := range f.Ceilings {
		a, err := asset.Parse(s)
		if err != nil {
			return Policy{}, fmt.Errorf("policy %s v%d: ceilings: %w", f.ID, f.Version, err)
		}
		v, ok := new(big.Int).SetString(n, 10)
		if !ok || v.Sign() < 0 {
			return Policy{}, fmt.Errorf("policy %s v%d: ceiling %q for %s is not a whole number of stroops", f.ID, f.Version, n, s)
		}
		p.Ceiling[a] = v
	}
	if f.DefaultCeiling != "" {
		v, ok := new(big.Int).SetString(f.DefaultCeiling, 10)
		if !ok || v.Sign() < 0 {
			return Policy{}, fmt.Errorf("policy %s v%d: default_ceiling %q is not a whole number of stroops", f.ID, f.Version, f.DefaultCeiling)
		}
		p.DefaultCeiling = v
	}
	for src, s := range f.MaxAgeSeconds {
		if _, ok := defaultMaxAge[src]; !ok {
			return Policy{}, fmt.Errorf("policy %s v%d: max_evidence_age_seconds: unknown source %q", f.ID, f.Version, src)
		}
		if s <= 0 {
			return Policy{}, fmt.Errorf("policy %s v%d: max_evidence_age_seconds.%s must be positive", f.ID, f.Version, src)
		}
		p.MaxAge[src] = time.Duration(s) * time.Second
	}
	if f.EvidenceOrder != nil {
		want := []string{SourceAssay, SourceHorizonFlags}
		got := slices.Sorted(slices.Values(f.EvidenceOrder))
		if !slices.Equal(got, want) {
			return Policy{}, fmt.Errorf("policy %s v%d: evidence_order must list %q and %q once each", f.ID, f.Version, SourceHorizonFlags, SourceAssay)
		}
		p.EvidenceOrder = f.EvidenceOrder
	}
	switch f.AssayIncomplete {
	case "", AssayIncompleteHold, AssayIncompleteUseDetermined:
		p.AssayIncomplete = f.AssayIncomplete
	default:
		return Policy{}, fmt.Errorf("policy %s v%d: assay_incomplete %q: want %q or %q", f.ID, f.Version, f.AssayIncomplete, AssayIncompleteHold, AssayIncompleteUseDetermined)
	}
	return p, nil
}

// LoadPolicy returns a released policy embedded in the binary.
func LoadPolicy(id string, version int) (Policy, error) {
	b, err := policyFiles.ReadFile(path.Join("policies", id, fmt.Sprintf("v%d.json", version)))
	if err != nil {
		return Policy{}, fmt.Errorf("policy %s v%d is not released in this build", id, version)
	}
	p, err := ParsePolicy(b)
	if err != nil {
		return Policy{}, err
	}
	if p.ID != id || p.Version != version {
		return Policy{}, fmt.Errorf("policies/%s/v%d.json says it is %s v%d", id, version, p.ID, p.Version)
	}
	return p, nil
}

// ReleasedPolicies lists the embedded policies as "id/vN".
func ReleasedPolicies() []string {
	var out []string
	dirs, _ := policyFiles.ReadDir("policies")
	for _, d := range dirs {
		files, _ := policyFiles.ReadDir(path.Join("policies", d.Name()))
		for _, f := range files {
			out = append(out, d.Name()+"/"+strings.TrimSuffix(f.Name(), ".json"))
		}
	}
	slices.Sort(out)
	return out
}

func (p Policy) assayFirst() bool {
	return len(p.EvidenceOrder) > 0 && p.EvidenceOrder[0] == SourceAssay
}

func (p Policy) maxAge(source string) time.Duration {
	if d, ok := p.MaxAge[source]; ok {
		return d
	}
	return defaultMaxAge[source]
}

// Hash is the SHA-256 of the policy's rules in a canonical form (descriptions and the
// cache setting left out). Two policies with the same hash decide the same way.
func (p Policy) Hash() string {
	f := policyFile{ID: p.ID, Version: p.Version, Ceilings: map[string]string{}, MaxAgeSeconds: map[string]int64{}}
	for _, a := range p.Allow {
		f.Allow = append(f.Allow, a.String())
	}
	for a, v := range p.Ceiling {
		f.Ceilings[a.String()] = v.String()
	}
	if p.DefaultCeiling != nil {
		f.DefaultCeiling = p.DefaultCeiling.String()
	}
	for src := range defaultMaxAge {
		f.MaxAgeSeconds[src] = int64(p.maxAge(src) / time.Second)
	}
	// Left out when unset, so policies written before these fields keep their hash.
	f.EvidenceOrder, f.AssayIncomplete = p.EvidenceOrder, p.AssayIncomplete
	b, _ := json.Marshal(f) // maps marshal with sorted keys
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
