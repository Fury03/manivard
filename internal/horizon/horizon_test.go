package horizon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

const trapIssuer = "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"

// The TRAP issuer's account as horizon-testnet.stellar.org returned it on Dec 16 2026,
// cut to the fields read here.
const trapAccount = `{"account_id": "` + trapIssuer + `", "flags": {"auth_required": false, "auth_revocable": true, "auth_immutable": false, "auth_clawback_enabled": true}}`

func serve(t *testing.T, status int, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/"+trapIssuer {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, srv.Client())
}

func TestFlags(t *testing.T) {
	f, err := serve(t, 200, trapAccount).Flags(context.Background(), trapIssuer)
	if err != nil {
		t.Fatal(err)
	}
	if !f.AuthRevocable || !f.AuthClawbackEnabled || f.AuthRequired || f.AuthImmutable {
		t.Fatalf("flags %+v", f)
	}
}

func TestFlagsErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := serve(t, 200, trapAccount).Flags(ctx, "GAAZI4TCR3TY5OJHCTJC2A4QSY6CJWJH5IAJTGKIN2ER7LBNVKOCCWN7"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
	for name, c := range map[string]*Client{
		"server error":    serve(t, 500, `{}`),
		"not json":        serve(t, 200, `<html>`),
		"no flags":        serve(t, 200, `{"account_id":"`+trapIssuer+`"}`),
		"another account": serve(t, 200, `{"account_id":"GOTHER","flags":{}}`),
		"unreachable":     New("http://127.0.0.1:1", nil),
	} {
		if _, err := c.Flags(ctx, trapIssuer); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestLiveTestnet reads the real TRAP issuer when MANIVARD_TEST_HORIZON_URL is set.
func TestLiveTestnet(t *testing.T) {
	u := os.Getenv("MANIVARD_TEST_HORIZON_URL")
	if u == "" {
		t.Skip("MANIVARD_TEST_HORIZON_URL not set")
	}
	f, err := New(u, nil).Flags(context.Background(), trapIssuer)
	if err != nil {
		t.Fatal(err)
	}
	if !f.AuthClawbackEnabled || !f.AuthRevocable {
		t.Fatalf("TRAP issuer flags on testnet: %+v", f)
	}
}
