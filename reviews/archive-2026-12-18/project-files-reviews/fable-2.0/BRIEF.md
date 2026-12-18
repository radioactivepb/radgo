# 2.0 whole-codebase review (Fable 5.2), brief (2026-12-16)

Josh (2026-12-16, 6:51-6:52 PM CT): "we want this 2.0 release to be bullet proof." "do a fable 5.2 reviewer and engineer review the entire codebase for radlib and radui. bug hunting and fixing. be efficient."

## Targets
radlib-go `v2` at 2b543638 and radui-go `v2` at b093a4ae (module paths .../radlib-go/v2, .../radui-go/v2). Reference clones: /root/work/radlib-go, /root/work/radui-go (never edit; use your own `git worktree`). Env: `GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=$(mktemp -d)`. Never `git stash`; never print $RADON_GIT_TOKEN or remote URLs; git auth works through a credential helper. 4 CPU cores: targeted tests only (`go test -count=1 -run X ./pkg`), never `./...` except for gates.

## Don't repeat earlier work
Earlier hunts covered a lot: hunts 2-4 and v2b. Read the summaries only (not every report): radlib `reviews/bughunt4/SUMMARY.md`, `reviews/bughunt3/` SUMMARY, `reviews/bughunt-v2b/` (*.md), `reviews/archive-2026-12-14/` (file names tell the area); radui `reviews/bughunt3/radui-summary.md`, `reviews/bughunt4/SUMMARY.md`. Every issue ever filed: existing-radlib-go.txt and existing-radui-go.txt next to this brief. A finding already filed counts only if you show its fix doesn't hold. Spend your effort where earlier hunts were thin: cross-package interactions, error paths, resource cleanup, concurrency and shutdown, integer overflow on 386, platform code paths (darwin, windows: trace by file:line), API contracts that docs promise but code doesn't keep, and the 2.0 break-list changes (radlib #192 #195 #222; radui #97 #119 #120 #121).

## What counts (feature freeze; 2.0 break list LOCKED)
Only bugs: wrong output, crash/panic on input, race, leak, deadlock, hang, swallowed error, unbounded memory/CPU on untrusted input, security weakness, doc promise not kept. Not findings: style, API wishes, perf without DoS, missing features. DECISIONS.md records deliberate choices: don't report a documented choice. Fixes must not break API beyond the locked list; new API only additive and only if unavoidable.

## Bar
CONFIRMED = a repro test that fails now (command + output), or for code that can't run here, an exact file:line trace a reviewer can check in 5 minutes. Only CONFIRMED findings go in the JSON; few "suspected" in the report.

## Output (this folder is a network mount: write each file once at the end, re-read after ~10 s)
- Report: REPORT.md (per finding: ID, repo, severity, labels, title, file:line, what's wrong, trigger, impact, evidence, suggested fix; then suspected items; then a list of the areas you covered and how deeply, so a later team knows what was not reviewed).
- findings/FABLE.json: list of `{"id":"F-1","repo":"radlib-go|radui-go","severity":"high|medium|low","labels":["bug"] or ["bug","security"],"needs_josh":false,"title":"pkg: what is wrong","body":"markdown with file:line, trigger, impact, suggested fix, repro test in a go block, command and failing output"}`.
- repro-tests/<repo>/<pkg path>/zz_fable_test.go (package-internal; funcs TestFable...).
