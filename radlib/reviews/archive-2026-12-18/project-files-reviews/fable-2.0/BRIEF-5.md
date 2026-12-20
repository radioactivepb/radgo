# 2.0 confirming hunt (pass 5), addendum to BRIEF.md (2026-12-17)

Josh's setup (2026-12-16 10:53 PM CT): per repo one Fable 5.2 (medium effort) and one Opus 5.5 (medium effort) reviewer; tokens matter.
Bar for 2.0 (lead's call): a pass with no confirmed high or medium bugs.

- Targets: radlib-go v2 **6a2be7a2**, radui-go v2 **6c832071**. All 83 earlier 2.0 findings are fixed there (radlib #329-#400 except #375 open, radui #179-#210).
- Everything in BRIEF.md applies (bar, what counts, output). Read REPORT-3-*.md and REPORT-4-*.md coverage sections first: your scope is what passes 3 and 4 did NOT read line by line (listed in your task). Don't redo differential runs pass 3 did.
- Spot-check that pass-3 and pass-4 fixes in your area hold (their tests are in the repo as issueNNN_test.go / *_regress_test.go / bughunt_f3_test.go).
- 4 reviewers + 1 docs worker share 4 cores: targeted tests only, fuzz at most ~1 minute per target, -race only where goroutines matter.
- Running notes on local disk /root/work/P5-<AREA>-notes.md (read first if present).
- Output: REPORT-5-<AREA>.md, findings/FABLE-5-<AREA>.json (IDs <AREA>-1...), repro-tests/<repo>/<pkg>/zz_p5_<area>_test.go. Write each once, re-read after 10 s.
