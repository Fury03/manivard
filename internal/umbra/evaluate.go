package umbra

import (
	"fmt"
	"strings"
	"time"

	"github.com/Fury03/manivard/internal/asset"
	"github.com/Fury03/manivard/internal/umbra/assayclient"
)

// source answers evidence questions: live (fetching and recording) or replayed.
type source interface {
	flags(issuer string) Item
	report(a asset.Asset) Item
}

func verdict(k Kind, src, code string, retry bool, reasons ...string) Verdict {
	return Verdict{Kind: k, Codes: []string{code}, Reasons: reasons, Source: src, Retry: retry}
}

// evaluate is the whole policy. It does no I/O of its own: every outside fact comes
// from src, so the same inputs and evidence always give the same verdict.
func evaluate(p Policy, in Input, src source, at time.Time, interrupted string) Verdict {
	if interrupted != "" {
		return verdict(Hold, SourceNone, CodeDeadline, true, "no decision before the deadline: "+interrupted)
	}
	if in.Customer == "" {
		return verdict(Hold, SourcePolicy, CodeNoCustomer, false, "the deposit is not attributed to a customer")
	}
	if in.Amount == nil || in.Amount.Sign() <= 0 {
		return verdict(Hold, SourcePolicy, CodeAmountNotPositive, false, fmt.Sprintf("amount %v is not positive", in.Amount))
	}
	name := in.Asset.String()
	for _, a := range p.Allow {
		if a == in.Asset {
			return ceiling(p, in, verdict(Credit, SourceAllowList, CodeAllowListed, false, name+" is on the allow list"))
		}
	}
	for _, a := range p.Allow {
		if !a.IsNative() && strings.EqualFold(a.Code, in.Asset.Code) {
			return verdict(Quarantine, SourcePolicy, CodeLookAlike, false,
				fmt.Sprintf("look-alike: %s is issued by %s, but the %s Manivard accepts is issued by %s",
					in.Asset.Code, in.Asset.Issuer, a.Code, a.Issuer))
		}
	}
	if in.Asset.IsNative() {
		return verdict(Hold, SourcePolicy, CodeNativeNotAllowed, false, "native XLM is not on the allow list")
	}

	if p.assayFirst() {
		return assayThenFlags(p, in, src, at, name)
	}
	if f := src.flags(in.Asset.Issuer); !f.Skipped {
		if v, bad := unusable(p, f, at, "the flags of "+name+"'s issuer from Horizon"); bad {
			return v
		}
		if v, ok := flagVerdict(in, f); ok {
			return v
		}
	}

	r := src.report(in.Asset)
	if r.Skipped {
		return verdict(Hold, SourceNone, CodeAssayNotConfigured, false,
			name+" is not on the allow list and no Assay server is configured")
	}
	if v, bad := unusable(p, r, at, "Assay's report on "+name); bad {
		return v
	}
	return judge(p, in, name, *r.Report)
}

// assayThenFlags asks Assay first. When Assay is not configured or its report cannot be
// used, the issuer's Horizon flags are the fallback: they quarantine a clawback or freeze
// issuer, and otherwise the deposit is held for the reason Assay could not be used.
func assayThenFlags(p Policy, in Input, src source, at time.Time, name string) Verdict {
	r := src.report(in.Asset)
	var held Verdict
	switch v, bad := unusable(p, r, at, "Assay's report on "+name); {
	case r.Skipped:
		held = verdict(Hold, SourceNone, CodeAssayNotConfigured, false,
			name+" is not on the allow list and no Assay server is configured")
	case bad:
		held = v
	default:
		return judge(p, in, name, *r.Report)
	}
	if f := src.flags(in.Asset.Issuer); !f.Skipped {
		if _, bad := unusable(p, f, at, ""); !bad {
			if v, ok := flagVerdict(in, f); ok {
				return v
			}
		}
	}
	return held
}

// flagVerdict quarantines an asset whose issuer can claw back or freeze it.
func flagVerdict(in Input, f Item) (Verdict, bool) {
	switch {
	case f.Flags.AuthClawbackEnabled:
		return verdict(Quarantine, SourceHorizonFlags, CodeIssuerClawback, false,
			fmt.Sprintf("issuer %s has AUTH_CLAWBACK_ENABLED (Horizon): it can take %s back after it is credited",
				in.Asset.Issuer, in.Asset.Code)), true
	case f.Flags.AuthRevocable:
		return verdict(Quarantine, SourceHorizonFlags, CodeIssuerRevocable, false,
			fmt.Sprintf("issuer %s has AUTH_REVOCABLE (Horizon): it can freeze %s after it is credited",
				in.Asset.Issuer, in.Asset.Code)), true
	}
	return Verdict{}, false
}

