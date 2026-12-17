package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/umbra"
)

// With no language-model key the intelligence routes still work, except free-form questions.
func TestIntelligenceWithoutKey(t *testing.T) {
	s, srv := newServer(t)
	uid, err := s.Store.NewUser(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d := record(t, s, strings.Repeat("a", 64), uid, usdcID, 10_000_000, umbra.Quarantine, "look-alike issuer")

	var ov struct {
		Health struct {
			Total int `json:"total_deposits"`
		} `json:"health"`
		Operations []struct {
			Kind string `json:"kind"`
			Ref  struct {
				Kind, ID, Path string
			} `json:"ref"`
		} `json:"operations"`
		Assistant struct {
			Enabled bool `json:"enabled"`
		} `json:"assistant"`
		Tools []struct{ Name string } `json:"tools"`
	}
	getJSON(t, srv.URL+"/v1/intelligence/overview", http.StatusOK, &ov)
	if ov.Health.Total != 1 || ov.Assistant.Enabled || len(ov.Tools) == 0 {
		t.Errorf("overview %+v", ov)
	}
	if len(ov.Operations) != 1 || ov.Operations[0].Ref.Kind != "deposit" {
		t.Errorf("a quarantined deposit should wait for a person: %+v", ov.Operations)
	}

	var ex struct {
		Explanation struct {
			Cites []string `json:"cites"`
			Text  string   `json:"text"`
		} `json:"explanation"`
		RephraseError string `json:"rephrase_error"`
	}
	getJSON(t, srv.URL+"/v1/intelligence/explain/"+itoa(d.ID)+"?rephrase=1", http.StatusOK, &ex)
	if len(ex.Explanation.Cites) == 0 || ex.RephraseError == "" || !strings.Contains(ex.Explanation.Text, "QUARANTINE") {
		t.Errorf("explain %+v", ex)
	}
	getJSON(t, srv.URL+"/v1/intelligence/explain/9999", http.StatusNotFound, nil)
	getJSON(t, srv.URL+"/v1/intelligence/explain/x", http.StatusBadRequest, nil)
	getJSON(t, srv.URL+"/v1/intelligence/anomalies", http.StatusOK, nil)
	getJSON(t, srv.URL+"/v1/intelligence/tools", http.StatusOK, nil)

	resp, err := http.Post(srv.URL+"/v1/intelligence/ask", "application/json", strings.NewReader(`{"question":"what is wrong?"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("ask without a key: %d, want 503", resp.StatusCode)
	}

	s.OperatorToken = "tok"
	resp, _ = http.Post(srv.URL+"/v1/intelligence/ask", "application/json", strings.NewReader(`{"question":"x"}`))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("ask with an operator token set and none sent: %d, want 401", resp.StatusCode)
	}
}
