package watcher

import (
	"errors"
	"math/big"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/rpc"
)

func TestParseRealTestnetEvents(t *testing.T) {
	tests := []struct {
		contract string
		tx       string
		asset    string
		sac      string
		user     uint64
		amount   int64
		ledger   uint32
	}{
		// M1: 10 XLM to user 1001, 5 USDC to user 1002.
		{m1Contract, "7da106f736921e094994f1ca744f9cbd6f967aa784aae43b15305c840335aa20", "native", xlmSAC, 1001, 100000000, 6276191},
		{m1Contract, "164a29fb90c10103fb6df3ce60d8046be5ba54271d3c22a708560fe72a6a5075", usdc.String(), usdcSAC, 1002, 50000000, 6276198},
		// M2: 100 TRAP to user 2001, 2 USDC to user 2002.
		{m2Contract, "2fdc08d6f0dee203716b6f1e43ee080eea5df8f48f284b53dbe238e13f1c4047", "TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K", "CBO5D7IDKYFHVV26Q7UNH7XGWUG47WOL2NNPI2HOZZ3Q6ZIKCW3XAUY5", 2001, 1000000000, 6276584},
		{m2Contract, "3c1fc8a900103ded3c85471b445a3e11ca7e972ff03fd4db5b0bf0b498dc7863", usdc.String(), usdcSAC, 2002, 20000000, 0},
	}
	type found struct {
		contract string
		ev       rpc.Event
	}
	events := map[string]found{}
	for _, c := range []string{m1Contract, m2Contract} {
		for _, ev := range fixture(t, c) {
			events[ev.TxHash] = found{c, ev}
		}
	}
	for _, tt := range tests {
		got, ok := events[tt.tx]
		if !ok || got.contract != tt.contract {
			t.Fatalf("fixture has no event for tx %s", tt.tx)
		}
		p := Parser{Contract: tt.contract, Passphrase: testnet}
		d, a, err := p.Parse(got.ev)
		if err != nil {
			t.Fatalf("tx %s: %v", tt.tx[:8], err)
		}
		if d.Asset != tt.asset || a.String() != tt.asset || d.AssetContract != tt.sac {
			t.Errorf("tx %s: asset %s (%s), want %s (%s)", tt.tx[:8], d.Asset, d.AssetContract, tt.asset, tt.sac)
		}
		if d.UserID == nil || *d.UserID != tt.user {
			t.Errorf("tx %s: user %v, want %d", tt.tx[:8], d.UserID, tt.user)
		}
		if d.Amount.Cmp(big.NewInt(tt.amount)) != 0 {
			t.Errorf("tx %s: amount %s, want %d", tt.tx[:8], d.Amount, tt.amount)
		}
		if d.From != sender || d.Contract != tt.contract || d.TxHash != tt.tx || d.EventIndex != 0 {
			t.Errorf("tx %s: %+v", tt.tx[:8], d)
		}
		if tt.ledger != 0 && d.Ledger != tt.ledger {
			t.Errorf("tx %s: ledger %d, want %d", tt.tx[:8], d.Ledger, tt.ledger)
		}
	}
}

