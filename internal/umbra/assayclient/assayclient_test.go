package assayclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

const (
	// trap is a synthetic report in the shape of Assay's openapi.yaml; its check name,
	// title and reasoning are made up for the test.
	issuer = "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"
	trap   = `{"schema_version":1,"asset":{"code":"TRAP","issuer":"` + issuer + `"},
		"severity":"high","base_severity":"high","escalated":false,"accountability":"unknown",
		"state":"valid","stale":false,"undetermined":false,"undetermined_checks":[],
		"mechanics":["auth_revocable","auth_clawback_enabled"],
		"findings":[{"check":"issuer_flags","title":"Issuer can claw back","severity":"high","escalation":false,
		"undetermined":false,"reasoning":"AUTH_CLAWBACK_ENABLED is set","mechanics":["auth_clawback_enabled"],"evidence":[]}],
		"evidence":[],"scanned_at":"2026-12-16T08:00:00Z"}`
	// Bodies returned by assay serve (4dd20d342fa6) on Dec 16 2026.
	realNative   = `{"error":"native asset has no issuer and no authorization flags: \"XLM\" cannot be scanned or attested","code":"invalid_asset"}`
	realWrongNet = `{"error":"scan failed: scan: network declared \"Public Global Stellar Network ; September 2015\" but Horizon at https://horizon-testnet.stellar.org serves \"Test SDF Network ; September 2015\"","code":"upstream_unavailable"}`
)

func server(t *testing.T, status int, header map[string]string, body string) (*Client, *http.Request) {
	t.Helper()
	var got http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		for k, v := range header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", srv.Client()), &got
}

func TestScan(t *testing.T) {
	c, req := server(t, 200, map[string]string{"X-Assay-Undetermined": "false"}, trap)
	r, err := c.Scan(context.Background(), "TRAP", issuer)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.Path != "/api/v1/scan" || req.URL.Query().Get("asset") != "TRAP-"+issuer {
		t.Errorf("request %s", req.URL)
	}
	if r.Severity != High || !r.Has(MechanicAuthClawbackEnabled) || len(r.Findings) != 1 || r.ScannedAt.IsZero() {
		t.Errorf("report %+v", r)
	}
}

func TestScanRefuses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header map[string]string
		body   string
		check  func(error) bool
	}{
		{"undetermined header", 200, map[string]string{"X-Assay-Undetermined": "true"}, trap,
			func(err error) bool { return errors.Is(err, ErrUndetermined) }},
		{"undetermined body", 200, nil,
			`{"schema_version":1,"asset":{"code":"TRAP","issuer":"` + issuer + `"},"severity":"clear","undetermined":true,"undetermined_checks":["directory"]}`,
			func(err error) bool { return errors.Is(err, ErrUndetermined) }},
		{"unknown schema", 200, nil, `{"schema_version":2,"asset":{"code":"TRAP","issuer":"` + issuer + `"},"severity":"clear"}`,
			func(err error) bool { return err != nil }},
		{"report for another asset", 200, nil, `{"schema_version":1,"asset":{"code":"USDC","issuer":"` + issuer + `"},"severity":"clear"}`,
			func(err error) bool { return err != nil }},
		{"not json", 200, nil, `<html>`, func(err error) bool { return err != nil }},
		{"wrong network (real body)", 502, nil, realWrongNet, func(err error) bool {
			var e *Error
			return errors.As(err, &e) && e.Status == 502 && e.Code == "upstream_unavailable"
		}},
		{"native (real body)", 400, nil, realNative, func(err error) bool {
			var e *Error
			return errors.As(err, &e) && e.Code == "invalid_asset"
		}},
		{"proxy error page", 503, nil, `Service Unavailable`, func(err error) bool {
			var e *Error
			return errors.As(err, &e) && e.Status == 503
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := server(t, tt.status, tt.header, tt.body)
			_, err := c.Scan(context.Background(), "TRAP", issuer)
			if !tt.check(err) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestScanUnreachable(t *testing.T) {
	c := New("http://127.0.0.1:1", nil)
	if _, err := c.Scan(context.Background(), "TRAP", issuer); err == nil {
		t.Fatal("want an error")
	}
}

func TestMeta(t *testing.T) {
	c, _ := server(t, 200, nil, `{"schema_version":1,"route_version":"v1"}`)
	if _, err := c.Meta(context.Background()); err != nil {
		t.Fatal(err)
	}
	c, _ = server(t, 200, nil, `{"schema_version":2,"route_version":"v1"}`)
	if _, err := c.Meta(context.Background()); err == nil {
		t.Fatal("accepted schema 2")
	}
}

func TestSeverityRank(t *testing.T) {
	order := []Severity{Clear, Low, Medium, High, Critical, Unevaluated}
	for i := 1; i < len(order); i++ {
		if order[i-1].Rank() >= order[i].Rank() {
			t.Errorf("%s ranks at or above %s", order[i-1], order[i])
		}
	}
	if Severity("new_level").Rank() <= Critical.Rank() {
		t.Error("an unknown level ranks as permissive")
	}
}

// TestLiveMeta talks to a running assay serve when MANIVARD_TEST_ASSAY_URL is set.
func TestLiveMeta(t *testing.T) {
	u := os.Getenv("MANIVARD_TEST_ASSAY_URL")
	if u == "" {
		t.Skip("MANIVARD_TEST_ASSAY_URL not set")
	}
	if _, err := New(u, nil).Meta(context.Background()); err != nil {
		t.Fatal(err)
	}
}
