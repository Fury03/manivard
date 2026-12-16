package umbra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

// Released policy files may never change. Adding a version means adding its hash here.
var releasedPolicyHashes = map[string]string{
	"manivard-public/v1":  "4bac370b38cbbd67e36085f7ec485f5c69e3ccb5c34424f0760b338a0989a680",
	"manivard-public/v2":  "6204feda649c417dd6769c7eb6c153dfe6434b9ad630a65c4f4ea739a55731a4",
	"manivard-testnet/v1": "e6ebafe644e564759930caaa9a3d0cbcc676cb16d2e31807081368483ed388b1",
	"manivard-testnet/v2": "e76572cd9ac8857b2185cf68242335782c69b1146894a7643e66a20af759b44c",
}

func TestPolicyFilesAreFrozen(t *testing.T) {
	got := ReleasedPolicies()
	want := make([]string, 0, len(releasedPolicyHashes))
	for k := range releasedPolicyHashes {
		want = append(want, k)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("released policies %v, want %v: add the new file's hash to releasedPolicyHashes", got, want)
	}
	for name, hash := range releasedPolicyHashes {
		b, err := policyFiles.ReadFile("policies/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if h := hex.EncodeToString(sum[:]); h != hash {
			t.Errorf("policies/%s.json changed (sha256 %s): released versions are frozen, add a new version instead", name, h)
		}
		id, v, _ := strings.Cut(name, "/v")
		n := 0
		for _, c := range v {
			n = n*10 + int(c-'0')
		}
		if _, err := LoadPolicy(id, n); err != nil {
			t.Errorf("load %s: %v", name, err)
		}
	}
}

func TestLoadPolicy(t *testing.T) {
	p, err := LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Allow, usdc) || !slices.Contains(p.Allow, asset.Native) {
		t.Errorf("allow list %v", p.Allow)
	}
	if p.maxAge(SourceHorizonFlags) != 5*time.Minute || p.maxAge(SourceAssay) != time.Hour {
		t.Errorf("max ages %v", p.MaxAge)
	}
	if _, err := LoadPolicy("manivard-testnet", 99); err == nil {
		t.Error("loaded a version that is not released")
	}
	for _, bad := range []string{
		`{"id":"x","version":0,"allow":[]}`,
		`{"id":"x","version":1,"allow":["USDC"]}`,
		`{"id":"x","version":1,"allow":[],"max_evidence_age_seconds":{"vibes":1}}`,
		`{"id":"x","version":1,"allow":[],"surprise":true}`,
	} {
		if _, err := ParsePolicy([]byte(bad)); err == nil {
			t.Errorf("parsed %s", bad)
		}
	}
	// The hash ignores the cache setting and changes with any rule.
	q := p
	q.CacheTTL = time.Hour
	if q.Hash() != p.Hash() {
		t.Error("cache TTL changed the hash")
	}
	q.Allow = q.Allow[:1]
	if q.Hash() == p.Hash() {
		t.Error("a different allow list has the same hash")
	}
}

// A stored decision, read back and re-evaluated with its recorded policy version and
// evidence, gives the same verdict, whatever the live sources do afterwards.
func TestReevaluateStoredDecision(t *testing.T) {
	p, err := LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	plain := asset.Asset{Code: "PLN", Issuer: gold.Issuer}
	medium := asset.Asset{Code: "MED", Issuer: "GCENG645P6WRGRJFMIWSLHVVVDBPX2MIJCEARYP7D66T7L76AKSSWEHW"}
	issuers := &fakeIssuers{flags: map[string]horizon.Flags{trap.Issuer: {AuthClawbackEnabled: true}, gold.Issuer: {}, medium.Issuer: {}}}
	assay := &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear), "MED": report(assayclient.Medium)}}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		in   Input
		want Kind
	}{
		{"allow list", context.Background(), Input{usdc, big.NewInt(5), "c1"}, Credit},
		{"look-alike", context.Background(), Input{fake, big.NewInt(5), "c1"}, Quarantine},
		{"clawback flags", context.Background(), Input{trap, big.NewInt(5), "c1"}, Quarantine},
		{"assay clear", context.Background(), Input{plain, big.NewInt(5), "c1"}, Credit},
		{"assay medium", context.Background(), Input{medium, big.NewInt(5), "c1"}, Hold},
		{"assay has never seen it", context.Background(), Input{asset.Asset{Code: "NONE", Issuer: gold.Issuer}, big.NewInt(5), "c1"}, Hold},
		{"horizon has never seen the issuer", context.Background(), Input{asset.Asset{Code: "X", Issuer: usdc.Issuer}, big.NewInt(5), "c1"}, Hold},
		{"no customer", context.Background(), Input{usdc, big.NewInt(5), ""}, Hold},
		{"deadline", cancelled, Input{usdc, big.NewInt(5), "c1"}, Hold},
	}
	e := New(p, assay, issuers)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := e.Decide(c.ctx, c.in)
			if d.Kind != c.want {
				t.Fatalf("live: %s %v, want %s", d.Kind, d.Reasons, c.want)
			}
			if len(d.Codes) == 0 || len(d.Reasons) == 0 || d.Source == "" {
				t.Fatalf("incomplete record: %+v", d.Verdict)
			}
			// Store and read back, as the ledger does.
			b, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var stored Decision
			if err := json.Unmarshal(b, &stored); err != nil {
				t.Fatal(err)
			}
			// Hours later, with the sources changed or gone, the record still replays.
			reloaded, err := LoadPolicy(stored.PolicyID, stored.PolicyVersion)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Reevaluate(reloaded, stored)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, d.Verdict) {
				t.Fatalf("re-evaluated\n %+v\nwant\n %+v", got, d.Verdict)
			}
		})
	}

	d := e.Decide(context.Background(), Input{trap, big.NewInt(5), "c1"})
	tampered := d
	tampered.Evidence.Items = []Item{{Source: SourceHorizonFlags, Subject: trap.Issuer, FetchedAt: d.EvaluatedAt, Flags: &horizon.Flags{}}}
	if _, err := Reevaluate(p, tampered); err == nil {
		t.Error("re-evaluated evidence that does not match its hash")
	}
	other := p
	other.Allow = append(slices.Clone(p.Allow), trap)
	if _, err := Reevaluate(other, d); err == nil {
		t.Error("re-evaluated with a changed policy of the same version")
	}
	if _, err := Reevaluate(Policy{ID: "manivard-testnet", Version: 2}, d); err == nil {
		t.Error("re-evaluated with another version")
	}
}

