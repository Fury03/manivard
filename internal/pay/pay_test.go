package pay

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Fury03/manivard/internal/rpc"
)

const (
	passphrase = "Test SDF Network ; September 2015"
	deposit    = "CCE6LZMXMMNH3KEAWDDDGFVFH6W54C3PV4C3RKU7NIP4QEB2VQ2CO77K"
	xlmSAC     = "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"
	usdcSAC    = "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA"
	trapSAC    = "CBO5D7IDKYFHVV26Q7UNH7XGWUG47WOL2NNPI2HOZZ3Q6ZIKCW3XAUY5"
)

type fakeRPC struct {
	seq         int64
	noAccount   bool
	simErr      string
	resourceFee string
	sendStatus  string
	txStatuses  []string // returned in order; the last one repeats
	sent        []string
}

func (f *fakeRPC) GetLedgerEntries(_ context.Context, keys []string) ([]rpc.LedgerEntry, error) {
	if f.noAccount {
		return nil, nil
	}
	var key xdr.LedgerKey
	if err := xdr.SafeUnmarshalBase64(keys[0], &key); err != nil {
		return nil, err
	}
	data := xdr.LedgerEntryData{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.AccountEntry{
		AccountId: key.Account.AccountId, Balance: 100_0000000, SeqNum: xdr.SequenceNumber(f.seq),
	}}
	s, err := xdr.MarshalBase64(data)
	return []rpc.LedgerEntry{{Key: keys[0], XDR: s}}, err
}

func (f *fakeRPC) SimulateTransaction(_ context.Context, env string) (rpc.SimulateResult, error) {
	if f.simErr != "" {
		return rpc.SimulateResult{Error: f.simErr}, nil
	}
	data, err := xdr.MarshalBase64(xdr.SorobanTransactionData{ResourceFee: 1234})
	if err != nil {
		return rpc.SimulateResult{}, err
	}
	fee := f.resourceFee
	if fee == "" {
		fee = "1234"
	}
	out := rpc.SimulateResult{TransactionData: data, MinResourceFee: fee}
	out.Results = append(out.Results, struct {
		Auth []string `json:"auth"`
		XDR  string   `json:"xdr"`
	}{})
	return out, nil
}

func (f *fakeRPC) SendTransaction(_ context.Context, env string) (rpc.SendResult, error) {
	f.sent = append(f.sent, env)
	status := f.sendStatus
	if status == "" {
		status = "PENDING"
	}
	return rpc.SendResult{Status: status}, nil
}

func (f *fakeRPC) GetTransaction(context.Context, string) (rpc.TxResult, error) {
	if len(f.txStatuses) == 0 {
		return rpc.TxResult{Status: "SUCCESS"}, nil
	}
	s := f.txStatuses[0]
	if len(f.txStatuses) > 1 {
		f.txStatuses = f.txStatuses[1:]
	}
	return rpc.TxResult{Status: s}, nil
}

func newPayments(f *fakeRPC) *Payments {
	return &Payments{
		RPC: f, Passphrase: passphrase, Contract: deposit,
		Assets: map[string]bool{xlmSAC: true, usdcSAC: true},
		Poll:   time.Millisecond,
	}
}

