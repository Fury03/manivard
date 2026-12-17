package address

import (
	"math/rand"
	"strings"
	"testing"
)

// Vectors checked against Stellar CLI 30.0.1: `stellar strkey zero muxed_contract` and
// `stellar strkey decode <W...>`. The last one is the M1 testnet deposit contract.
func TestCLIVectors(t *testing.T) {
	cases := []struct {
		contract [32]byte
		id       uint64
		want     string
	}{
		{[32]byte{}, 0, "WAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAADCKU"},
		{[32]byte{0xab, 1, 2}, 12345, "WCVQCAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAABQHHYJU"},
	}
	for _, c := range cases {
		if got := EncodeMuxed(c.contract, c.id); got != c.want {
			t.Errorf("EncodeMuxed(%x, %d) = %s, want %s", c.contract[:3], c.id, got, c.want)
		}
	}
	got, err := Derive("CAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLRFNU", 1001)
	if want := "WAFZ5R2RLDRPTD6DOU6OTY64TUZYMJ7KNRJCQH2TKFQMFCVABYPLQAAAAAAAAAAD5HXP2"; err != nil || got != want {
		t.Errorf("Derive = %s, %v, want %s", got, err, want)
	}
}

func TestCRC16Check(t *testing.T) {
	// Standard CRC-16/XMODEM check value.
	if got := crc16([]byte("123456789")); got != 0x31c3 {
		t.Fatalf("crc16 = %#x", got)
	}
}

func TestRoundTripRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		var cid [32]byte
		rng.Read(cid[:])
		uid := rng.Uint64()
		w := EncodeMuxed(cid, uid)
		if w[0] != 'W' {
			t.Fatalf("prefix %q", w)
		}
		c, gotID, err := Parse(w)
		if err != nil || gotID != uid {
			t.Fatalf("parse %q: id %d err %v", w, gotID, err)
		}
		back, err := DecodeContract(c)
		if err != nil || back != cid {
			t.Fatalf("contract round trip failed for %q", c)
		}
		if c[0] != 'C' {
			t.Fatalf("contract prefix %q", c)
		}
		w2, err := Derive(c, uid)
		if err != nil || w2 != w {
			t.Fatalf("derive mismatch %q vs %q (%v)", w2, w, err)
		}
	}
}

func TestEdgeIDs(t *testing.T) {
	for _, uid := range []uint64{0, 1, 1<<63 - 1, 1 << 63, ^uint64(0)} {
		w := EncodeMuxed([32]byte{7}, uid)
		_, got, err := Parse(w)
		if err != nil || got != uid {
			t.Fatalf("id %d: got %d err %v", uid, got, err)
		}
	}
}

func TestRejectsBad(t *testing.T) {
	w := EncodeMuxed([32]byte{1}, 42)
	c, _, _ := Parse(w)
	flip := func(s string, i int) string {
		b := []byte(s)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}
	cases := map[string]string{
		"empty":                       "",
		"contract as W":               c,
		"bad checksum":                flip(w, 30),
		"truncated":                   w[:len(w)-1],
		"lowercase":                   strings.ToLower(w),
		"muxed account (CAP-27 M...)": "MA7QYNF7SOWQ3GLR2BGMZEHXAVIRZA4KVWLTJJFC7MGXUA74P7UJVAAAAAAAAAAAAAJLK",
		"plain account (G...)":        "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5",
	}
	for name, in := range cases {
		if _, _, err := Parse(in); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := Derive(w, 1); err == nil {
		t.Error("Derive accepted a W address as contract")
	}
}
