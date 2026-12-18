# Bug hunt 4: radlib-go (main 99260141), worker brief

Role: engineer-reviewer / engineer-security-auditor (rad-engineering-team skills). Read-only hunt. Do NOT push, commit to origin, open PRs, comment on or file issues. Never print $RADON_GIT_TOKEN or any remote URL. No `git stash`.

## Setup
- Reference clone: /home/user/work/radlib-go (never edit it). Make your own worktree:
  `git -C /home/user/work/radlib-go worktree add --detach /home/user/work/wt-<AREA> 99260141`. Put repro tests there only. Remove the worktree at the end (`git -C /home/user/work/radlib-go worktree remove --force /home/user/work/wt-<AREA>`).
- Env: `export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod` (toolchain go1.26.12 is already downloaded).
- Machine: 4 cores shared by ~11 workers and a background `go test -race ./...`. Run only targeted tests (`go test -count=1 -run X ./pkg`), never `./...`. Race (`CGO_ENABLED=1 go test -race -run X ./pkg`) only for concurrency findings.

## Project rules that shape what counts
Stdlib only, no cgo. Feature freeze: only BUGS count: wrong output, crash/panic on input, race, leak, deadlock, hang, swallowed error, unbounded memory/CPU on untrusted input, security weakness. API gaps, style, perf without DoS, missing features are NOT findings. DECISIONS.md records deliberate choices: read the lines for your packages and don't report a documented choice as a bug.

## Already known (don't re-file)
- Every issue ever filed is in /mnt/project-files/reviews/bughunt4-radlib/existing-issues.txt (open and closed). Skip anything there unless you can show the fix doesn't hold or regressed.
- Hunt 3 (issues #229-#296, all fixed and merged): reports in /mnt/project-files/reviews/bughunt3-radlib/*.md, repro tests in /mnt/project-files/reviews/bughunt3-radlib/repro-tests/<pkg path>/. **Fix check:** for each hunt 3 repro test in your area, copy it into your worktree's package dir and run it. It should pass now (some may need small API updates). A failing one is a finding ("fix for #N doesn't hold"). Also look at the fix for near misses: the same bug in a sibling function or format the fix didn't cover.

## Bar for a finding
CONFIRMED = you wrote a repro test and ran it (failing before any fix; paste command + output), or for platform code that can't run here (darwin/windows, real devices), you traced the exact path with file:line so a reviewer can verify it in under 5 minutes. Only CONFIRMED findings go in the JSON. Keep "suspected" ones (few) in the report only.

## Output (network mount: write each file once at the end, then re-read it after ~10 s)
1. Report: /mnt/project-files/reviews/bughunt4-radlib/<NN>-<AREA>.md: per finding ID (<AREA>-n), severity, labels, title, file:line, what's wrong, trigger, impact, evidence, suggested fix. Plus a "Hunt 3 fix check" section: which repro tests you ran and their result. Plus suspected items.
2. Repro tests: copy each to /mnt/project-files/reviews/bughunt4-radlib/repro-tests/<pkg path>/zz_b4_<area>_test.go (package-internal tests, name funcs TestB4...).
3. Findings JSON: /mnt/project-files/reviews/bughunt4-radlib/findings/<AREA>.json, a list of objects:
   `{"id":"NET-1","severity":"high|medium|low","labels":["bug"] or ["bug","security"],"needs_josh":false,"title":"pkg: what is wrong","body":"markdown: what is wrong (file:line), how to trigger, impact, suggested fix, repro test in a ```go block and the command to run it, plus its failing output"}`
   needs_josh=true only when confirming or fixing needs a real Mac, Windows or Linux desktop machine (not reachable here). Titles: no "B4" prefix (added at filing).

Final message back: the list of IDs with severity and title, hunt 3 fix-check result in one line, report path, and the model you ran on. Under 200 words.
