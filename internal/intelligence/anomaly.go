package intelligence

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/umbra"
)

// Rule names.
const (
	RuleWebhookFailures   = "webhook_failures"
	RuleVerificationStuck = "verification_pending_too_long"
	RuleNotCredited       = "observed_not_credited"
	RuleQuarantineSpike   = "quarantine_spike"
	RuleRepeatedPayments  = "repeated_intent_payments"
)

// Config holds each rule's window and threshold. The zero value is replaced by DefaultConfig.
type Config struct {
	// Window is how far back the counting rules look.
	Window time.Duration
	// WebhookFailures is how many failed deliveries in the window raise the webhook rule.
	WebhookFailures int
	// PendingAfter is how long a deposit may sit between detection and credit.
	PendingAfter time.Duration
	// QuarantineCount is how many quarantine verdicts in the window raise the spike rule.
	QuarantineCount int
	// RepeatPayments is how many deposits to one intent in the window raise the repeat rule.
	RepeatPayments int
}

// DefaultConfig is what manivardd runs with.
func DefaultConfig() Config {
	return Config{Window: 24 * time.Hour, WebhookFailures: 1, PendingAfter: 5 * time.Minute, QuarantineCount: 3, RepeatPayments: 2}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.Window <= 0 {
		c.Window = d.Window
	}
	if c.WebhookFailures <= 0 {
		c.WebhookFailures = d.WebhookFailures
	}
	if c.PendingAfter <= 0 {
		c.PendingAfter = d.PendingAfter
	}
	if c.QuarantineCount <= 0 {
		c.QuarantineCount = d.QuarantineCount
	}
	if c.RepeatPayments <= 0 {
		c.RepeatPayments = d.RepeatPayments
	}
	return c
}

// Anomaly is one rule that fired: what it counted, over what window, against what
// threshold, and the records that make up the count.
type Anomaly struct {
	Rule      string `json:"rule"`
	Title     string `json:"title"`
	Severity  string `json:"severity"` // "high", "medium" or "low"
	Window    string `json:"window"`
	Threshold string `json:"threshold"`
	Count     int    `json:"count"`
	Detail    string `json:"detail"`
	Evidence  []Ref  `json:"evidence"`
}

