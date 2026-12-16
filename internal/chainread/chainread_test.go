package chainread

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

const (
	deposit = "CA3B4YOOXXCZRSYJETFEAMDTZ2DZ5SYIR3V4MD3Q57JQQYYEEQSR5TPL"
	xlmSAC  = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
)

type fake struct {
	hi, lo  int64
	simErr  string
	noAcct  bool
	invoked string
}

func (f *fake) GetLedgerEntries(_ context.Context, keys []string) ([]rpc.LedgerEntry, error) {
	if f.noAcct {
		return nil, nil
	}
	var key xdr.LedgerKey
	if err := xdr.SafeUnmarshalBase64(keys[0], &key); err != nil {
		return nil, err
	}
	s, err := xdr.MarshalBase64(xdr.LedgerEntryData{Type: xdr.LedgerEntryTypeAccount,
		Account: &xdr.AccountEntry{AccountId: key.Account.AccountId, SeqNum: 7}})
	return []rpc.LedgerEntry{{Key: keys[0], XDR: s}}, err
}

func (f *fake) SimulateTransaction(_ context.Context, env string) (rpc.SimulateResult, error) {
	var e xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(env, &e); err != nil {
		return rpc.SimulateResult{}, err
	}
	f.invoked = string(e.Operations()[0].Body.InvokeHostFunctionOp.HostFunction.InvokeContract.FunctionName)
	if f.simErr != "" {
		return rpc.SimulateResult{Error: f.simErr}, nil
	}
	v := xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: xdr.Int64(f.hi), Lo: xdr.Uint64(f.lo)}}
	s, err := xdr.MarshalBase64(v)
	var out rpc.SimulateResult
	out.Results = append(out.Results, struct {
		Auth []string `json:"auth"`
		XDR  string   `json:"xdr"`
	}{XDR: s})
	return out, err
}

func TestBalance(t *testing.T) {
	src := keypair.MustRandom().Address()
	f := &fake{lo: 60_000_000}
	r := &Reader{RPC: f, Passphrase: "Test SDF Network ; September 2015", Contract: deposit}
	got, err := r.Balance(t.Context(), xlmSAC, src)
	if err != nil || got.Int64() != 60_000_000 || f.invoked != "balance" {
		t.Fatalf("balance %v, %v (called %q), want 60000000 by balance", got, err, f.invoked)
	}
	f.hi, f.lo = 1, 5
	want := new(big.Int).Lsh(big.NewInt(1), 64)
	want.Add(want, big.NewInt(5))
	if got, _ := r.Balance(t.Context(), xlmSAC, src); got.Cmp(want) != 0 {
		t.Errorf("a balance above 2^64 is %v, want %v", got, want)
	}
	f.simErr = "HostError: Error(Contract, #1)"
	if _, err := r.Balance(t.Context(), xlmSAC, src); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Errorf("a rejected call: %v", err)
	}
	f.noAcct = true
	if _, err := r.Balance(t.Context(), xlmSAC, src); err == nil {
		t.Error("a missing source account must be an error")
	}
	if _, err := r.Balance(t.Context(), "nope", src); err == nil {
		t.Error("a bad asset contract must be an error")
	}
}
