// Package pay builds the transaction a browser wallet signs to pay a W... deposit address,
// and relays the signed transaction to the network. The server builds and simulates the
// SAC transfer, so the page needs no Stellar SDK; the wallet only signs.
//
// Submit relays only what Check accepts: one SAC transfer, from an allowed asset, to a
// muxed address of this deposit contract, so the endpoint cannot be used to relay
// arbitrary transactions.
package pay

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

// RPC is the part of the RPC client pay needs.
type RPC interface {
	GetLedgerEntries(ctx context.Context, keys []string) ([]rpc.LedgerEntry, error)
	SimulateTransaction(ctx context.Context, envelope string) (rpc.SimulateResult, error)
	SendTransaction(ctx context.Context, envelope string) (rpc.SendResult, error)
	GetTransaction(ctx context.Context, hash string) (rpc.TxResult, error)
}

// Error is a problem with the request or the sender's account that the person can fix,
// such as a missing trustline or too small a balance. Its message is safe to show.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func userErr(format string, a ...any) error { return &Error{Msg: fmt.Sprintf(format, a...)} }

// Payments builds and relays deposits to one deposit contract.
type Payments struct {
	RPC        RPC
	Passphrase string
	Contract   string          // the deposit contract, C...
	Assets     map[string]bool // SAC contract ids a wallet may send, C...
	// BaseFee is the inclusion fee in stroops; 0 means 100.
	BaseFee int64
	// Timeout is how long a built transaction stays valid; 0 means 5 minutes.
	Timeout time.Duration
	// Poll is the wait between getTransaction calls; 0 means 1 s.
	Poll time.Duration
}

// Request is one deposit to build.
type Request struct {
	From   string // the wallet's account, G...
	Asset  string // the asset's SAC contract id, C...
	User   uint64 // the account number on the exchange
	Amount int64  // in stroops
}

// Transfer is what Check found in an envelope.
type Transfer struct {
	From   string
	Asset  string
	User   uint64
	Amount int64
	Hash   string
}

// Build returns an unsigned, simulated transaction envelope (base64 XDR) that transfers
// r.Amount of r.Asset from r.From to the user's W... address.
func (p *Payments) Build(ctx context.Context, r Request) (string, error) {
	if !p.Assets[r.Asset] {
		return "", userErr("asset contract %s is not one a wallet can send here", r.Asset)
	}
	return p.build(ctx, r)
}

// build is Build without the asset check; Demo uses it for assets Umbra should refuse.
func (p *Payments) build(ctx context.Context, r Request) (string, error) {
	if !strkey.IsValidEd25519PublicKey(r.From) {
		return "", userErr("%q is not a Stellar account address (G...)", r.From)
	}
	if r.User == 0 {
		return "", userErr("no account number")
	}
	if r.Amount <= 0 {
		return "", userErr("the amount must be more than zero")
	}
	seq, err := p.sequence(ctx, r.From)
	if err != nil {
		return "", err
	}
	op, err := p.transferOp(r)
	if err != nil {
		return "", err
	}
	unsigned, err := p.envelope(r.From, seq, op, p.baseFee())
	if err != nil {
		return "", err
	}
	sim, err := p.RPC.SimulateTransaction(ctx, unsigned)
	if err != nil {
		return "", fmt.Errorf("simulate: %w", err)
	}
	if sim.Error != "" {
		return "", simulationError(sim.Error)
	}
	if len(sim.Results) != 1 {
		return "", fmt.Errorf("simulate: %d results, want 1", len(sim.Results))
	}
	var data xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.TransactionData, &data); err != nil {
		return "", fmt.Errorf("simulate: transaction data: %w", err)
	}
	for _, a := range sim.Results[0].Auth {
		var entry xdr.SorobanAuthorizationEntry
		if err := xdr.SafeUnmarshalBase64(a, &entry); err != nil {
			return "", fmt.Errorf("simulate: auth entry: %w", err)
		}
		op.Auth = append(op.Auth, entry)
	}
	op.Ext = xdr.TransactionExt{V: 1, SorobanData: &data}
	// txnbuild adds the resource fee in the attached Soroban data to BaseFee, so the
	// transaction fee is the inclusion fee plus the resources simulation asked for.
	return p.envelope(r.From, seq, op, p.baseFee())
}

