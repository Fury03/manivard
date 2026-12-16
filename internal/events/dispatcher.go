package events

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"github.com/Fury03/manivard/internal/webhook"
)

// Dispatcher fans the outbox out and delivers it.
type Dispatcher struct {
	Store Store
	// Client sends the requests; nil means PublicClient(10 s).
	Client *http.Client
	Log    *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Poll is how often Run looks for work when idle; zero means 1 s.
	Poll time.Duration
	// Lease is how long a claimed delivery is reserved; zero means 30 s. It must be
	// longer than the client's timeout.
	Lease time.Duration
	// MaxAttempts is how many attempts a delivery gets before it fails; zero means 8.
	MaxAttempts int
	// Backoff is the wait after the nth failed attempt; nil means 10 s doubling, at
	// most 1 h (8 attempts span about 21 minutes).
	Backoff func(n int) time.Duration
	// Batch is how many deliveries one round claims; zero means 16. They are sent
	// concurrently.
	Batch int
}

func (d *Dispatcher) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Dispatcher) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.New(slog.DiscardHandler)
}

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// DefaultBackoff waits 10 s after the first failure and doubles, up to 1 h.
func DefaultBackoff(n int) time.Duration {
	d := 10 * time.Second
	for i := 1; i < n && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// Round fans out new events, then sends one batch of due deliveries. It returns how many
// deliveries it attempted.
func (d *Dispatcher) Round(ctx context.Context) (int, error) {
	batch := orDefault(d.Batch, 16)
	for {
		n, err := d.Store.FanOut(ctx, d.now(), 100)
		if err != nil {
			return 0, fmt.Errorf("fan out: %w", err)
		}
		if n < 100 {
			break
		}
	}
	jobs, err := d.Store.Claim(ctx, d.now(), orDefault(d.Lease, 30*time.Second), batch)
	if err != nil {
		return 0, fmt.Errorf("claim: %w", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(jobs))
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = d.deliver(ctx, j)
		}()
	}
	wg.Wait()
	return len(jobs), errors.Join(errs...)
}

// Run delivers until ctx ends. wake, if not nil, starts a round early (send on it after
// writing to the outbox).
func (d *Dispatcher) Run(ctx context.Context, wake <-chan struct{}) {
	poll := orDefault(d.Poll, time.Second)
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-wake:
		}
		n, err := d.Round(ctx)
		if err != nil && ctx.Err() == nil {
			d.log().Error("webhook round", "err", err)
		}
		next := poll
		if n > 0 && err == nil {
			next = 0 // more may be due
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(next)
	}
}

// deliver sends one job and records the attempt. If ctx ends mid-request nothing is
// recorded: the lease runs out and another round sends the same event again.
func (d *Dispatcher) deliver(ctx context.Context, j Job) error {
	body := Payload(j.Event)
	start := d.now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.Subscription.URL, bytes.NewReader(body))
	a := Attempt{DeliveryID: j.Delivery.ID, N: j.Delivery.Attempts + 1, At: start}
	var resp *http.Response
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Manivard-Webhooks/1")
		req.Header.Set(webhook.EventIDHeader, j.Event.ID)
		req.Header.Set(webhook.EventTypeHeader, j.Event.Type)
		req.Header.Set(webhook.SignatureHeader, webhook.Sign(j.Subscription.Secret, start, body))
		client := d.Client
		if client == nil {
			client = PublicClient(10 * time.Second)
		}
		resp, err = client.Do(req)
	}
	if ctx.Err() != nil {
		return nil
	}
	a.Duration = d.now().Sub(start)
	if err != nil {
		a.Error = err.Error()
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		a.StatusCode = resp.StatusCode
	}
	var o Outcome
	switch {
	case err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300:
		o.Delivered = true
	case a.N < orDefault(d.MaxAttempts, 8):
		backoff := d.Backoff
		if backoff == nil {
			backoff = DefaultBackoff
		}
		o.NextAttemptAt = d.now().Add(backoff(a.N))
	}
	l := d.log().With("delivery", j.Delivery.ID, "event", j.Event.ID, "type", j.Event.Type, "attempt", a.N)
	switch {
	case o.Delivered:
		l.Info("webhook delivered", "status", a.StatusCode, "ms", a.Duration.Milliseconds())
	case o.NextAttemptAt.IsZero():
		l.Warn("webhook delivery failed, giving up", "status", a.StatusCode, "err", a.Error)
	default:
		l.Info("webhook attempt failed", "status", a.StatusCode, "err", a.Error, "retry_at", o.NextAttemptAt)
	}
	if err := d.Store.Finish(ctx, a, o); err != nil {
		return fmt.Errorf("finish delivery %d: %w", j.Delivery.ID, err)
	}
	return nil
}

// ErrPrivateAddress is returned for a webhook URL that resolves to an address Manivard
// will not call.
var ErrPrivateAddress = errors.New("webhook destination is a private, loopback or link-local address")

// PublicClient returns an HTTP client for webhooks that refuses to connect to loopback,
// private, link-local, multicast and unspecified addresses. The check runs on the
// address actually dialled, so a DNS answer cannot steer a request inside. It does not
// follow redirects.
func PublicClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout, Control: func(network, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !Public(ap.Addr()) {
			return fmt.Errorf("%w: %s", ErrPrivateAddress, ap.Addr())
		}
		return nil
	}}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DialContext = dialer.DialContext
	return &http.Client{Timeout: timeout, Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Public reports whether a webhook may be sent to a.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64, could reach IPv4 private space
}
