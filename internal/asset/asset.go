// Package asset identifies Stellar assets by issuer and code, never by code alone, and
// derives each asset's Stellar Asset Contract (SAC) id.
package asset

import (
	"errors"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Asset is native XLM (Code and Issuer empty) or a credit asset.
type Asset struct {
	Code   string
	Issuer string
}

// Native is XLM.
var Native = Asset{}

// ErrInvalid is wrapped by every parse failure.
var ErrInvalid = errors.New("invalid asset")

// Parse reads the SEP-11 form a SAC puts in its events: "native" or "CODE:ISSUER".
func Parse(s string) (Asset, error) {
	if s == "native" {
		return Native, nil
	}
	code, issuer, ok := strings.Cut(s, ":")
	if !ok || code == "" || len(code) > 12 {
		return Asset{}, fmt.Errorf("%w: %q", ErrInvalid, s)
	}
	if _, err := strkey.Decode(strkey.VersionByteAccountID, issuer); err != nil {
		return Asset{}, fmt.Errorf("%w: issuer of %q: %v", ErrInvalid, s, err)
	}
	return Asset{Code: code, Issuer: issuer}, nil
}

// IsNative reports whether a is XLM.
func (a Asset) IsNative() bool { return a.Code == "" && a.Issuer == "" }

// String returns the SEP-11 form: "native" or "CODE:ISSUER".
func (a Asset) String() string {
	if a.IsNative() {
		return "native"
	}
	return a.Code + ":" + a.Issuer
}

// ContractID returns the C... id of the asset's SAC on the network with this passphrase.
func (a Asset) ContractID(passphrase string) (string, error) {
	var x xdr.Asset
	var err error
	if a.IsNative() {
		x, err = xdr.NewAsset(xdr.AssetTypeAssetTypeNative, nil)
	} else {
		x, err = xdr.NewCreditAsset(a.Code, a.Issuer)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s: %v", ErrInvalid, a, err)
	}
	id, err := x.ContractID(passphrase)
	if err != nil {
		return "", fmt.Errorf("contract id of %s: %w", a, err)
	}
	return strkey.Encode(strkey.VersionByteContract, id[:])
}
