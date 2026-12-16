package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/umbra"
)

func TestOperatorToken(t *testing.T) {
	s, srv := newServer(t)
	s.Machine = &lifecycle.Machine{Store: s.Store, Umbra: fixed{umbra.Credit, []string{"x"}}, Log: s.Log}
	s.OperatorToken = "s3cret"
	url := srv.URL + "/v1/treasury/sweeps"
	post := func(auth string) int {
		req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := post(""); c != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", c)
	}
	if c := post("Bearer wrong"); c != http.StatusUnauthorized {
		t.Errorf("wrong token: %d, want 401", c)
	}
	if c := post("Bearer s3cret"); c != http.StatusBadRequest {
		t.Errorf("right token reaches the handler (empty body is a 400): %d", c)
	}
}
