package umbra

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

var (
	usdc = asset.Asset{Code: "USDC", Issuer: "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"}
	fake = asset.Asset{Code: "USDC", Issuer: "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"}
	trap = asset.Asset{Code: "TRAP", Issuer: "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"}
	gold = asset.Asset{Code: "GOLD", Issuer: "GAG5TPMUQZDZBI67LDYKXPAAWRGQNKI5IIRKPYFSJTWC3QCKDZZNLXZP"}
)

// fakeAssay returns a canned report or error per asset code, and counts calls.
type fakeAssay struct {
	reports map[string]assayclient.Report
	err     error
	calls   int
}

func (f *fakeAssay) Scan(ctx context.Context, code, issuer string) (assayclient.Report, error) {
	f.calls++
	if err := ctx.Err(); err != nil {
		return assayclient.Report{}, err
	}
	if f.err != nil {
		return assayclient.Report{}, f.err
	}
	r, ok := f.reports[code]
	if !ok {
		return r, &assayclient.Error{Status: 404, Code: "asset_not_found", Message: "asset not found"}
	}
	r.Asset = assayclient.Asset{Code: code, Issuer: issuer}
	return r, nil
}

func report(sev assayclient.Severity, mechanics ...string) assayclient.Report {
	return assayclient.Report{SchemaVersion: 1, Severity: sev, State: "valid", Mechanics: mechanics,
		ScannedAt: time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)}
}

func TestDecide(t *testing.T) {
	user := uint64(7)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	assay := &fakeAssay{reports: map[string]assayclient.Report{
		"TRAP": report(assayclient.High, assayclient.MechanicAuthRevocable, assayclient.MechanicAuthClawbackEnabled),
		"FRZ":  report(assayclient.Medium, assayclient.MechanicAuthRevocable),
		"GOLD": report(assayclient.Clear),
		"LOW":  report(assayclient.Low),
		"MED":  report(assayclient.Medium),
		"CRIT": report(assayclient.Critical),
		"UNEV": report(assayclient.Unevaluated),
		"NEW":  report("brand_new_level"),
		"OLD":  func() assayclient.Report { r := report(assayclient.Clear); r.Stale, r.State = true, "stale"; return r }(),
	}}
	e := New(Policy{
		Allow:          []asset.Asset{asset.Native, usdc},
		Ceiling:        map[asset.Asset]*big.Int{usdc: big.NewInt(1_000_000_000)},
		DefaultCeiling: big.NewInt(500),
	}, assay, nil)
	other := func(code string) asset.Asset { return asset.Asset{Code: code, Issuer: gold.Issuer} }

	tests := []struct {
		name   string
		ctx    context.Context
		in     Input
		want   Kind
		reason string // a substring one of the reasons must contain
	}{
		{"allowed USDC", context.Background(), Input{usdc, big.NewInt(5), &user}, Credit, "allow list"},
		{"native", context.Background(), Input{asset.Native, big.NewInt(1), &user}, Credit, "allow list"},
		{"allowed but over its ceiling", context.Background(), Input{usdc, big.NewInt(1_000_000_001), &user}, Hold, "ceiling"},
		{"look-alike USDC", context.Background(), Input{fake, big.NewInt(5), &user}, Quarantine, "look-alike"},
		{"look-alike, lower case", context.Background(), Input{asset.Asset{Code: "usdc", Issuer: fake.Issuer}, big.NewInt(5), &user}, Quarantine, "look-alike"},
		{"trap: clawback", context.Background(), Input{trap, big.NewInt(5), &user}, Quarantine, "claw back"},
		{"revocable only", context.Background(), Input{other("FRZ"), big.NewInt(5), &user}, Quarantine, "freeze"},
		{"clear", context.Background(), Input{gold, big.NewInt(5), &user}, Credit, "severity clear"},
		{"clear but over default ceiling", context.Background(), Input{gold, big.NewInt(501), &user}, Hold, "ceiling"},
		{"low", context.Background(), Input{other("LOW"), big.NewInt(5), &user}, Credit, "severity low"},
		{"medium", context.Background(), Input{other("MED"), big.NewInt(5), &user}, Hold, "operator"},
		{"critical", context.Background(), Input{other("CRIT"), big.NewInt(5), &user}, Quarantine, "critical"},
		{"unevaluated", context.Background(), Input{other("UNEV"), big.NewInt(5), &user}, Hold, "unevaluated"},
		{"unknown level", context.Background(), Input{other("NEW"), big.NewInt(5), &user}, Hold, "brand_new_level"},
		{"stale report", context.Background(), Input{other("OLD"), big.NewInt(5), &user}, Hold, "not current"},
		{"asset Assay cannot find", context.Background(), Input{other("NONE"), big.NewInt(5), &user}, Hold, "asset_not_found"},
		{"no user id", context.Background(), Input{usdc, big.NewInt(5), nil}, Hold, "user id"},
		{"zero amount", context.Background(), Input{usdc, big.NewInt(0), &user}, Hold, "not positive"},
		{"nil amount", context.Background(), Input{usdc, nil, &user}, Hold, "not positive"},
		{"cancelled context", cancelled, Input{usdc, big.NewInt(5), &user}, Hold, "deadline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := e.Decide(tt.ctx, tt.in)
			if v.Kind != tt.want {
				t.Fatalf("got %s, want %s (%v)", v.Kind, tt.want, v.Reasons)
			}
			if !strings.Contains(strings.Join(v.Reasons, " | "), tt.reason) {
				t.Fatalf("reasons %q do not mention %q", v.Reasons, tt.reason)
			}
		})
	}
}