// Check decodes a signed envelope and accepts it only if it is a single SAC transfer of
// an allowed asset to a muxed address of this deposit contract, with a signature.
func (p *Payments) Check(envelope string) (Transfer, error) {
	gtx, err := txnbuild.TransactionFromXDR(strings.TrimSpace(envelope))
	if err != nil {
		return Transfer{}, userErr("not a transaction envelope")
	}
	tx, ok := gtx.Transaction()
	if !ok {
		return Transfer{}, userErr("fee-bump transactions are not accepted")
	}
	if len(tx.Signatures()) == 0 {
		return Transfer{}, userErr("the transaction is not signed")
	}
	ops := tx.Operations()
	if len(ops) != 1 {
		return Transfer{}, userErr("want one operation, got %d", len(ops))
	}
	op, ok := ops[0].(*txnbuild.InvokeHostFunction)
	if !ok || op.HostFunction.Type != xdr.HostFunctionTypeHostFunctionTypeInvokeContract {
		return Transfer{}, userErr("the operation is not a contract call")
	}
	call := op.HostFunction.InvokeContract
	asset, err := contractStrkey(call.ContractAddress)
	if err != nil || !p.Assets[asset] {
		return Transfer{}, userErr("the contract called is not an asset a wallet can send here")
	}
	if call.FunctionName != "transfer" || len(call.Args) != 3 {
		return Transfer{}, userErr("the call is not transfer(from, to, amount)")
	}
	from, err := accountStrkey(call.Args[0])
	if err != nil {
		return Transfer{}, userErr("transfer: from: %v", err)
	}
	user, err := p.muxedUser(call.Args[1])
	if err != nil {
		return Transfer{}, userErr("transfer: to: %v", err)
	}
	amount, err := i128(call.Args[2])
	if err != nil || amount <= 0 {
		return Transfer{}, userErr("transfer: amount must be a positive i128")
	}
	hash, err := tx.HashHex(p.Passphrase)
	if err != nil {
		return Transfer{}, fmt.Errorf("hash: %w", err)
	}
	return Transfer{From: from, Asset: asset, User: user, Amount: amount, Hash: hash}, nil
}

// Submit checks a signed envelope, sends it, and waits for its result until ctx ends.
// It returns the transaction hash, also when the wait ends without a result.
func (p *Payments) Submit(ctx context.Context, envelope string) (Transfer, error) {
	t, err := p.Check(envelope)
	if err != nil {
		return Transfer{}, err
	}
	return t, p.send(ctx, strings.TrimSpace(envelope), t.Hash)
}

// send sends a signed envelope and waits for its result until ctx ends.
func (p *Payments) send(ctx context.Context, envelope, hash string) error {
	sent, err := p.RPC.SendTransaction(ctx, envelope)
	if err != nil {
		return fmt.Errorf("send: %w", err)
	}
	switch sent.Status {
	case "PENDING", "DUPLICATE":
	case "TRY_AGAIN_LATER":
		return userErr("the network is busy; send it again in a few seconds")
	default:
		return userErr("the network refused the transaction (%s %s)", sent.Status, sent.ErrorResultXDR)
	}
	poll := p.Poll
	if poll <= 0 {
		poll = time.Second
	}
	for {
		res, err := p.RPC.GetTransaction(ctx, hash)
		if err == nil {
			switch res.Status {
			case "SUCCESS":
				return nil
			case "FAILED":
				return userErr("the transaction failed on-chain (result %s)", res.ResultXDR)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w", hash, ctx.Err())
		case <-time.After(poll):
		}
	}
}

// ParseAmount turns a decimal amount such as "1.5" into stroops (7 decimals).
func ParseAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "eE/") {
		return 0, userErr("%q is not an amount", s)
	}
	r.Mul(r, big.NewRat(10_000_000, 1))
	if !r.IsInt() {
		return 0, userErr("%q has more than 7 decimal places", s)
	}
	n := r.Num()
	if n.Sign() <= 0 || !n.IsInt64() {
		return 0, userErr("%q is not a positive amount", s)
	}
	return n.Int64(), nil
}

func (p *Payments) baseFee() int64 {
	if p.BaseFee > 0 {
		return p.BaseFee
	}
	return txnbuild.MinBaseFee
}

func (p *Payments) sequence(ctx context.Context, account string) (int64, error) {
	id, err := xdr.AddressToAccountId(account)
	if err != nil {
		return 0, userErr("%q is not a Stellar account address", account)
	}
	key, err := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: id}}.MarshalBinaryBase64()
	if err != nil {
		return 0, fmt.Errorf("account key: %w", err)
	}
	entries, err := p.RPC.GetLedgerEntries(ctx, []string{key})
	if err != nil {
		return 0, fmt.Errorf("read account: %w", err)
	}
	if len(entries) == 0 {
		return 0, userErr("account %s does not exist on this network; fund it first", account)
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(entries[0].XDR, &data); err != nil || data.Account == nil {
		return 0, fmt.Errorf("read account: decode entry: %v", err)
	}
	return int64(data.Account.SeqNum), nil
}

