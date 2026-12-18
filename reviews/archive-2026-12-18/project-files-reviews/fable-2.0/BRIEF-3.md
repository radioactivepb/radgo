# Final 2.0 bug hunt (Fable 5.2), addendum to BRIEF.md (2026-12-16, ~8:45 PM CT)

Josh: "let's set off one more bug hunt before the 2.0 smoke test" ... "have fable be careful with this bug hunt. take your time. be thorough."

- Targets now: radlib-go v2 **7d956050**, radui-go v2 **499a558a** (all 17 earlier 2.0 findings are fixed there: radlib #329-#339, radui #179-#184).
- Everything in BRIEF.md still applies (bar, what counts, output format), except: thoroughness over token saving. Cover your WHOLE area; at the end list every package in your area with how deeply you reviewed it (read fully / skimmed / fuzzed / tested only).
- Read REPORT.md and REPORT-2.md first (passes 1-2 and what they covered). Re-check that the 17 fixes in your area hold and look for siblings.
- Four reviewers run at once on a 4-core box: targeted tests only, fuzz each target at most ~2 minutes, -race only on packages with goroutines.
- Keep running notes on local disk (/root/work/<AREA>-notes.md) and read them first if they exist, so a restart loses nothing.
- Output names: REPORT-3-<AREA>.md, findings/FABLE-3-<AREA>.json (IDs <AREA>-1...), repro-tests/<repo>/<pkg>/zz_fable3_<area>_test.go.
