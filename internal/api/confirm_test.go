package api

import (
	"context"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/chainread"
	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/umbra"
)

type fakeConfirmer struct {
	refunds []chainread.Refund
	sweeps  []chainread.Swept
	err     error
}

func (f fakeConfirmer) Refunds(context.Context, string) ([]chainread.Refund, error) {
	return f.refunds, f.err
}
func (f fakeConfirmer) Sweeps(context.Context, string) ([]chainread.Swept, error) {
	return f.sweeps, f.err
}

func TestConfirmAgainstChain(t *testing.T) {
	s, srv := newServer(t)
	if _, err := s.Store.NewUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Machine = &lifecycle.Machine{Store: s.Store, Umbra: fixed{umbra.Credit, []string{"x"}}, Log: s.Log}
	q := record(t, s, strings.Repeat("e", 64), 10001, "TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K", 50_000_000, umbra.Quarantine, "issuer can claw back")
	ref := DepositRef(q.TxHash, q.EventIndex)
	tx := strings.Repeat("ab", 32)
	url := srv.URL + "/v1/deposits/" + itoa(q.ID) + "/refund"
	body := refundRequest{Operator: "ada", RefundTx: tx}

	s.Chain = fakeConfirmer{err: chainread.ErrUnconfirmed}
	if code, _ := postRefund(t, url, body); code != http.StatusUnprocessableEntity {
		t.Errorf("an unconfirmed transaction: %d, want 422", code)
	}
	s.Chain = fakeConfirmer{refunds: []chainread.Refund{{Asset: q.AssetContract, To: q.From, Amount: big.NewInt(1), DepositRef: ref}}}
	if code, _ := postRefund(t, url, body); code != http.StatusUnprocessableEntity {
		t.Errorf("a refund of a different amount: %d, want 422", code)
	}
	s.Chain = fakeConfirmer{refunds: []chainread.Refund{{Asset: q.AssetContract, To: q.From, Amount: q.Amount, DepositRef: strings.Repeat("0", 64)}}}
	if code, _ := postRefund(t, url, body); code != http.StatusUnprocessableEntity {
		t.Errorf("a refund of a different deposit: %d, want 422", code)
	}
	s.Chain = fakeConfirmer{refunds: []chainread.Refund{{Asset: q.AssetContract, To: q.From, Amount: q.Amount, DepositRef: ref}}}
	if code, out := postRefund(t, url, body); code != http.StatusOK {
		t.Fatalf("a confirmed refund: %d %v", code, out)
	}

	// Sweeps: the event must be for the asset and the exact amount.
	record(t, s, strings.Repeat("1", 64), 10001, "native", 30_000_000, umbra.Credit, "allow list")
	sac, _ := asset.Native.ContractID(s.Passphrase)
	sweep := srv.URL + "/v1/treasury/sweeps"
	b := map[string]any{"operator": "ada", "asset": "native", "amount": "30000000", "sweep_tx": tx}
	s.Chain = fakeConfirmer{sweeps: []chainread.Swept{{Asset: sac, Amount: big.NewInt(29_000_000)}}}
	if code, _ := postRefund(t, sweep, b); code != http.StatusUnprocessableEntity {
		t.Errorf("a sweep of another amount: %d, want 422", code)
	}
	s.Chain = fakeConfirmer{sweeps: []chainread.Swept{{Asset: "CSOMETHINGELSE", Amount: big.NewInt(30_000_000)}}}
	if code, _ := postRefund(t, sweep, b); code != http.StatusUnprocessableEntity {
		t.Errorf("a sweep of another asset: %d, want 422", code)
	}
	s.Chain = fakeConfirmer{sweeps: []chainread.Swept{{Asset: sac, Amount: big.NewInt(30_000_000)}}}
	if code, out := postRefund(t, sweep, b); code != http.StatusCreated {
		t.Fatalf("a confirmed sweep: %d %v", code, out)
	}
}