func (p *Payments) transferOp(r Request) (*txnbuild.InvokeHostFunction, error) {
	sac, err := contractAddress(r.Asset)
	if err != nil {
		return nil, userErr("asset contract: %v", err)
	}
	from, err := xdr.AddressToAccountId(r.From)
	if err != nil {
		return nil, userErr("from: %v", err)
	}
	cid, err := strkey.Decode(strkey.VersionByteContract, p.Contract)
	if err != nil {
		return nil, fmt.Errorf("deposit contract: %w", err)
	}
	var id xdr.ContractId
	copy(id[:], cid)
	to := xdr.ScAddress{
		Type:          xdr.ScAddressTypeScAddressTypeMuxedContract,
		MuxedContract: &xdr.MuxedContract{Id: xdr.Uint64(r.User), ContractId: id},
	}
	fromAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &from}
	amount := xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(uint64(r.Amount))}
	return &txnbuild.InvokeHostFunction{
		HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: sac,
				FunctionName:    "transfer",
				Args: xdr.ScVec{
					{Type: xdr.ScValTypeScvAddress, Address: &fromAddr},
					{Type: xdr.ScValTypeScvAddress, Address: &to},
					{Type: xdr.ScValTypeScvI128, I128: &amount},
				},
			},
		},
	}, nil
}

func (p *Payments) envelope(source string, seq int64, op *txnbuild.InvokeHostFunction, fee int64) (string, error) {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        &txnbuild.SimpleAccount{AccountID: source, Sequence: seq},
		IncrementSequenceNum: true,
		Operations:           []txnbuild.Operation{op},
		BaseFee:              fee,
		Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(int64(timeout / time.Second))},
	})
	if err != nil {
		return "", fmt.Errorf("build transaction: %w", err)
	}
	return tx.Base64()
}

func (p *Payments) muxedUser(v xdr.ScVal) (uint64, error) {
	if v.Type != xdr.ScValTypeScvAddress || v.Address == nil ||
		v.Address.Type != xdr.ScAddressTypeScAddressTypeMuxedContract || v.Address.MuxedContract == nil {
		return 0, errors.New("not a W... deposit address")
	}
	m := v.Address.MuxedContract
	c, err := strkey.Encode(strkey.VersionByteContract, m.ContractId[:])
	if err != nil || c != p.Contract {
		return 0, errors.New("not an address of this deposit contract")
	}
	if m.Id == 0 {
		return 0, errors.New("no account number")
	}
	return uint64(m.Id), nil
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

func contractStrkey(a xdr.ScAddress) (string, error) {
	if a.Type != xdr.ScAddressTypeScAddressTypeContract || a.ContractId == nil {
		return "", errors.New("not a contract")
	}
	return strkey.Encode(strkey.VersionByteContract, a.ContractId[:])
}

func accountStrkey(v xdr.ScVal) (string, error) {
	if v.Type != xdr.ScValTypeScvAddress || v.Address == nil ||
		v.Address.Type != xdr.ScAddressTypeScAddressTypeAccount || v.Address.AccountId == nil {
		return "", errors.New("not an account address")
	}
	return v.Address.AccountId.GetAddress()
}

func i128(v xdr.ScVal) (int64, error) {
	if v.Type != xdr.ScValTypeScvI128 || v.I128 == nil {
		return 0, errors.New("not an i128")
	}
	if v.I128.Hi != 0 || uint64(v.I128.Lo) > 1<<63-1 {
		return 0, errors.New("out of range")
	}
	return int64(v.I128.Lo), nil
}

// SAC contract error codes (soroban-env-host's ContractError for the Stellar Asset Contract).
var sacErrors = map[string]string{
	"#6":  "the sending account does not exist on this network",
	"#10": "the sending account does not hold enough of this asset",
	"#11": "the issuer has frozen this asset for the sending account",
	"#13": "the sending account has no trustline for this asset",
}

// simulationError turns the RPC's diagnostic text into a short message a person can act on.
func simulationError(msg string) error {
	if _, rest, ok := strings.Cut(msg, "Error(Contract, "); ok {
		code, _, _ := strings.Cut(rest, ")")
		if m, ok := sacErrors[code]; ok {
			return userErr("%s", m)
		}
	}
	first, _, _ := strings.Cut(msg, "\n")
	if len(first) > 300 {
		first = first[:300] + "…"
	}
	return userErr("the network would reject this transfer: %s", first)
}
