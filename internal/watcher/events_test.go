package watcher

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/rpc"
)

const testnet = "Test SDF Network ; September 2015"

// Real testnet values from the M1 and M2 runs (docs/m1-spike.md, README).
const (
	m1Contract = "CAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLRFNU"
	m2Contract = "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K"
	sender     = "GAS5Z4L5DFDU5C5ZOK7C4GPX5JFVIIDNGPXLDCTH7TPJOWY7HZYUFOH3"
	usdcIssuer = "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	usdcSAC    = "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA"
	xlmSAC     = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
)

var usdc = asset.Asset{Code: "USDC", Issuer: usdcIssuer}

// fixture loads a getEvents response captured from testnet.
func fixture(t *testing.T, contract string) []rpc.Event {
	t.Helper()
	raw, err := os.ReadFile("testdata/getevents-" + contract + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Result rpc.GetEventsResult `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	return env.Result.Events
}

// ---------------------------------------------------------------------------
// Builders for synthetic events, encoded the way the RPC encodes real ones.
// ---------------------------------------------------------------------------

func b64(t testing.TB, v xdr.ScVal) string {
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

func str(s string) xdr.ScVal {
	x := xdr.ScString(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &x}
}

func addr(t testing.TB, s string) xdr.ScVal {
	t.Helper()
	var a xdr.ScAddress
	switch s[0] {
	case 'G':
		id, err := xdr.AddressToAccountId(s)
		if err != nil {
			t.Fatal(err)
		}
		a = xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &id}
	case 'C':
		raw, err := strkey.Decode(strkey.VersionByteContract, s)
		if err != nil {
			t.Fatal(err)
		}
		var cid xdr.ContractId
		copy(cid[:], raw)
		a = xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}
	default:
		t.Fatalf("address %q", s)
	}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a}
}

func i128(n *big.Int) xdr.ScVal {
	// Two's complement split into hi and lo.
	mod := new(big.Int).Lsh(big.NewInt(1), 128)
	u := new(big.Int).Set(n)
	if u.Sign() < 0 {
		u.Add(u, mod)
	}
	lo := new(big.Int).And(u, new(big.Int).SetUint64(^uint64(0)))
	hi := new(big.Int).Rsh(u, 64)
	p := xdr.Int128Parts{Hi: xdr.Int64(int64(hi.Uint64())), Lo: xdr.Uint64(lo.Uint64())}
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &p}
}

func u64(n uint64) xdr.ScVal {
	x := xdr.Uint64(n)
	return xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &x}
}

func mapOf(kv ...any) xdr.ScVal {
	m := xdr.ScMap{}
	for i := 0; i < len(kv); i += 2 {
		m = append(m, xdr.ScMapEntry{Key: sym(kv[i].(string)), Val: kv[i+1].(xdr.ScVal)})
	}
	mp := &m
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &mp}
}

// event builds an rpc.Event in ledger l with index i.
func event(t testing.TB, l uint32, i uint32, tx, emitter string, topics []xdr.ScVal, value xdr.ScVal) rpc.Event {
	t.Helper()
	ev := rpc.Event{
		Type: "contract", Ledger: l, LedgerClosedAt: "2026-12-16T08:00:00Z", ContractID: emitter,
		ID: fmt.Sprintf("%019d-%010d", int64(l)<<32, i), TxHash: tx, Value: b64(t, value),
	}
	for _, tp := range topics {
		ev.Topic = append(ev.Topic, b64(t, tp))
	}
	return ev
}

// transfer builds a SAC transfer of a to user's W... address of contract.
func transfer(t testing.TB, l, i uint32, tx string, a asset.Asset, contract string, user uint64, amount int64) rpc.Event {
	t.Helper()
	sac, err := a.ContractID(testnet)
	if err != nil {
		t.Fatal(err)
	}
	return event(t, l, i, tx, sac,
		[]xdr.ScVal{sym("transfer"), addr(t, sender), addr(t, contract), str(a.String())},
		mapOf("amount", i128(big.NewInt(amount)), "to_muxed_id", u64(user)))
}