func TestParseSynthetic(t *testing.T) {
	p := Parser{Contract: m2Contract, Passphrase: testnet}
	fakeIssuer := "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"

	t.Run("mint to a W address", func(t *testing.T) {
		ev := event(t, 10, 0, "aa", usdcSAC,
			[]xdr.ScVal{sym("mint"), addr(t, m2Contract), str(usdc.String())},
			mapOf("amount", i128(big.NewInt(7)), "to_muxed_id", u64(42)))
		d, _, err := p.Parse(ev)
		if err != nil || *d.UserID != 42 || d.Amount.Int64() != 7 || d.From != usdcIssuer {
			t.Fatalf("%+v %v", d, err)
		}
	})

	t.Run("transfer to the plain contract address has no user", func(t *testing.T) {
		ev := event(t, 10, 0, "bb", xlmSAC,
			[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, m2Contract), str("native")},
			i128(big.NewInt(5)))
		d, _, err := p.Parse(ev)
		if err != nil || d.UserID != nil || d.Amount.Int64() != 5 {
			t.Fatalf("%+v %v", d, err)
		}
	})

	t.Run("non-u64 mux id leaves the user unknown", func(t *testing.T) {
		ev := event(t, 10, 0, "cc", xlmSAC,
			[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, m2Contract), str("native")},
			mapOf("amount", i128(big.NewInt(5)), "to_muxed_id", str("memo")))
		d, _, err := p.Parse(ev)
		if err != nil || d.UserID != nil {
			t.Fatalf("%+v %v", d, err)
		}
	})

	t.Run("large amount", func(t *testing.T) {
		huge := new(big.Int).Lsh(big.NewInt(1), 100)
		ev := event(t, 10, 0, "dd", xlmSAC,
			[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, m2Contract), str("native")},
			mapOf("amount", i128(huge), "to_muxed_id", u64(1)))
		d, _, err := p.Parse(ev)
		if err != nil || d.Amount.Cmp(huge) != 0 {
			t.Fatalf("%v %v", d.Amount, err)
		}
	})

	skips := map[string]struct {
		ev  func(t *testing.T) rpc.Event
		err error
	}{
		"a token posing as USDC": {func(t *testing.T) rpc.Event {
			// Emitted by the TRAP SAC, but names Circle's USDC.
			return event(t, 10, 0, "ee", "CBO5D7IDKYFHVV26Q7UNH7XGWUG47WOL2NNPI2HOZZ3Q6ZIKCW3XAUY5",
				[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, m2Contract), str(usdc.String())},
				mapOf("amount", i128(big.NewInt(5)), "to_muxed_id", u64(1)))
		}, ErrNotSAC},
		"look-alike USDC is real but not Circle's": {func(t *testing.T) rpc.Event {
			// Passes the SAC check: it is a real asset, just another issuer. Umbra decides.
			return transfer(t, 10, 0, "ff", asset.Asset{Code: "USDC", Issuer: fakeIssuer}, m2Contract, 1, 5)
		}, nil},
		"transfer out of the contract": {func(t *testing.T) rpc.Event {
			return event(t, 10, 0, "gg", xlmSAC,
				[]xdr.ScVal{sym("transfer"), addr(t, m2Contract), addr(t, sender), str("native")},
				i128(big.NewInt(5)))
		}, ErrSkip},
		"transfer to another contract": {func(t *testing.T) rpc.Event {
			return transfer(t, 10, 0, "hh", asset.Native, m1Contract, 1, 5)
		}, ErrSkip},
		"burn": {func(t *testing.T) rpc.Event {
			return event(t, 10, 0, "ii", xlmSAC, []xdr.ScVal{sym("burn"), addr(t, m2Contract), str("native")}, i128(big.NewInt(5)))
		}, ErrSkip},
		"failed call": {func(t *testing.T) rpc.Event {
			ev := transfer(t, 10, 0, "jj", asset.Native, m2Contract, 1, 5)
			f := false
			ev.InSuccessfulContractCall = &f
			return ev
		}, ErrSkip},
	}
	for name, tt := range skips {
		t.Run(name, func(t *testing.T) {
			_, _, err := p.Parse(tt.ev(t))
			if tt.err == nil && err != nil || tt.err != nil && !errors.Is(err, tt.err) {
				t.Fatalf("err %v, want %v", err, tt.err)
			}
		})
	}

	t.Run("negative amount is an error, not a skip", func(t *testing.T) {
		ev := event(t, 10, 0, "kk", xlmSAC,
			[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, m2Contract), str("native")},
			mapOf("amount", i128(big.NewInt(-1)), "to_muxed_id", u64(1)))
		if _, _, err := p.Parse(ev); err == nil || errors.Is(err, ErrSkip) {
			t.Fatalf("err %v", err)
		}
	})
}