// Detect evaluates every rule at now and returns the ones that fired, most severe first.
// It reads and never writes.
func Detect(ctx context.Context, r Reader, cfg Config, now time.Time) ([]Anomaly, error) {
	cfg = cfg.withDefaults()
	deps, err := r.Deposits(ctx)
	if err != nil {
		return nil, fmt.Errorf("intelligence: read deposits: %w", err)
	}
	evs, err := r.Events(ctx)
	if err != nil {
		return nil, fmt.Errorf("intelligence: read events: %w", err)
	}
	dels, err := r.Deliveries(ctx, events.Filter{Limit: 1_000_000}) // the default page would hide every delivery after the first 500
	if err != nil {
		return nil, fmt.Errorf("intelligence: read deliveries: %w", err)
	}
	tasks, err := r.Tasks(ctx)
	if err != nil {
		return nil, fmt.Errorf("intelligence: read tasks: %w", err)
	}
	win := now.Add(-cfg.Window)
	window := cfg.Window.String()
	var out []Anomaly

	// 1. Webhook failures: deliveries that gave up inside the window.
	depositOf := map[string]int64{}
	for _, e := range evs {
		depositOf[e.ID] = e.DepositID
	}
	var failed []events.Delivery
	total := 0
	for _, d := range dels {
		if d.CreatedAt.Before(win) {
			continue
		}
		total++
		if d.Status == events.Failed {
			failed = append(failed, d)
		}
	}
	if len(failed) >= cfg.WebhookFailures {
		a := Anomaly{Rule: RuleWebhookFailures, Title: "Webhook deliveries gave up", Window: window,
			Threshold: fmt.Sprintf("%d or more failed deliveries", cfg.WebhookFailures), Count: len(failed),
			Detail: fmt.Sprintf("%d of %d deliveries in the window used all their attempts and failed. The credits they report stand; the subscriber has not been told.", len(failed), total)}
		a.Severity = "medium"
		if total > 0 && len(failed)*2 >= total {
			a.Severity = "high"
		}
		seen := map[int64]bool{}
		for _, d := range failed {
			a.Evidence = append(a.Evidence, NewRef("delivery", d.ID))
			if id := depositOf[d.EventID]; id != 0 && !seen[id] {
				seen[id] = true
				a.Evidence = append(a.Evidence, NewRef("deposit", id))
			}
		}
		out = append(out, a)
	}

	// 2. Verification pending too long: a deposit between detection and credit past PendingAfter.
	inFlight := []lifecycle.State{lifecycle.Detected, lifecycle.Attributed, lifecycle.VerificationPending, lifecycle.Verified, lifecycle.CreditPending}
	var stuck []lifecycle.Deposit
	for _, d := range deps {
		if !slices.Contains(inFlight, d.State) {
			continue
		}
		since := d.ClosedAt
		if ts, err := r.Transitions(ctx, d.ID); err == nil && len(ts) > 0 {
			since = ts[len(ts)-1].At
		}
		if now.Sub(since) >= cfg.PendingAfter {
			stuck = append(stuck, d)
		}
	}
	if len(stuck) > 0 {
		a := Anomaly{Rule: RuleVerificationStuck, Title: "Deposits waiting too long for a verdict", Severity: "high", Window: window,
			Threshold: "in flight for " + cfg.PendingAfter.String() + " or more", Count: len(stuck),
			Detail: fmt.Sprintf("%d deposits have been between detection and credit for at least %s. Umbra fails closed, so these are not credited.", len(stuck), cfg.PendingAfter)}
		for _, d := range stuck {
			a.Evidence = append(a.Evidence, NewRef("deposit", d.ID))
		}
		out = append(out, a)
	}

	// 3. Observed, not credited: cleared deposits that did not reach a credit.
	var notCredited []Ref
	for _, t := range tasks {
		if t.Status == lifecycle.TaskOpen && t.Type == lifecycle.TaskVerifiedNotCredited {
			notCredited = append(notCredited, NewRef("task", t.ID))
			if t.DepositID != 0 {
				notCredited = append(notCredited, NewRef("deposit", t.DepositID))
			}
		}
	}
	for _, d := range deps {
		if d.State == lifecycle.CreditFailed || d.State == lifecycle.ReconciliationRequired {
			notCredited = append(notCredited, NewRef("deposit", d.ID))
		}
	}
	notCredited = dedupe(notCredited)
	if len(notCredited) > 0 {
		n := countKind(notCredited, "deposit")
		if n == 0 {
			n = len(notCredited)
		}
		out = append(out, Anomaly{Rule: RuleNotCredited, Title: "Seen on chain, not credited", Severity: "high", Window: "now",
			Threshold: "any deposit cleared or failed without a credit", Count: n,
			Detail:   "A deposit was observed and not credited. The reconciler credits a cleared deposit again through the lifecycle; a failed credit needs an operator.",
			Evidence: notCredited})
	}

	// 4. Quarantine spike: quarantine verdicts in the window.
	var quarantined []lifecycle.Deposit
	for _, d := range deps {
		if d.Verdict == umbra.Quarantine && !d.ClosedAt.Before(win) {
			quarantined = append(quarantined, d)
		}
	}
	if len(quarantined) >= cfg.QuarantineCount {
		a := Anomaly{Rule: RuleQuarantineSpike, Title: "Many deposits quarantined", Severity: "medium", Window: window,
			Threshold: fmt.Sprintf("%d or more quarantine verdicts", cfg.QuarantineCount), Count: len(quarantined),
			Detail: fmt.Sprintf("Umbra quarantined %d deposits in the window. Check whether one asset or one sender is behind them.", len(quarantined))}
		for _, d := range quarantined {
			a.Evidence = append(a.Evidence, NewRef("deposit", d.ID))
		}
		out = append(out, a)
	}

	// 5. Repeated payments to one intent.
	byIntent := map[string][]int64{}
	for _, d := range deps {
		if d.IntentID != "" && !d.ClosedAt.Before(win) {
			byIntent[d.IntentID] = append(byIntent[d.IntentID], d.ID)
		}
	}
	var intentIDs []string
	for id, ds := range byIntent {
		if len(ds) >= cfg.RepeatPayments {
			intentIDs = append(intentIDs, id)
		}
	}
	slices.Sort(intentIDs)
	if len(intentIDs) > 0 {
		a := Anomaly{Rule: RuleRepeatedPayments, Title: "More than one payment to a single intent", Severity: "low", Window: window,
			Threshold: fmt.Sprintf("%d or more deposits to one intent", cfg.RepeatPayments), Count: len(intentIDs),
			Detail: fmt.Sprintf("%d payment intents received several deposits. That is a double send, a top-up of a short payment, or a late payment.", len(intentIDs))}
		for _, id := range intentIDs {
			a.Evidence = append(a.Evidence, NewRef("intent", id))
			for _, d := range byIntent[id] {
				a.Evidence = append(a.Evidence, NewRef("deposit", d))
			}
		}
		out = append(out, a)
	}

	rank := map[string]int{"high": 0, "medium": 1, "low": 2}
	slices.SortStableFunc(out, func(x, y Anomaly) int { return rank[x.Severity] - rank[y.Severity] })
	return out, nil
}

func dedupe(refs []Ref) []Ref {
	seen := map[string]bool{}
	var out []Ref
	for _, r := range refs {
		if !seen[r.String()] {
			seen[r.String()] = true
			out = append(out, r)
		}
	}
	return out
}

func countKind(refs []Ref, kind string) int {
	n := 0
	for _, r := range refs {
		if r.Kind == kind {
			n++
		}
	}
	return n
}
