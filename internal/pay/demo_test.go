package pay

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestParseDemo(t *testing.T) {
	trap, fake := keypair.MustRandom(), keypair.MustRandom()
	p := newPayments(&fakeRPC{})
	d, err := ParseDemo(" TRAP="+trap.Seed()+", USDC="+fake.Seed(), p, 5_0000000)
	if err != nil {
		t.Fatal(err)
	}
	got := d.Assets()
	if len(got) != 2 || got[0].Code != "TRAP" || got[0].Issuer != trap.Address() || got[1].Code != "USDC" ||
		!strings.HasPrefix(got[0].SAC, "C") || got[0].Amount != 5_0000000 {
		t.Fatalf("assets = %+v", got)
	}

	for _, bad := range []string{"", "TRAP", "TRAP=notasecret", trap.Seed(), "TRAP=" + trap.Seed() + ",TRAP=" + fake.Seed(), "TOOLONGCODE12345=" + trap.Seed()} {
		_, err := ParseDemo(bad, p, 1)
		if err == nil {
			t.Errorf("ParseDemo(%q) accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), trap.Seed()) || strings.Contains(err.Error(), "notasecret") {
			t.Errorf("ParseDemo error echoes the secret: %v", err)
		}
	}
}

func TestDemoSend(t *testing.T) {
	trap := keypair.MustRandom()
	f := &fakeRPC{seq: 9}
	d, err := ParseDemo("TRAP="+trap.Seed(), newPayments(f), 5_0000000)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }

	tr, err := d.Send(context.Background(), "TRAP", 10002)
	if err != nil {
		t.Fatal(err)
	}
	if tr.From != trap.Address() || tr.User != 10002 || tr.Amount != 5_0000000 || len(tr.Hash) != 64 {
		t.Errorf("transfer = %+v", tr)
	}
	// What went to the network: signed by the issuer, a transfer from the issuer to W(10002).
	gtx, err := txnbuild.TransactionFromXDR(f.sent[0])
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := gtx.Transaction()
	if len(tx.Signatures()) != 1 || tx.SourceAccount().AccountID != trap.Address() {
		t.Errorf("sent tx not signed by the issuer")
	}
	to := tx.Operations()[0].(*txnbuild.InvokeHostFunction).HostFunction.InvokeContract.Args[1].Address
	if to.Type != xdr.ScAddressTypeScAddressTypeMuxedContract || uint64(to.MuxedContract.Id) != 10002 {
		t.Errorf("to = %+v", to)
	}
	// A wallet cannot send TRAP: it is not on the wallet allow list.
	if _, err := d.Pay.Build(context.Background(), Request{From: trap.Address(), Asset: tr.Asset, User: 1, Amount: 1}); err == nil {
		t.Error("wallet Build accepted the demo asset")
	}

	var ue *Error
	if _, err := d.Send(context.Background(), "TRAP", 10002); !errors.As(err, &ue) || !strings.Contains(ue.Msg, "try again") {
		t.Errorf("second send inside the gap: %v", err)
	}
	now = now.Add(6 * time.Second)
	if _, err := d.Send(context.Background(), "TRAP", 10002); err != nil {
		t.Errorf("send after the gap: %v", err)
	}
	if _, err := d.Send(context.Background(), "XLM", 1); !errors.As(err, &ue) {
		t.Errorf("unknown demo asset: %v", err)
	}
}
