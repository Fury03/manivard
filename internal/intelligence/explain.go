package intelligence

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Fury03/manivard/internal/deposits/lifecycle"
	"github.com/Fury03/manivard/internal/events"
	"github.com/Fury03/manivard/internal/ledger"
)

// Fact is one sentence of an explanation and the records it comes from.
type Fact struct {
	Text  string   `json:"text"`
	Cites []string `json:"cites"`
}

// Explanation says, from the stored records alone, what happened to one deposit.
type Explanation struct {
	DepositID int64    `json:"deposit_id"`
	Summary   string   `json:"summary"`
	Facts     []Fact   `json:"facts"`
	Cites     []string `json:"cites"` // every record the facts cite, once each
	// Rephrased is set when a language model reworded the facts; Text then holds its words.
	Rephrased bool   `json:"rephrased"`
	Text      string `json:"text"`
}

// Explain builds the deterministic explanation of a deposit: its record, attribution,
// every Umbra decision with the policy version and evidence, its lifecycle, its journal
// entries and its webhook deliveries. ErrNotFound is lifecycle.ErrNotFound.
func Explain(ctx context.Context, r Reader, depositID int64) (Explanation, error) {
	d, err := r.Deposit(ctx, depositID)
	if err != nil {
		return Explanation{}, err
	}
	ex := Explanation{DepositID: depositID}
	add := func(text string, cites ...string) { ex.Facts = append(ex.Facts, Fact{Text: text, Cites: cites}) }
	dep := Cite("deposit", d.ID)

	asset := d.Asset
	if asset == "native" {
		asset = "XLM"
	} else if i := strings.Index(asset, ":"); i > 0 {
		asset = asset[:i]
	}
	add(fmt.Sprintf("Deposit %d is %s %s sent by %s in transaction %s (event %d, ledger %d). %s",
		d.ID, unitsOf(d.Amount.String()), asset, shortAddr(d.From), shortHash(d.TxHash), d.EventIndex, d.Ledger, dep), "deposit:"+fmt.Sprint(d.ID))

	switch {
	case d.IntentID != "":
		in, err := r.Intent(ctx, d.IntentID)
		if err == nil {
			add(fmt.Sprintf("It was sent to the address of payment intent %s (order %q, %s %s wanted), %s.",
				d.IntentID, in.OrderID, unitsOf(in.Amount.String()), assetName(in.Asset), matchWords(string(d.Match))+" "+Cite("intent", d.IntentID)), "intent:"+d.IntentID)
		} else {
			add(fmt.Sprintf("It was sent to the address of payment intent %s. %s", d.IntentID, Cite("intent", d.IntentID)), "intent:"+d.IntentID)
		}
	case d.CustomerID != "":
		add(fmt.Sprintf("It was sent to the top-up address of customer %s. %s", d.CustomerID, dep), "deposit:"+fmt.Sprint(d.ID))
	default:
		add("The address it was sent to belongs to no customer or intent, so the deposit is unattributed. "+dep, "deposit:"+fmt.Sprint(d.ID))
	}

	decs, err := r.Decisions(ctx, depositID)
	if err != nil {
		return Explanation{}, fmt.Errorf("intelligence: read decisions: %w", err)
	}
	for _, rec := range decs {
		var src []string
		for _, it := range rec.Evidence.Items {
			switch {
			case it.Skipped:
				src = append(src, it.Source+" (not configured)")
			case it.Error != "":
				src = append(src, it.Source+" (error: "+it.Error+")")
			default:
				src = append(src, it.Source)
			}
		}
		if len(src) == 0 {
			src = []string{"the policy alone"}
		}
		reasons := strings.Join(rec.Reasons, "; ")
		if reasons == "" {
			reasons = "no reason recorded"
		}
		add(fmt.Sprintf("Umbra decided %s under policy %s version %d, using evidence from %s (evidence hash %s, fetched %s). Reasons: %s. %s",
			strings.ToUpper(string(rec.Kind)), rec.PolicyID, rec.PolicyVersion, strings.Join(src, ", "), shortHash(rec.EvidenceHash),
			rec.EvidenceFetchedAt.UTC().Format("2006-01-02 15:04:05 UTC"), reasons, Cite("decision", rec.ID)), fmt.Sprintf("decision:%d", rec.ID))
	}
	if len(decs) == 0 {
		add("Umbra has not decided on this deposit yet. "+dep, "deposit:"+fmt.Sprint(d.ID))
	}

	ts, err := r.Transitions(ctx, depositID)
	if err != nil {
		return Explanation{}, fmt.Errorf("intelligence: read lifecycle: %w", err)
	}
	if len(ts) > 0 {
		var path []string
		for _, t := range ts {
			path = append(path, fmt.Sprintf("%s by %s", t.To, t.Actor))
		}
		add(fmt.Sprintf("Its lifecycle: %s. It is now %s. %s", strings.Join(path, ", then "), d.State, dep), "deposit:"+fmt.Sprint(d.ID))
	}

	entries, err := r.Entries(ctx, depositID)
	if err != nil {
		return Explanation{}, fmt.Errorf("intelligence: read journal: %w", err)
	}
	for _, e := range entries {
		var lines []string
		for _, l := range e.Lines {
			lines = append(lines, fmt.Sprintf("%s %s %s", l.Side, l.Account, unitsOf(l.Amount.String())))
		}
		add(fmt.Sprintf("Journal entry %d (%s): %s. %s", e.ID, e.Kind, strings.Join(lines, "; "), Cite("entry", e.ID)), fmt.Sprintf("entry:%d", e.ID))
	}
	if len(entries) == 0 {
		add("No money has moved in the journal for this deposit. "+dep, "deposit:"+fmt.Sprint(d.ID))
	}

	dels, err := r.Deliveries(ctx, events.Filter{DepositID: depositID})
	if err != nil {
		return Explanation{}, fmt.Errorf("intelligence: read deliveries: %w", err)
	}
	for _, dl := range dels {
		tail := ""
		if dl.Status == events.Failed && dl.LastError != "" {
			tail = " Last error: " + dl.LastError + "."
		}
		add(fmt.Sprintf("Webhook delivery %d of %s is %s after %d attempt(s).%s %s", dl.ID, dl.EventType, dl.Status, dl.Attempts, tail, Cite("delivery", dl.ID)),
			fmt.Sprintf("delivery:%d", dl.ID))
	}
	if len(dels) == 0 {
		add("No webhook delivery was made for this deposit (no subscription wanted its events). "+dep, "deposit:"+fmt.Sprint(d.ID))
	}

	ex.Summary = summarise(d, decs)
	for _, f := range ex.Facts {
		for _, c := range f.Cites {
			if !slices.Contains(ex.Cites, c) {
				ex.Cites = append(ex.Cites, c)
			}
		}
	}
	ex.Text = ex.Summary + "\n\n" + plain(ex.Facts)
	return ex, nil
}

