package pay

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/txnbuild"

	"github.com/Fury03/manivard/internal/asset"
)

// DemoAsset is an asset the demo exchange can send to an account on request, so a
// visitor can watch Umbra refuse it without holding it first. The server holds the
// issuer's testnet key; an issuer's transfer mints, so it needs no balance.
type DemoAsset struct {
	Code   string `json:"code"`
	Issuer string `json:"issuer"`
	SAC    string `json:"sac"`
	Amount int64  `json:"amount"` // stroops per send
	key    *keypair.Full
}

// Demo sends demo assets. One send runs at a time, since each issuer's sequence number
// allows one transaction in flight, and sends are spaced by MinGap.
type Demo struct {
	Pay    *Payments
	MinGap time.Duration // 0 means 5 s
	assets map[string]DemoAsset

	mu   sync.Mutex
	last time.Time
	now  func() time.Time
}

// ParseDemo reads "CODE=SECRET,CODE=SECRET" (testnet issuer secret seeds) and returns a
// Demo that sends amount stroops of each. The secrets never leave the process.
func ParseDemo(spec string, p *Payments, amount int64) (*Demo, error) {
	d := &Demo{Pay: p, assets: map[string]DemoAsset{}, now: time.Now}
	for i, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		code, secret, ok := strings.Cut(part, "=")
		if !ok {
			// part may be a bare secret, so it is not echoed.
			return nil, fmt.Errorf("demo assets: entry %d is not CODE=SECRET", i+1)
		}
		kp, err := keypair.ParseFull(strings.TrimSpace(secret))
		if err != nil {
			// Do not echo the value: it may be a mistyped secret.
			return nil, fmt.Errorf("demo asset %s: the secret is not a Stellar secret seed", code)
		}
		a, err := asset.Parse(strings.TrimSpace(code) + ":" + kp.Address())
		if err != nil || a.IsNative() {
			return nil, fmt.Errorf("demo asset %q: not an asset code", code)
		}
		sac, err := a.ContractID(p.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("demo asset %s: %w", code, err)
		}
		if _, dup := d.assets[a.Code]; dup {
			return nil, fmt.Errorf("demo asset %s listed twice", a.Code)
		}
		d.assets[a.Code] = DemoAsset{Code: a.Code, Issuer: a.Issuer, SAC: sac, Amount: amount, key: kp}
	}
	if len(d.assets) == 0 {
		return nil, fmt.Errorf("no demo assets in %q", "CODE=SECRET,...")
	}
	return d, nil
}

// Assets lists the demo assets, by code.
func (d *Demo) Assets() []DemoAsset {
	out := make([]DemoAsset, 0, len(d.assets))
	for _, a := range d.assets {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Send sends the demo asset code to the user's W... address and waits for the result.
func (d *Demo) Send(ctx context.Context, code string, user uint64) (Transfer, error) {
	a, ok := d.assets[code]
	if !ok {
		return Transfer{}, userErr("%q is not a demo asset here", code)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	gap := d.MinGap
	if gap <= 0 {
		gap = 5 * time.Second
	}
	if wait := gap - d.now().Sub(d.last); wait > 0 {
		return Transfer{}, userErr("a demo send just ran; try again in %d s", int(wait/time.Second)+1)
	}
	d.last = d.now()

	env, err := d.Pay.build(ctx, Request{From: a.Issuer, Asset: a.SAC, User: user, Amount: a.Amount})
	if err != nil {
		return Transfer{}, err
	}
	gtx, err := txnbuild.TransactionFromXDR(env)
	if err != nil {
		return Transfer{}, fmt.Errorf("demo: decode built transaction: %w", err)
	}
	tx, _ := gtx.Transaction()
	if tx, err = tx.Sign(d.Pay.Passphrase, a.key); err != nil {
		return Transfer{}, fmt.Errorf("demo: sign: %w", err)
	}
	signed, err := tx.Base64()
	if err != nil {
		return Transfer{}, fmt.Errorf("demo: encode: %w", err)
	}
	hash, err := tx.HashHex(d.Pay.Passphrase)
	if err != nil {
		return Transfer{}, fmt.Errorf("demo: hash: %w", err)
	}
	t := Transfer{From: a.Issuer, Asset: a.SAC, User: user, Amount: a.Amount, Hash: hash}
	return t, d.Pay.send(ctx, signed, hash)
}
