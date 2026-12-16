# Umbra policies

One folder per policy id, one file per version: `<id>/v<version>.json`. They are embedded in the binary, and every
decision record stores the policy id, version and hash it was made with, so a past decision can be re-evaluated
against exactly the rules that made it.

A released version is never edited. To change a rule, copy the latest file to the next version number, change it,
and point `MANIVARD_POLICY` at it. `TestPolicyFilesAreFrozen` fails if a released file's hash changes.

Fields:

- `allow`: assets credited without asking Assay (`native` or `CODE:ISSUER`). An asset with the same code as one of
  these but another issuer is quarantined as a look-alike.
- `ceilings`: the largest single deposit credited per asset, in stroops; larger ones are held. `default_ceiling`
  applies to every other asset; empty means no cap.
- `max_evidence_age_seconds`: how old each kind of evidence (`horizon_flags`, `assay`) may be when a decision uses
  it. Older evidence is not used and the deposit is held.
- `evidence_order` (from v2): the order outside evidence is consulted in. Absent means `horizon_flags` then
  `assay` (v1). With `assay` first, Horizon flags are the fallback when Assay is not configured or cannot answer:
  they can quarantine a clawback or freeze issuer, never credit.
- `assay_incomplete` (from v2): what an Assay report in state `unknown` (one check could not conclude) is worth.
  `hold` (the default, v1) holds it; `use_determined` acts on what the other checks found, so clawback, freeze or
  high severity quarantine, and anything else is held. An incomplete report never credits.