// unusable holds when a piece of evidence is missing, failed, or older than the policy
// allows.
func unusable(p Policy, it Item, at time.Time, what string) (Verdict, bool) {
	incomplete := it.Undetermined && it.Report != nil && p.AssayIncomplete == AssayIncompleteUseDetermined
	switch {
	case (it.Error != "" && !incomplete) || (it.Flags == nil && it.Report == nil):
		msg := it.Error
		if msg == "" {
			msg = "no data"
		}
		return verdict(Hold, it.Source, CodeEvidenceMissing, true, "could not read "+what+": "+msg), true
	case at.Sub(it.FetchedAt) > p.maxAge(it.Source):
		return verdict(Hold, it.Source, CodeEvidenceStale, true,
			fmt.Sprintf("%s was fetched at %s, %s before this decision; policy %s v%d uses it for %s at most",
				what, it.FetchedAt.Format(time.RFC3339), at.Sub(it.FetchedAt).Round(time.Second),
				p.ID, p.Version, p.maxAge(it.Source))), true
	}
	return Verdict{}, false
}

func judge(p Policy, in Input, name string, r assayclient.Report) Verdict {
	sev := string(r.Severity)
	if sev == "" {
		sev = "unknown"
	}
	reasons := []string{fmt.Sprintf("Assay severity %s for %s (scanned %s)", r.Severity, name, r.ScannedAt.UTC().Format(time.RFC3339))}
	for _, f := range r.Findings {
		if f.Severity != assayclient.Clear && f.Reasoning != "" {
			reasons = append(reasons, fmt.Sprintf("Assay %s: %s", f.Check, f.Reasoning))
		}
	}
	v := Verdict{Source: SourceAssay, Codes: []string{CodeAssaySeverity + sev}}
	if p.AssayIncomplete == AssayIncompleteUseDetermined && !r.Stale && r.State == "unknown" {
		return judgeIncomplete(v, name, r, reasons)
	}
	switch {
	case r.Stale || r.State != "valid":
		v.Kind, v.Retry, v.Codes = Hold, true, append(v.Codes, CodeAssayNotCurrent)
		v.Reasons = append(reasons, fmt.Sprintf("Assay report is not current (state %q, stale %v %s)", r.State, r.Stale, r.StaleReason))
	case r.Has(assayclient.MechanicAuthClawbackEnabled):
		v.Kind, v.Codes = Quarantine, append([]string{CodeIssuerClawback}, v.Codes...)
		v.Reasons = append([]string{"issuer can claw back " + name + " after it is credited"}, reasons...)
	case r.Has(assayclient.MechanicAuthRevocable):
		v.Kind, v.Codes = Quarantine, append([]string{CodeIssuerRevocable}, v.Codes...)
		v.Reasons = append([]string{"issuer can freeze " + name + " after it is credited"}, reasons...)
	case r.Severity == assayclient.High || r.Severity == assayclient.Critical:
		v.Kind, v.Reasons = Quarantine, reasons
	case r.Severity == assayclient.Medium:
		v.Kind, v.Reasons = Hold, append(reasons, "severity medium needs an operator")
	case r.Severity == assayclient.Clear || r.Severity == assayclient.Low:
		v.Kind, v.Reasons = Credit, reasons
		return ceiling(p, in, v)
	default:
		v.Kind, v.Reasons = Hold, append(reasons, fmt.Sprintf("severity %q is not one Umbra credits", r.Severity))
	}
	return v
}

// judgeIncomplete acts on an Assay report one of whose checks could not conclude. What
// the determined checks found can still quarantine; nothing here credits.
func judgeIncomplete(v Verdict, name string, r assayclient.Report, reasons []string) Verdict {
	note := fmt.Sprintf("Assay could not conclude %s; the verdict rests on the checks that did", strings.Join(r.UndeterminedChecks, ", "))
	switch {
	case r.Has(assayclient.MechanicAuthClawbackEnabled):
		v.Kind, v.Codes = Quarantine, append([]string{CodeIssuerClawback}, v.Codes...)
		v.Reasons = append([]string{"issuer can claw back " + name + " after it is credited"}, append(reasons, note)...)
	case r.Has(assayclient.MechanicAuthRevocable):
		v.Kind, v.Codes = Quarantine, append([]string{CodeIssuerRevocable}, v.Codes...)
		v.Reasons = append([]string{"issuer can freeze " + name + " after it is credited"}, append(reasons, note)...)
	case r.Severity == assayclient.High || r.Severity == assayclient.Critical:
		v.Kind, v.Reasons = Quarantine, append(reasons, note)
	default:
		v.Kind, v.Retry, v.Codes = Hold, true, append(v.Codes, CodeAssayNotCurrent)
		v.Reasons = append(reasons, note, "an incomplete report never credits")
	}
	return v
}

// ceiling turns a credit into a hold when the amount is over the asset's cap.
func ceiling(p Policy, in Input, v Verdict) Verdict {
	limit, ok := p.Ceiling[in.Asset]
	if !ok {
		limit = p.DefaultCeiling
	}
	if limit != nil && in.Amount.Cmp(limit) > 0 {
		v.Kind = Hold
		v.Codes = append(v.Codes, CodeOverCeiling)
		v.Reasons = append(v.Reasons, fmt.Sprintf("amount %s is over the %s ceiling of %s", in.Amount, in.Asset, limit))
	}
	return v
}
