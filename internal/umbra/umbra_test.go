package umbra

import (
	"context"
	"math/big"
	"testing"

	"github.com/Fury03/manivard/internal/asset"
)

func TestAllowList(t *testing.T) {
	usdc := asset.Asset{Code: "USDC", Issuer: "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"}
	fake := asset.Asset{Code: "USDC", Issuer: "GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K"}
	l := NewAllowList(asset.Native, usdc)
	user := uint64(7)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name string
		ctx  context.Context
		in   Input
		want Kind
	}{
		{"allowed asset", context.Background(), Input{usdc, big.NewInt(5), &user}, Credit},
		{"native", context.Background(), Input{asset.Native, big.NewInt(1), &user}, Credit},
		{"same code, other issuer", context.Background(), Input{fake, big.NewInt(5), &user}, Hold},
		{"no user id", context.Background(), Input{usdc, big.NewInt(5), nil}, Hold},
		{"zero amount", context.Background(), Input{usdc, big.NewInt(0), &user}, Hold},
		{"nil amount", context.Background(), Input{usdc, nil, &user}, Hold},
		{"cancelled context", cancelled, Input{usdc, big.NewInt(5), &user}, Hold},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := l.Decide(tt.ctx, tt.in)
			if v.Kind != tt.want {
				t.Fatalf("got %s, want %s (%v)", v.Kind, tt.want, v.Reasons)
			}
			if len(v.Reasons) == 0 {
				t.Fatal("verdict without reasons")
			}
		})
	}
}