// Missing or stale evidence never gives credit: it gives hold, marked for retry.
func TestStaleOrMissingEvidenceHolds(t *testing.T) {
	plain := asset.Asset{Code: "PLN", Issuer: gold.Issuer}
	in := Input{plain, big.NewInt(5), "c1"}
	p := Policy{ID: "t", Version: 1, MaxAge: map[string]time.Duration{SourceHorizonFlags: time.Minute, SourceAssay: time.Minute},
		CacheTTL: time.Hour} // the cache outlives the evidence on purpose
	start := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

	check := func(t *testing.T, d Decision, code string) {
		t.Helper()
		if d.Kind != Hold || !d.Retry || !slices.Contains(d.Codes, code) {
			t.Fatalf("got %s %v %v retry=%v, want hold with %s", d.Kind, d.Codes, d.Reasons, d.Retry, code)
		}
		v, err := Reevaluate(p, d)
		if err != nil || v.Kind != Hold {
			t.Fatalf("replay: %v %v", v, err)
		}
	}

	t.Run("stale flags", func(t *testing.T) {
		e := New(p, &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear)}},
			&fakeIssuers{flags: map[string]horizon.Flags{gold.Issuer: {}}})
		now := start
		e.now = func() time.Time { return now }
		if d := e.Decide(context.Background(), in); d.Kind != Credit {
			t.Fatalf("fresh evidence: %s %v", d.Kind, d.Reasons)
		}
		now = start.Add(2 * time.Minute) // cached flags are now two minutes old
		check(t, e.Decide(context.Background(), in), CodeEvidenceStale)
	})
	t.Run("stale Assay report", func(t *testing.T) {
		e := New(p, &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear)}}, nil)
		now := start
		e.now = func() time.Time { return now }
		e.Decide(context.Background(), in)
		now = start.Add(time.Hour - time.Second)
		check(t, e.Decide(context.Background(), in), CodeEvidenceStale)
	})
	t.Run("flags missing", func(t *testing.T) {
		e := New(p, &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear)}},
			&fakeIssuers{err: errors.New("connection refused")})
		check(t, e.Decide(context.Background(), in), CodeEvidenceMissing)
	})
	t.Run("Assay missing", func(t *testing.T) {
		e := New(p, &fakeAssay{err: errors.New("timeout")}, nil)
		check(t, e.Decide(context.Background(), in), CodeEvidenceMissing)
	})
	t.Run("Assay says its report is stale", func(t *testing.T) {
		r := report(assayclient.Clear)
		r.Stale, r.State = true, "stale"
		e := New(p, &fakeAssay{reports: map[string]assayclient.Report{"PLN": r}}, nil)
		check(t, e.Decide(context.Background(), in), CodeAssayNotCurrent)
	})
	t.Run("evidence missing from a record", func(t *testing.T) {
		e := New(p, &fakeAssay{reports: map[string]assayclient.Report{"PLN": report(assayclient.Clear)}}, nil)
		d := e.Decide(context.Background(), in)
		d.Evidence.Items = nil
		d.EvidenceHash = d.Evidence.Hash()
		v, err := Reevaluate(p, d)
		if err != nil || v.Kind != Hold || !slices.Contains(v.Codes, CodeEvidenceMissing) {
			t.Fatalf("replay without evidence: %+v %v", v, err)
		}
	})
}
