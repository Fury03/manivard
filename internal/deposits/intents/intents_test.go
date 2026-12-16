package intents

import (
	"errors"
	"math/big"
	"testing"
	"time"
)

const usdc = "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"

var (
	t0      = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	expires = t0.Add(time.Hour)
)

func intent(status Status, received int64) Intent {
	return Intent{ID: "pi_x", Asset: usdc, Amount: big.NewInt(100), Received: big.NewInt(received), Status: status, ExpiresAt: expires}
}

func pay(a string, n int64, at time.Time) Payment {
	return Payment{Asset: a, Amount: big.NewInt(n), At: at}
}

func TestIntentMatching(t *testing.T) {
	in := t0.Add(time.Minute)
	late := expires.Add(time.Second)
	tests := []struct {
		name     string
		intent   Intent
		pay      Payment
		match    Match
		status   Status
		received int64
		paid     bool
		expired  bool
	}{
		{"exact", intent(Open, 0), pay(usdc, 100, in), Exact, Paid, 100, true, false},
		{"under", intent(Open, 0), pay(usdc, 40, in), Under, PartiallyPaid, 40, false, false},
		{"second part completes it", intent(PartiallyPaid, 40), pay(usdc, 60, in), Exact, Paid, 100, true, false},
		{"second part goes over", intent(PartiallyPaid, 40), pay(usdc, 70, in), Over, Paid, 110, true, false},
		{"over", intent(Open, 0), pay(usdc, 150, in), Over, Paid, 150, true, false},
		{"paid again", intent(Paid, 100), pay(usdc, 5, in), Over, Paid, 105, false, false},
		{"wrong asset", intent(Open, 0), pay("native", 100, in), WrongAsset, Open, 0, false, false},
		{"late", intent(Open, 0), pay(usdc, 100, late), Late, Expired, 0, false, true},
		{"late after a part", intent(PartiallyPaid, 40), pay(usdc, 60, late), Late, Expired, 40, false, true},
		{"late to an expired intent", intent(Expired, 0), pay(usdc, 100, late), Late, Expired, 0, false, false},
		{"paid at the deadline exactly", intent(Open, 0), pay(usdc, 100, expires), Exact, Paid, 100, true, false},
		{"paid in time, processed after expiry", intent(Expired, 0), pay(usdc, 100, in), Exact, Paid, 100, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := tt.intent.Received.Int64()
			r := Pay(tt.intent, tt.pay)
			if r.Match != tt.match || r.Intent.Status != tt.status || r.Intent.Received.Int64() != tt.received ||
				r.Paid != tt.paid || r.Expired != tt.expired {
				t.Fatalf("got %s %s received %s paid=%v expired=%v", r.Match, r.Intent.Status, r.Intent.Received, r.Paid, r.Expired)
			}
			if tt.intent.Received.Int64() != before {
				t.Fatal("Pay changed its input")
			}
			if r.Paid && (r.Intent.PaidAt == nil || !r.Intent.PaidAt.Equal(tt.pay.At)) {
				t.Fatalf("paid_at %v, want the payment's ledger time", r.Intent.PaidAt)
			}
		})
	}
}

func TestExpire(t *testing.T) {
	for _, s := range []Status{Open, PartiallyPaid} {
		if _, ok := Expire(intent(s, 0), expires); ok {
			t.Errorf("%s expired at its deadline, not after it", s)
		}
		if got, ok := Expire(intent(s, 0), expires.Add(time.Second)); !ok || got.Status != Expired {
			t.Errorf("%s not expired after its deadline", s)
		}
	}
	for _, s := range []Status{Paid, Expired} {
		if _, ok := Expire(intent(s, 0), expires.Add(time.Hour)); ok {
			t.Errorf("%s changed by Expire", s)
		}
	}
}

func TestNew(t *testing.T) {
	future := t0.Add(2 * time.Hour)
	past := t0.Add(-time.Second)
	far := t0.Add(31 * 24 * time.Hour)
	in, err := New(Request{CustomerID: " shop-42 ", OrderID: "order-9", Asset: usdc, Amount: "12.5"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if in.CustomerID != "shop-42" || in.Amount.String() != "125000000" || in.Status != Open ||
		!in.ExpiresAt.Equal(t0.Add(DefaultTTL)) || len(in.ID) != 35 || in.Received.Sign() != 0 {
		t.Fatalf("%+v", in)
	}
	if in, err := New(Request{CustomerID: "c", Asset: "native", Amount: "1", ExpiresAt: &future}, t0); err != nil || !in.ExpiresAt.Equal(future) {
		t.Fatalf("explicit expiry: %+v %v", in, err)
	}
	for name, r := range map[string]Request{
		"no customer":     {Asset: usdc, Amount: "1"},
		"code alone":      {CustomerID: "c", Asset: "USDC", Amount: "1"},
		"zero":            {CustomerID: "c", Asset: usdc, Amount: "0"},
		"negative":        {CustomerID: "c", Asset: usdc, Amount: "-1"},
		"8 decimals":      {CustomerID: "c", Asset: usdc, Amount: "0.00000001"},
		"not a number":    {CustomerID: "c", Asset: usdc, Amount: "1e6"},
		"expired already": {CustomerID: "c", Asset: usdc, Amount: "1", ExpiresAt: &past},
		"too far":         {CustomerID: "c", Asset: usdc, Amount: "1", ExpiresAt: &far},
		"colon in id":     {CustomerID: "a:b", Asset: usdc, Amount: "1"},
	} {
		if _, err := New(r, t0); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !IsIntentMux(FirstMuxID) || IsIntentMux(FirstMuxID-1) {
		t.Error("intent range boundary")
	}
}