// Umbra fails closed: with Assay down, slow or absent, nothing outside the allow list
// is credited.
func TestFailsClosed(t *testing.T) {
	user := uint64(1)
	in := Input{gold, big.NewInt(5), &user}

	down := New(Policy{Allow: []asset.Asset{usdc}}, &fakeAssay{err: errors.New("connection refused")}, nil)
	if v := down.Decide(context.Background(), in); v.Kind != Hold || !strings.Contains(v.Reasons[0], "connection refused") {
		t.Errorf("Assay down: %+v", v)
	}

	degraded := New(Policy{}, &fakeAssay{err: assayclient.ErrUndetermined}, nil)
	if v := degraded.Decide(context.Background(), in); v.Kind != Hold {
		t.Errorf("Assay degraded: %+v", v)
	}

	slow := New(Policy{}, &fakeAssay{reports: map[string]assayclient.Report{"GOLD": report(assayclient.Clear)}}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	if v := slow.Decide(ctx, in); v.Kind != Hold {
		t.Errorf("deadline passed: %+v", v)
	}

	none := New(Policy{Allow: []asset.Asset{usdc}}, nil, nil)
	if v := none.Decide(context.Background(), in); v.Kind != Hold {
		t.Errorf("no Assay configured: %+v", v)
	}
	if v := none.Decide(context.Background(), Input{asset.Native, big.NewInt(5), &user}); v.Kind != Hold {
		t.Errorf("native not allowed: %+v", v)
	}
}

func TestCache(t *testing.T) {
	user := uint64(1)
	in := Input{gold, big.NewInt(5), &user}
	assay := &fakeAssay{reports: map[string]assayclient.Report{"GOLD": report(assayclient.Clear)}}
	e := New(Policy{CacheTTL: time.Minute}, assay, nil)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return now }

	e.Decide(context.Background(), in)
	e.Decide(context.Background(), in)
	if assay.calls != 1 {
		t.Fatalf("%d Assay calls within the TTL, want 1", assay.calls)
	}
	now = now.Add(time.Minute)
	e.Decide(context.Background(), in)
	if assay.calls != 2 {
		t.Fatalf("%d Assay calls after the TTL, want 2", assay.calls)
	}

	// Errors are not cached: the next deposit asks again.
	assay.err = errors.New("down")
	now = now.Add(2 * time.Minute)
	e.Decide(context.Background(), in)
	assay.err = nil
	if v := e.Decide(context.Background(), in); v.Kind != Credit || assay.calls != 4 {
		t.Fatalf("after an error: %+v, %d calls", v, assay.calls)
	}
}

// fakeIssuers returns canned flags per issuer, or an error for any other.
type fakeIssuers struct {
	flags map[string]horizon.Flags
	err   error
	calls int
}

func (f *fakeIssuers) Flags(_ context.Context, account string) (horizon.Flags, error) {
	f.calls++
	if f.err != nil {
		return horizon.Flags{}, f.err
	}
	fl, ok := f.flags[account]
	if !ok {
		return fl, horizon.ErrNotFound
	}
	return fl, nil
}

func TestIssuerFlags(t *testing.T) {
	user := uint64(1)
	revocable := asset.Asset{Code: "FRZ", Issuer: "GREVOCABLE"}
	plain := asset.Asset{Code: "PLN", Issuer: "GPLAIN"}
	issuers := &fakeIssuers{flags: map[string]horizon.Flags{
		trap.Issuer:      {AuthRevocable: true, AuthClawbackEnabled: true},
		revocable.Issuer: {AuthRevocable: true},
		plain.Issuer:     {},
		usdc.Issuer:      {AuthRevocable: true}, // Circle's testnet issuer, as on Horizon
	}}
	clearAssay := &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear)}}
	e := New(Policy{Allow: []asset.Asset{usdc}}, clearAssay, issuers)

	tests := []struct {
		name   string
		in     asset.Asset
		want   Kind
		reason string
	}{
		{"clawback issuer, without asking Assay", trap, Quarantine, "AUTH_CLAWBACK_ENABLED"},
		{"revocable issuer", revocable, Quarantine, "AUTH_REVOCABLE"},
		{"allow-listed USDC skips the flag check", usdc, Credit, "allow list"},
		{"plain issuer goes on to Assay", plain, Credit, "severity clear"},
		{"unknown issuer", asset.Asset{Code: "NEW", Issuer: "GUNKNOWN"}, Hold, "account not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := e.Decide(context.Background(), Input{tt.in, big.NewInt(5), &user})
			if v.Kind != tt.want || !strings.Contains(strings.Join(v.Reasons, " | "), tt.reason) {
				t.Fatalf("got %s %q, want %s mentioning %q", v.Kind, v.Reasons, tt.want, tt.reason)
			}
		})
	}
	if clearAssay.calls != 1 {
		t.Errorf("Assay called %d times, want once (only for the plain issuer)", clearAssay.calls)
	}

	// Horizon down: hold, even if Assay would say clear.
	down := New(Policy{}, clearAssay, &fakeIssuers{err: errors.New("connection refused")})
	if v := down.Decide(context.Background(), Input{plain, big.NewInt(5), &user}); v.Kind != Hold {
		t.Errorf("Horizon down: %+v", v)
	}

	// Without Assay, a clawback issuer is still quarantined; a plain one is held.
	noAssay := New(Policy{}, nil, issuers)
	if v := noAssay.Decide(context.Background(), Input{trap, big.NewInt(5), &user}); v.Kind != Quarantine {
		t.Errorf("trap without Assay: %+v", v)
	}
	if v := noAssay.Decide(context.Background(), Input{plain, big.NewInt(5), &user}); v.Kind != Hold {
		t.Errorf("plain without Assay: %+v", v)
	}
}
