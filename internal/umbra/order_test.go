package umbra

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Fury03/manivard/internal/horizon"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

// undeterminedAssay answers like assay serve when one check could not conclude: the
// report and an error wrapping ErrUndetermined.
type undeterminedAssay struct{ r assayclient.Report }

func (u undeterminedAssay) Scan(ctx context.Context, code, issuer string) (assayclient.Report, error) {
	r := u.r
	r.Asset = assayclient.Asset{Code: code, Issuer: issuer}
	return r, fmt.Errorf("%w: reputation", assayclient.ErrUndetermined)
}

func incomplete(sev assayclient.Severity, mechanics ...string) assayclient.Report {
	r := report(sev, mechanics...)
	r.State, r.Undetermined, r.UndeterminedChecks = "unknown", true, []string{"reputation"}
	return r
}

// TestPolicyV2AssayFirst checks v2's evidence order and its use of incomplete Assay
// reports, and that v1 decides the same inputs as before.
func TestPolicyV2AssayFirst(t *testing.T) {
	v1, err := LoadPolicy("manivard-testnet", 1)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := LoadPolicy("manivard-testnet", 2)
	if err != nil {
		t.Fatal(err)
	}
	clawback := &fakeIssuers{flags: map[string]horizon.Flags{trap.Issuer: {AuthClawbackEnabled: true}, gold.Issuer: {}}}
	clean := &fakeIssuers{flags: map[string]horizon.Flags{trap.Issuer: {}, gold.Issuer: {}}}
	trapReport := incomplete(assayclient.High, assayclient.MechanicAuthRevocable, assayclient.MechanicAuthClawbackEnabled)

	tests := []struct {
		name    string
		p       Policy
		assay   Scanner
		issuers Issuers
		in      Input
		want    Kind
		source  string
		code    string
		sources []string // evidence items fetched, in order
	}{
		{"v2 TRAP: Assay first, incomplete report with clawback", v2, undeterminedAssay{trapReport}, clawback,
			Input{trap, big.NewInt(5), "7"}, Quarantine, SourceAssay, CodeIssuerClawback, []string{SourceAssay}},
		{"v1 TRAP: flags first", v1, undeterminedAssay{trapReport}, clawback,
			Input{trap, big.NewInt(5), "7"}, Quarantine, SourceHorizonFlags, CodeIssuerClawback, []string{SourceHorizonFlags}},
		{"v1 holds an incomplete report", v1, undeterminedAssay{incomplete(assayclient.High)}, clean,
			Input{trap, big.NewInt(5), "7"}, Hold, SourceAssay, CodeEvidenceMissing, []string{SourceHorizonFlags, SourceAssay}},
		{"v2 incomplete and high severity quarantines", v2, undeterminedAssay{incomplete(assayclient.High)}, clean,
			Input{trap, big.NewInt(5), "7"}, Quarantine, SourceAssay, CodeAssaySeverity + "high", []string{SourceAssay}},
		{"v2 never credits an incomplete clear report", v2, undeterminedAssay{incomplete(assayclient.Clear)}, clean,
			Input{gold, big.NewInt(5), "7"}, Hold, SourceAssay, CodeAssayNotCurrent, []string{SourceAssay}},
		{"v2 without Assay falls back to flags", v2, nil, clawback,
			Input{trap, big.NewInt(5), "7"}, Quarantine, SourceHorizonFlags, CodeIssuerClawback, []string{SourceAssay, SourceHorizonFlags}},
		{"v2 Assay down and flags clean holds", v2, &fakeAssay{err: errors.New("connection refused")}, clean,
			Input{gold, big.NewInt(5), "7"}, Hold, SourceAssay, CodeEvidenceMissing, []string{SourceAssay, SourceHorizonFlags}},
		{"v2 without Assay and clean flags holds", v2, nil, clean,
			Input{gold, big.NewInt(5), "7"}, Hold, SourceNone, CodeAssayNotConfigured, []string{SourceAssay, SourceHorizonFlags}},
		{"v2 Assay down and flags down holds", v2, &fakeAssay{err: errors.New("connection refused")}, &fakeIssuers{err: errors.New("timeout")},
			Input{trap, big.NewInt(5), "7"}, Hold, SourceAssay, CodeEvidenceMissing, []string{SourceAssay, SourceHorizonFlags}},
		{"v2 complete clear report credits", v2, &fakeAssay{reports: map[string]assayclient.Report{"GOLD": report(assayclient.Clear)}}, clean,
			Input{gold, big.NewInt(5), "7"}, Credit, SourceAssay, CodeAssaySeverity + "clear", []string{SourceAssay}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := New(tc.p, tc.assay, tc.issuers)
			e.SetNow(func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC) })
			d := e.Decide(context.Background(), tc.in)
			if d.Verdict.Kind != tc.want || d.Verdict.Source != tc.source || !slices.Contains(d.Verdict.Codes, tc.code) {
				t.Fatalf("got %s from %s %v (%s), want %s from %s with %s", d.Verdict.Kind, d.Verdict.Source, d.Verdict.Codes,
					strings.Join(d.Verdict.Reasons, "; "), tc.want, tc.source, tc.code)
			}
			var got []string
			for _, it := range d.Evidence.Items {
				got = append(got, it.Source)
			}
			if !slices.Equal(got, tc.sources) {
				t.Errorf("evidence %v, want %v", got, tc.sources)
			}
			if d.PolicyVersion != tc.p.Version {
				t.Errorf("policy version %d, want %d", d.PolicyVersion, tc.p.Version)
			}
			// The stored decision replays to the same verdict under its own policy.
			again, err := Reevaluate(tc.p, d)
			if err != nil {
				t.Fatal(err)
			}
			if again.Kind != d.Verdict.Kind || !slices.Equal(again.Codes, d.Verdict.Codes) {
				t.Errorf("replay gave %s %v, want %s %v", again.Kind, again.Codes, d.Verdict.Kind, d.Verdict.Codes)
			}
		})
	}
}

func TestPolicyV2Fields(t *testing.T) {
	for _, bad := range []string{
		`{"id":"x","version":1,"allow":[],"evidence_order":["assay"]}`,
		`{"id":"x","version":1,"allow":[],"evidence_order":["assay","assay"]}`,
		`{"id":"x","version":1,"allow":[],"assay_incomplete":"credit"}`,
	} {
		if _, err := ParsePolicy([]byte(bad)); err == nil {
			t.Errorf("ParsePolicy(%s) accepted it", bad)
		}
	}
	v1, _ := LoadPolicy("manivard-testnet", 1)
	if v1.EvidenceOrder != nil || v1.AssayIncomplete != "" || v1.assayFirst() {
		t.Errorf("v1 has %v %q, want the defaults", v1.EvidenceOrder, v1.AssayIncomplete)
	}
}