func sign(t *testing.T, env string, kp *keypair.Full) string {
	t.Helper()
	gtx, err := txnbuild.TransactionFromXDR(env)
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := gtx.Transaction()
	tx, err = tx.Sign(passphrase, kp)
	if err != nil {
		t.Fatal(err)
	}
	s, err := tx.Base64()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBuild(t *testing.T) {
	kp := keypair.MustRandom()
	f := &fakeRPC{seq: 41}
	p := newPayments(f)
	env, err := p.Build(context.Background(), Request{From: kp.Address(), Asset: xlmSAC, User: 10002, Amount: 5_0000000})
	if err != nil {
		t.Fatal(err)
	}
	gtx, err := txnbuild.TransactionFromXDR(env)
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := gtx.Transaction()
	if got := tx.SequenceNumber(); got != 42 {
		t.Errorf("sequence %d, want 42", got)
	}
	if got := tx.BaseFee(); got != 100+1234 {
		t.Errorf("fee %d, want 1334 (inclusion 100 + resource 1234 from the Soroban data)", got)
	}
	if tb := tx.Timebounds(); tb.MaxTime == 0 {
		t.Error("no time bound")
	}
	op := tx.Operations()[0].(*txnbuild.InvokeHostFunction)
	if op.Ext.V != 1 || op.Ext.SorobanData == nil || op.Ext.SorobanData.ResourceFee != 1234 {
		t.Errorf("soroban data not attached: %+v", op.Ext)
	}
	to := op.HostFunction.InvokeContract.Args[1].Address
	if to.Type != xdr.ScAddressTypeScAddressTypeMuxedContract || uint64(to.MuxedContract.Id) != 10002 {
		t.Errorf("to = %+v, want muxed contract id 10002", to)
	}
	// The unsigned envelope must not pass Check, and the signed one must.
	if _, err := p.Check(env); err == nil {
		t.Error("Check accepted an unsigned transaction")
	}
	got, err := p.Check(sign(t, env, kp))
	if err != nil {
		t.Fatal(err)
	}
	want := Transfer{From: kp.Address(), Asset: xlmSAC, User: 10002, Amount: 5_0000000, Hash: got.Hash}
	if got != want || len(got.Hash) != 64 {
		t.Errorf("Check = %+v, want %+v", got, want)
	}
}

func TestBuildErrors(t *testing.T) {
	kp := keypair.MustRandom()
	ok := Request{From: kp.Address(), Asset: xlmSAC, User: 7, Amount: 1}
	tests := []struct {
		name string
		f    fakeRPC
		edit func(*Request)
		want string
	}{
		{"not an account", fakeRPC{}, func(r *Request) { r.From = "GABC" }, "not a Stellar account"},
		{"asset not allowed", fakeRPC{}, func(r *Request) { r.Asset = trapSAC }, "not one a wallet can send"},
		{"no user", fakeRPC{}, func(r *Request) { r.User = 0 }, "no account number"},
		{"zero amount", fakeRPC{}, func(r *Request) { r.Amount = 0 }, "more than zero"},
		{"account missing", fakeRPC{noAccount: true}, nil, "does not exist"},
		{"no trustline", fakeRPC{simErr: "HostError: Error(Contract, #13)\nEvent log..."}, nil, "no trustline"},
		{"balance", fakeRPC{simErr: "HostError: Error(Contract, #10)"}, nil, "does not hold enough"},
		{"other", fakeRPC{simErr: "HostError: Error(Budget, ExceededLimit)\nmore"}, nil, "Error(Budget, ExceededLimit)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ok
			if tt.edit != nil {
				tt.edit(&r)
			}
			f := tt.f
			_, err := newPayments(&f).Build(context.Background(), r)
			var ue *Error
			if !errors.As(err, &ue) || !strings.Contains(ue.Msg, tt.want) {
				t.Fatalf("err = %v, want a pay.Error containing %q", err, tt.want)
			}
		})
	}
}

// buildOther builds a transfer the way an attacker might, to check what Check refuses.
func buildOther(t *testing.T, kp *keypair.Full, sac string, fn string, to xdr.ScAddress, ops int) string {
	t.Helper()
	sacAddr, err := contractAddress(sac)
	if err != nil {
		t.Fatal(err)
	}
	from, _ := xdr.AddressToAccountId(kp.Address())
	fromAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &from}
	amt := xdr.Int128Parts{Lo: 1}
	var list []txnbuild.Operation
	for i := 0; i < ops; i++ {
		list = append(list, &txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{ContractAddress: sacAddr, FunctionName: xdr.ScSymbol(fn), Args: xdr.ScVec{
				{Type: xdr.ScValTypeScvAddress, Address: &fromAddr},
				{Type: xdr.ScValTypeScvAddress, Address: &to},
				{Type: xdr.ScValTypeScvI128, I128: &amt},
			}},
		}})
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &txnbuild.SimpleAccount{AccountID: kp.Address(), Sequence: 1},
		Operations:    list, BaseFee: 100,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(60)},
	})
	if err != nil {
		t.Fatal(err)
	}
	tx, err = tx.Sign(passphrase, kp)
	if err != nil {
		t.Fatal(err)
	}
	s, err := tx.Base64()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func muxed(t *testing.T, contract string, id uint64) xdr.ScAddress {
	t.Helper()
	raw, err := strkey.Decode(strkey.VersionByteContract, contract)
	if err != nil {
		t.Fatal(err)
	}
	var cid xdr.ContractId
	copy(cid[:], raw)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeMuxedContract, MuxedContract: &xdr.MuxedContract{Id: xdr.Uint64(id), ContractId: cid}}
}

