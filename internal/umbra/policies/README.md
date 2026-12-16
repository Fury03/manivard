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
