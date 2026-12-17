package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/umbra"
)

func TestRecordSweep(t *testing.T) {
	s, srv := newServer(t)
	if _, err := s.Store.NewUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	record(t, s, strings.Repeat("1", 64), 10001, "native", 30_000_000, umbra.Credit, "allow list")
	url := srv.URL + "/v1/treasury/sweeps"
	tx := func(c string) string { return strings.Repeat(c, 64) }
	body := func(op, asset, amount, hash string) map[string]any {
		return map[string]any{"operator": op, "asset": asset, "amount": amount, "sweep_tx": hash}
	}

	if code, _ := postRefund(t, url, body("ada", "native", "10", tx("a"))); code != http.StatusServiceUnavailable {
		t.Fatalf("without a machine: %d, want 503", code)
	}
	s.Machine = &lifecycle.Machine{Store: s.Store, Umbra: fixed{umbra.Credit, []string{"x"}}, Log: s.Log}

	for name, b := range map[string]map[string]any{
		"no operator": body("", "native", "10", tx("a")), "no asset": body("ada", "", "10", tx("a")),
		"zero amount": body("ada", "native", "0", tx("a")), "not a number": body("ada", "native", "ten", tx("a")),
		"bad hash": body("ada", "native", "10", "nope"),
	} {
		if code, _ := postRefund(t, url, b); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, out := postRefund(t, url, body("ada", "native", "20000000", tx("a"))); code != http.StatusCreated || out["kind"] != "sweep" {
		t.Fatalf("sweep: %d %v", code, out)
	}
	if code, _ := postRefund(t, url, body("ada", "native", "20000000", tx("a"))); code != http.StatusConflict {
		t.Errorf("the same transaction twice: %d, want 409", code)
	}
	if code, _ := postRefund(t, url, body("ada", "native", "20000000", tx("b"))); code != http.StatusConflict {
		t.Errorf("more than the contract holds: %d, want 409", code)
	}
}

func TestTreasuryView(t *testing.T) {
	s, srv := newServer(t)
	if _, err := s.Store.NewUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Machine = &lifecycle.Machine{Store: s.Store, Umbra: fixed{umbra.Credit, []string{"x"}}, Log: s.Log}
	record(t, s, strings.Repeat("1", 64), 10001, "native", 30_000_000, umbra.Credit, "allow list")
	record(t, s, strings.Repeat("2", 64), 10001, "native", 5_000_000, umbra.Quarantine, "issuer can claw back")
	var out struct {
		Assets []TreasuryAsset `json:"assets"`
	}
	getJSON(t, srv.URL+"/v1/treasury", http.StatusOK, &out)
	if len(out.Assets) != 1 {
		t.Fatalf("assets %+v", out.Assets)
	}
	a := out.Assets[0]
	if a.Custody != "35000000" || a.Customers != "30000000" || a.Quarantine != "5000000" || a.Sweepable != "30000000" || a.Treasury != "0" {
		t.Errorf("view before a sweep: %+v", a)
	}
	postRefund(t, srv.URL+"/v1/treasury/sweeps", map[string]any{"operator": "ada", "asset": "native", "amount": "30000000", "sweep_tx": strings.Repeat("c", 64)})
	getJSON(t, srv.URL+"/v1/treasury", http.StatusOK, &out)
	if a := out.Assets[0]; a.Custody != "5000000" || a.Treasury != "30000000" || a.Sweepable != "0" {
		t.Errorf("view after a sweep: %+v", a)
	}
}