func TestCheckRefuses(t *testing.T) {
	kp := keypair.MustRandom()
	other, _ := xdr.AddressToAccountId(keypair.MustRandom().Address())
	p := newPayments(&fakeRPC{})
	tests := []struct {
		name, env, want string
	}{
		{"garbage", "AAAA", "not a transaction"},
		{"asset not allowed", buildOther(t, kp, trapSAC, "transfer", muxed(t, deposit, 1), 1), "not an asset"},
		{"other function", buildOther(t, kp, xlmSAC, "approve", muxed(t, deposit, 1), 1), "transfer(from, to, amount)"},
		{"to a plain account", buildOther(t, kp, xlmSAC, "transfer", xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &other}, 1), "not a W..."},
		{"another contract's W", buildOther(t, kp, xlmSAC, "transfer", muxed(t, usdcSAC, 1), 1), "not an address of this deposit contract"},
		{"user zero", buildOther(t, kp, xlmSAC, "transfer", muxed(t, deposit, 0), 1), "no account number"},
		{"two operations", buildOther(t, kp, xlmSAC, "transfer", muxed(t, deposit, 1), 2), "want one operation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := p.Check(tt.env)
			var ue *Error
			if !errors.As(err, &ue) || !strings.Contains(ue.Msg, tt.want) {
				t.Fatalf("err = %v, want a pay.Error containing %q", err, tt.want)
			}
		})
	}
}

func TestSubmit(t *testing.T) {
	kp := keypair.MustRandom()
	tests := []struct {
		name    string
		f       fakeRPC
		timeout time.Duration
		wantErr string // "" for success
		wantCtx bool
	}{
		{"succeeds after not found", fakeRPC{txStatuses: []string{"NOT_FOUND", "NOT_FOUND", "SUCCESS"}}, time.Second, "", false},
		{"duplicate then success", fakeRPC{sendStatus: "DUPLICATE"}, time.Second, "", false},
		{"failed on-chain", fakeRPC{txStatuses: []string{"FAILED"}}, time.Second, "failed on-chain", false},
		{"busy", fakeRPC{sendStatus: "TRY_AGAIN_LATER"}, time.Second, "busy", false},
		{"refused", fakeRPC{sendStatus: "ERROR"}, time.Second, "refused", false},
		{"never lands", fakeRPC{txStatuses: []string{"NOT_FOUND"}}, 20 * time.Millisecond, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.f
			f.seq = 1
			p := newPayments(&f)
			env, err := p.Build(context.Background(), Request{From: kp.Address(), Asset: usdcSAC, User: 3, Amount: 10})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()
			got, err := p.Submit(ctx, "\n"+sign(t, env, kp)+"\n")
			if len(got.Hash) != 64 {
				t.Errorf("no hash returned: %+v", got)
			}
			switch {
			case tt.wantCtx:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want deadline exceeded", err)
				}
			case tt.wantErr == "":
				if err != nil {
					t.Fatal(err)
				}
			default:
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
			}
			if len(f.sent) != 1 || strings.TrimSpace(f.sent[0]) != f.sent[0] {
				t.Errorf("sent %d envelopes (want 1, trimmed)", len(f.sent))
			}
		})
	}
}

func TestSubmitChecksFirst(t *testing.T) {
	f := &fakeRPC{}
	_, err := newPayments(f).Submit(context.Background(), buildOther(t, keypair.MustRandom(), trapSAC, "transfer", muxed(t, deposit, 1), 1))
	if err == nil || len(f.sent) != 0 {
		t.Fatalf("err = %v, sent %d: a refused envelope must never reach the network", err, len(f.sent))
	}
}

func TestParseAmount(t *testing.T) {
	tests := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"1", 10_000_000, true},
		{"0.5", 5_000_000, true},
		{" 2.0000001 ", 20_000_001, true},
		{"0.00000001", 0, false},
		{"0", 0, false},
		{"-1", 0, false},
		{"1e3", 0, false},
		{"1/2", 0, false},
		{"abc", 0, false},
		{"922337203685.4775808", 0, false},
	}
	for _, tt := range tests {
		got, err := ParseAmount(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseAmount(%q) = %d, %v; want %d, ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}
