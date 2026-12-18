# 2.0 confirming hunt (pass 7), addendum to BRIEF.md (2026-12-17)

Josh's setup (2026-12-16 10:53 PM CT): per repo one Fable 5.2 (medium effort) and one Opus 5.5 (medium effort) reviewer; tokens matter.
Bar for 2.0 (lead's call): a pass with no confirmed high or medium bugs.

- Targets: radlib-go v2 **d1eb9e4f**, radui-go v2 **b2d981fd** (radui is not in scope this pass: pass 5 found no high or medium there). All earlier 2.0 findings are fixed there (radlib #329-#425 except #375 open and #403 kept by decision).
- Everything in BRIEF.md applies (bar, what counts, output). Read REPORT-3-*.md, REPORT-4-*.md and REPORT-5-*.md and REPORT-6-*.md coverage sections first: your scope is what passes 3-6 did NOT read line by line (listed in your task). Don't redo differential runs pass 3 did.
- Spot-check that pass-4 and pass-5 fixes in your area hold (their tests are in the repo as issueNNN_test.go / *_regress_test.go / bughunt_f3_test.go).
- 2 reviewers share 4 cores: targeted tests only, fuzz at most ~1 minute per target, -race only where goroutines matter.
- Running notes on local disk /root/work/P7-<AREA>-notes.md (read first if present).
- Output: REPORT-7-<AREA>.md, findings/FABLE-7-<AREA>.json (IDs <AREA>-1...), repro-tests/<repo>/<pkg>/zz_p7_<area>_test.go. Write each once, re-read after 10 s.
