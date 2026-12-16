// Package chainread reads what the deposit contract holds, straight from the network, so
// reconciliation can compare it with the journal. It simulates the asset contract's
// read-only balance call; nothing is signed or sent.
package chainread

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

// RPC is the part of the RPC client this package uses.
type RPC interface {
	GetLedgerEntries(ctx context.Context, keys []string) ([]rpc.LedgerEntry, error)
	SimulateTransaction(ctx context.Context, envelope string) (rpc.SimulateResult, error)
}

// Reader reads the balance the deposit contract holds of an asset.
type Reader struct {
	RPC        RPC
	Passphrase string
	// Contract is the deposit contract, C...
	Contract string
}

// Balance returns how much of the asset (its Stellar Asset Contract id, C...) the deposit
// contract holds, in the asset's smallest unit. source is any funded account; it only
// stands in as the simulated transaction's source.
func (r *Reader) Balance(ctx context.Context, assetContract, source string) (*big.Int, error) {
	seq, err := r.sequence(ctx, source)
	if err != nil {
		return nil, err
	}
	sac, err := contractAddress(assetContract)
	if err != nil {
		return nil, fmt.Errorf("asset contract %q: %w", assetContract, err)
	}
	holder, err := contractAddress(r.Contract)
	if err != nil {
		return nil, fmt.Errorf("deposit contract %q: %w", r.Contract, err)
	}
	op := &txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
		Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
		InvokeContract: &xdr.InvokeContractArgs{
			ContractAddress: sac, FunctionName: "balance",
			Args: xdr.ScVec{{Type: xdr.ScValTypeScvAddress, Address: &holder}},
		},
	}}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        &txnbuild.SimpleAccount{AccountID: source, Sequence: seq},
		IncrementSequenceNum: true,
		Operations:           []txnbuild.Operation{op},
		BaseFee:              txnbuild.MinBaseFee,
		Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(int64(time.Minute / time.Second))},
	})
	if err != nil {
		return nil, fmt.Errorf("build balance call: %w", err)
	}
	env, err := tx.Base64()
	if err != nil {
		return nil, fmt.Errorf("encode balance call: %w", err)
	}
	sim, err := r.RPC.SimulateTransaction(ctx, env)
	if err != nil {
		return nil, fmt.Errorf("simulate balance: %w", err)
	}
	if sim.Error != "" {
		return nil, fmt.Errorf("balance call rejected: %s", sim.Error)
	}
	if len(sim.Results) != 1 {
		return nil, errors.New("balance call returned no result")
	}
	var v xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(sim.Results[0].XDR, &v); err != nil {
		return nil, fmt.Errorf("decode balance: %w", err)
	}
	if v.Type != xdr.ScValTypeScvI128 || v.I128 == nil {
		return nil, errors.New("balance is not an i128")
	}
	n := new(big.Int).SetInt64(int64(v.I128.Hi))
	n.Lsh(n, 64).Add(n, new(big.Int).SetUint64(uint64(v.I128.Lo)))
	return n, nil
}

func (r *Reader) sequence(ctx context.Context, account string) (int64, error) {
	id, err := xdr.AddressToAccountId(account)
	if err != nil {
		return 0, fmt.Errorf("%q is not a Stellar account address", account)
	}
	key, err := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: id}}.MarshalBinaryBase64()
	if err != nil {
		return 0, fmt.Errorf("account key: %w", err)
	}
	entries, err := r.RPC.GetLedgerEntries(ctx, []string{key})
	if err != nil {
		return 0, fmt.Errorf("read account: %w", err)
	}
	if len(entries) == 0 {
		return 0, fmt.Errorf("account %s does not exist on this network", account)
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(entries[0].XDR, &data); err != nil || data.Account == nil {
		return 0, fmt.Errorf("decode account entry: %v", err)
	}
	return int64(data.Account.SeqNum), nil
}

func contractAddress(c string) (xdr.ScAddress, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, c)
	if err != nil {
		return xdr.ScAddress{}, err
	}
	var id xdr.ContractId
	copy(id[:], raw)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}, nil
}