// ErrNotFound is returned for a record that does not exist.
var ErrNotFound = lifecycle.ErrNotFound

func summarise(d lifecycle.Deposit, decs []ledger.DecisionRecord) string {
	verdict := "has no verdict yet"
	if len(decs) > 0 {
		verdict = "was decided " + strings.ToUpper(string(decs[len(decs)-1].Kind))
	}
	return fmt.Sprintf("Deposit %d is %s and %s. %s", d.ID, d.State, verdict, Cite("deposit", d.ID))
}

func plain(facts []Fact) string {
	var b strings.Builder
	for _, f := range facts {
		b.WriteString("- " + f.Text + "\n")
	}
	return strings.TrimSpace(b.String())
}

func matchWords(m string) string {
	switch m {
	case "exact":
		return "and the amount matched exactly"
	case "underpaid":
		return "and the amount was short"
	case "overpaid":
		return "and the amount was more than wanted"
	case "late":
		return "and it arrived after the intent expired"
	case "":
		return "and it has not been matched yet"
	}
	return "and the match was " + m
}

func assetName(a string) string {
	if a == "native" {
		return "XLM"
	}
	if i := strings.Index(a, ":"); i > 0 {
		return a[:i]
	}
	return a
}

func shortAddr(a string) string {
	if len(a) > 12 {
		return a[:6] + "…" + a[len(a)-4:]
	}
	return a
}

// unitsOf formats a stroop string as units with trailing zeros dropped.
func unitsOf(stroops string) string {
	neg := strings.HasPrefix(stroops, "-")
	s := strings.TrimPrefix(stroops, "-")
	for len(s) < 8 {
		s = "0" + s
	}
	whole, frac := s[:len(s)-7], strings.TrimRight(s[len(s)-7:], "0")
	out := whole
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}
