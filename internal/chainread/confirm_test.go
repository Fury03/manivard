package chainread

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

func b64(t *testing.T, v xdr.ScVal) string {
	t.Helper()
	s, err := xdr.MarshalBase64(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sym(s string) xdr.ScVal {
	x := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &x}
}

func contractVal(t *testing.T, c string) xdr.ScVal {
	t.Helper()
	a, err := contractAddress(c)
	if err != nil {
		t.Fatal(err)
	}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a}
}

func i128(n uint64) xdr.ScVal {
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Lo: xdr.Uint64(n)}}
}

func dataMap(amount uint64, ref []byte) xdr.ScVal {
	m := xdr.ScMap{{Key: sym("amount"), Val: i128(amount)}}
	if ref != nil {
		b := xdr.ScBytes(ref)
		m = append(m, xdr.ScMapEntry{Key: sym("deposit_ref"), Val: xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &b}})
	}
	p := &m
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &p}
}

type chainFake struct {
	status string
	ledger uint32
	events []rpc.Event
	err    error
}

func (f *chainFake) GetTransaction(context.Context, string) (rpc.TxResult, error) {
	return rpc.TxResult{Status: f.status, Ledger: f.ledger}, f.err
}
func (f *chainFake) GetEvents(context.Context, rpc.GetEventsRequest) (rpc.GetEventsResult, error) {
	return rpc.GetEventsResult{Events: f.events}, f.err
}

func TestConfirm(t *testing.T) {
	tx := "abcd"
	asset := xlmSAC
	treasury := strkey.MustEncode(strkey.VersionByteContract, make([]byte, 32)) // any address will do
	ref := make([]byte, 32)
	ref[0] = 0x7f
	ev := func(hash string, ledger uint32, name string, data xdr.ScVal) rpc.Event {
		return rpc.Event{Type: "contract", Ledger: ledger, TxHash: hash, ContractID: deposit,
			Topic: []string{b64(t, sym(name)), b64(t, contractVal(t, asset)), b64(t, contractVal(t, treasury))}, Value: b64(t, data)}
	}
	f := &chainFake{status: "SUCCESS", ledger: 100, events: []rpc.Event{
		ev("other", 100, "refunded", dataMap(1, ref)),
		ev(tx, 100, "refunded", dataMap(20_000_000, ref)),
		ev(tx, 100, "swept", dataMap(60_000_000, nil)),
		ev(tx, 101, "swept", dataMap(9, nil)), // a later ledger is never read
	}}
	c := &Confirmer{RPC: f, Contract: deposit}

	rs, err := c.Refunds(t.Context(), tx)
	if err != nil || len(rs) != 1 || rs[0].Amount.Int64() != 20_000_000 || rs[0].Asset != asset || rs[0].DepositRef != "7f"+strings.Repeat("00", 31) {
		t.Fatalf("refunds %+v, %v", rs, err)
	}
	ss, err := c.Sweeps(t.Context(), tx)
	if err != nil || len(ss) != 1 || ss[0].Amount.Int64() != 60_000_000 {
		t.Fatalf("sweeps %+v, %v", ss, err)
	}
	if rs, _ := c.Refunds(t.Context(), "unknown"); len(rs) != 0 {
		t.Errorf("a transaction with no refund event: %+v", rs)
	}
	for name, ff := range map[string]*chainFake{
		"failed":    {status: "FAILED"},
		"not found": {status: "NOT_FOUND"},
		"rpc error": {err: errors.New("boom")},
	} {
		if _, err := (&Confirmer{RPC: ff, Contract: deposit}).Refunds(t.Context(), tx); !errors.Is(err, ErrUnconfirmed) {
			t.Errorf("%s: %v, want ErrUnconfirmed", name, err)
		}
	}
}
