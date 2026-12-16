package asset

import (
	"errors"
	"testing"
)

const testnet = "Test SDF Network ; September 2015"

// SAC ids as `stellar contract id asset --network testnet` prints them.
func TestContractID(t *testing.T) {
	tests := []struct {
		asset string
		want  string
	}{
		{"native", "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"},
		{"USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5", "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA"},
		{"TRAP:GBG7MG3CKQ2E5SJTS5PCIF3DXCB2BKCJQS65CBUZOOYADYH6UTAF6K6K", "CBO5D7IDKYFHVV26Q7UNH7XGWUG47WOL2NNPI2HOZZ3Q6ZIKCW3XAUY5"},
	}
	for _, tt := range tests {
		a, err := Parse(tt.asset)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tt.asset, err)
		}
		if a.String() != tt.asset {
			t.Errorf("String() = %q, want %q", a.String(), tt.asset)
		}
		got, err := a.ContractID(testnet)
		if err != nil || got != tt.want {
			t.Errorf("ContractID(%s) = %q, %v; want %q", tt.asset, got, err, tt.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{
		"", "USDC", ":GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5", "USDC:", "USDC:notanaccount",
		"TOOLONGCODE13:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5",
		"USDC:CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA",
	} {
		if _, err := Parse(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q) = %v, want ErrInvalid", s, err)
		}
	}
}
