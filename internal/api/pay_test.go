package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/pay"
)

type fakePayer struct {
	got       pay.Request
	buildErr  error
	submitErr error
}

func (f *fakePayer) Build(_ context.Context, r pay.Request) (string, error) {
	f.got = r
	return "AAAAunsigned", f.buildErr
}

func (f *fakePayer) Submit(_ context.Context, env string) (pay.Transfer, error) {
	return pay.Transfer{Hash: strings.Repeat("ab", 32)}, f.submitErr
}

func post(t *testing.T, url, body string, want int) map[string]string {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("POST %s %s: %d %s, want %d", url, body, resp.StatusCode, b, want)
	}
	out := map[string]string{}
	_ = json.Unmarshal(b, &out)
	return out
}

func TestPayBuild(t *testing.T) {
	s, srv := newServer(t)
	f := &fakePayer{}
	s.Pay = f
	srv.Config.Handler = s.Handler()
	user, err := s.Store.NewUser(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := jsonUint(user)

	var cfg configResponse
	getJSON(t, srv.URL+"/api/config", http.StatusOK, &cfg)
	if !cfg.Wallet || cfg.Passphrase == "" {
		t.Errorf("config = %+v, want wallet on with a passphrase", cfg)
	}

	ok := `{"from":"GAS5Z4L5DFDU5C5ZOK7C4GPX5JFVIIDNGPXLDCTH7TPJOWY7HZYUFOH3","asset_contract":"CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC","user_id":` + id + `,"amount":"1.5"}`
	out := post(t, srv.URL+"/api/pay/build", ok, http.StatusOK)
	if out["xdr"] != "AAAAunsigned" || out["network_passphrase"] != s.Passphrase {
		t.Errorf("build = %v", out)
	}
	if f.got.Amount != 15_000_000 || f.got.User != user {
		t.Errorf("request passed on = %+v", f.got)
	}

	post(t, srv.URL+"/api/pay/build", strings.Replace(ok, `"1.5"`, `"-1"`, 1), http.StatusBadRequest)
	post(t, srv.URL+"/api/pay/build", strings.Replace(ok, id, `"999"`, 1), http.StatusNotFound)
	post(t, srv.URL+"/api/pay/build", strings.Replace(ok, id, `"x"`, 1), http.StatusBadRequest)
	post(t, srv.URL+"/api/pay/build", `{"from":"G","extra":1}`, http.StatusBadRequest)

	f.buildErr = &pay.Error{Msg: "the sending account has no trustline for this asset"}
	if e := post(t, srv.URL+"/api/pay/build", ok, http.StatusUnprocessableEntity); e["error"] != f.buildErr.Error() {
		t.Errorf("error = %q", e["error"])
	}
	f.buildErr = errors.New("rpc down: secret internals")
	if e := post(t, srv.URL+"/api/pay/build", ok, http.StatusInternalServerError); strings.Contains(e["error"], "internals") {
		t.Errorf("internal error leaked to the page: %q", e["error"])
	}
}

func TestPaySubmit(t *testing.T) {
	s, srv := newServer(t)
	f := &fakePayer{}
	s.Pay = f
	srv.Config.Handler = s.Handler()
	hash := strings.Repeat("ab", 32)

	out := post(t, srv.URL+"/api/pay/submit", `{"xdr":"AAAA"}`, http.StatusOK)
	if out["tx_hash"] != hash || out["tx_url"] != "https://stellar.expert/explorer/testnet/tx/"+hash {
		t.Errorf("submit = %v", out)
	}
	f.submitErr = &pay.Error{Msg: "the transaction failed on-chain"}
	if out := post(t, srv.URL+"/api/pay/submit", `{"xdr":"AAAA"}`, http.StatusUnprocessableEntity); out["tx_hash"] != hash {
		t.Errorf("a failed submit must still return its hash: %v", out)
	}
	f.submitErr = context.DeadlineExceeded
	post(t, srv.URL+"/api/pay/submit", `{"xdr":"AAAA"}`, http.StatusAccepted)
}

func TestPayOff(t *testing.T) {
	_, srv := newServer(t)
	var cfg configResponse
	getJSON(t, srv.URL+"/api/config", http.StatusOK, &cfg)
	if cfg.Wallet {
		t.Error("wallet on without a Payer")
	}
	resp, err := http.Post(srv.URL+"/api/pay/build", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("pay route served without a Payer")
	}
}

func jsonUint(u uint64) string { return `"` + strconv.FormatUint(u, 10) + `"` }

type fakeDemo struct {
	code string
	user uint64
	err  error
}

func (f *fakeDemo) Assets() []pay.DemoAsset {
	return []pay.DemoAsset{{Code: "TRAP", Issuer: "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K",
		SAC: "CBO5D7IDKYFHVV26Q7UNH7XGWUG47WOL2NNPI2HOZZ3Q6ZIKCW3XAUY5", Amount: 5_0000000}}
}

func (f *fakeDemo) Send(_ context.Context, code string, user uint64) (pay.Transfer, error) {
	f.code, f.user = code, user
	return pay.Transfer{Hash: strings.Repeat("cd", 32)}, f.err
}

func TestDemoSend(t *testing.T) {
	s, srv := newServer(t)
	f := &fakeDemo{}
	s.Demo = f
	srv.Config.Handler = s.Handler()
	user, err := s.Store.NewUser(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var cfg struct {
		Demo []struct {
			Code, Issuer, SAC, Display string
		} `json:"demo"`
	}
	getJSON(t, srv.URL+"/api/config", http.StatusOK, &cfg)
	if len(cfg.Demo) != 1 || cfg.Demo[0].Code != "TRAP" || cfg.Demo[0].Display != "5" || cfg.Demo[0].SAC == "" {
		t.Errorf("config demo = %+v", cfg.Demo)
	}

	out := post(t, srv.URL+"/api/demo/send", `{"user_id":`+jsonUint(user)+`,"code":"TRAP"}`, http.StatusOK)
	if out["tx_hash"] != strings.Repeat("cd", 32) || f.code != "TRAP" || f.user != user {
		t.Errorf("demo send = %v, got code %q user %d", out, f.code, f.user)
	}
	post(t, srv.URL+"/api/demo/send", `{"user_id":"999","code":"TRAP"}`, http.StatusNotFound)
	f.err = &pay.Error{Msg: "a demo send just ran; try again in 3 s"}
	if out := post(t, srv.URL+"/api/demo/send", `{"user_id":`+jsonUint(user)+`,"code":"TRAP"}`, http.StatusUnprocessableEntity); !strings.Contains(out["error"], "try again") {
		t.Errorf("error = %v", out)
	}
}

func TestDemoOff(t *testing.T) {
	_, srv := newServer(t)
	var cfg configResponse
	getJSON(t, srv.URL+"/api/config", http.StatusOK, &cfg)
	if cfg.Demo == nil || len(cfg.Demo) != 0 {
		t.Errorf("demo = %#v, want an empty list", cfg.Demo)
	}
	resp, err := http.Post(srv.URL+"/api/demo/send", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("demo route served without a Demoer")
	}
}
