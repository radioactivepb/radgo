# Bug hunt 4: radui-go (main 812973c), worker brief

Role: engineer-reviewer / engineer-security-auditor. Read-only hunt. Do NOT push, commit to any remote, open PRs or file issues. Never print $RADON_GIT_TOKEN or any remote URL. No `git stash`.

Setup: your own worktree is /root/w/wt-<area> (local branch hunt4-<area>, never pushed). Work and put repro tests only there. The reference clone /root/w/radui-go is read-only for you.
Env: `export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod` (toolchain go1.26.12 downloads automatically).
Project rules: no cgo to build, stdlib + radlib-go only. Feature freeze: only BUGS count (wrong behaviour, crash/panic, race, leak, deadlock, swallowed error, security weakness). API gaps, style, docs and missing features are NOT findings.
Machine: 4 cores shared with 4 other workers and a background full `go test -race` run. Run only targeted tests (`go test -count=1 -run X ./pkg`, add `-race` with CGO_ENABLED=1 only when needed), never `./...`.

Known issues: /mnt/project-files/reviews/bughunt4-radui/existing-issues.txt (all issues, open and closed). Skip anything already listed unless you can show it regressed or the fix is incomplete.
Hunt 3 write-ups: /mnt/project-files/reviews/bughunt3/radui-<area>.md, repro tests in /mnt/project-files/reviews/bughunt3/radui-repro-tests/. FIRST task: for each hunt-3 issue in your area (listed in your prompt), check that the fix on main holds (run the hunt-3 repro or read the fix). Report each as HOLDS or REGRESSED/INCOMPLETE (with evidence). Then hunt for new bugs, with extra attention to code changed since hunt 3 (`git diff --stat 6da7588..812973c -- <your dirs>`).

Bar for a finding: CONFIRMED means you wrote a failing test/repro and ran it (paste command and output), or traced the exact code path with file:line so a reviewer can verify in under 5 minutes. Platform code that can't run here (darwin/windows) may be confirmed by tracing; say so and mark it needs-josh if only a real machine can show it. Mark weaker items "suspected" and keep them few. Quality over quantity: no padding.

Output: write your report ONCE at the end to /mnt/project-files/reviews/bughunt4-radui/<area>.md (network mount; re-read it ~10 s after writing). Also copy each repro test file to /mnt/project-files/reviews/bughunt4-radui/repro-tests/<pkg path>/zz_b4_<area>_test.go.
Per finding:
- ID (<AREA>-n), severity (High/Medium/Low), labels (bug and/or security; needs-josh if a real Mac/Windows/Linux machine is needed)
- Title (one line, "pkg: what is wrong")
- file:line, what is wrong, how to trigger, impact, evidence (repro test code + output, or trace), suggested fix (one or two lines)
- Duplicate check: the existing issue numbers you compared against, if any were close.
Final message back: hunt-3 fix verification results, the list of IDs with severity and title, the report path, and the model you ran on.
