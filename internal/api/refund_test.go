package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/umbra"
)

func postRefund(t *testing.T, url string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestRecordRefund(t *testing.T) {
	s, srv := newServer(t)
	if _, err := s.Store.NewUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	q := record(t, s, strings.Repeat("e", 64), 10001, "TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K", 50_000_000,
		umbra.Quarantine, "issuer can claw back")
	c := record(t, s, strings.Repeat("f", 64), 10001, usdcID, 10_000_000, umbra.Credit, "allow list")
	url := func(id int64) string { return srv.URL + "/v1/deposits/" + itoa(id) + "/refund" }
	tx := strings.Repeat("ab", 32)

	if code, _ := postRefund(t, url(q.ID), refundRequest{Operator: "ada", RefundTx: tx}); code != http.StatusServiceUnavailable {
		t.Fatalf("without a machine: %d, want 503", code)
	}
	s.Machine = &lifecycle.Machine{Store: s.Store, Umbra: fixed{umbra.Credit, []string{"x"}}, Log: s.Log}

	for name, body := range map[string]refundRequest{"no operator": {RefundTx: tx}, "bad hash": {Operator: "ada", RefundTx: "nope"}} {
		if code, _ := postRefund(t, url(q.ID), body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, _ := postRefund(t, url(c.ID), refundRequest{Operator: "ada", RefundTx: tx}); code != http.StatusConflict {
		t.Errorf("refunding a credited deposit: %d, want 409", code)
	}
	if code, _ := postRefund(t, url(9999), refundRequest{Operator: "ada", RefundTx: tx}); code != http.StatusNotFound {
		t.Errorf("unknown deposit: %d, want 404", code)
	}
	code, out := postRefund(t, url(q.ID), refundRequest{Operator: "ada", RefundTx: tx})
	if code != http.StatusOK {
		t.Fatalf("refund: %d %v", code, out)
	}
	if dep, _ := out["deposit"].(map[string]any); dep["state"] != "refunded" {
		t.Errorf("deposit after refund: %v", out["deposit"])
	}
	if code, _ := postRefund(t, url(q.ID), refundRequest{Operator: "ada", RefundTx: tx}); code != http.StatusConflict {
		t.Errorf("a second refund: %d, want 409", code)
	}
}
