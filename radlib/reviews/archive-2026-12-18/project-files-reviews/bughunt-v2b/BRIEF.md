# Pre-2.0 bug hunt (v2-only code), worker brief (2026-12-16)

Role: engineer-reviewer / engineer-security-auditor (rad-engineering-team skills; if the skill can't load, read radlib-go `team/` copies). Read-only hunt. Do NOT push, commit to origin, open PRs, comment on or file issues. Never print $RADON_GIT_TOKEN or any remote URL. No `git stash`.

## Scope
Only code that exists or changed on the `v2` branches and not on `main` (main's code had bug hunts 3 and 4). Heads: radlib-go v2 4bf4b58d, radui-go v2 abe129b7. See what's v2-only with `git diff origin/main...origin/v2 -- <dir>` (ignore pure import-path rewrites to `/v2`).

## Setup
- Reference clones: /home/user/work/radlib-go and /home/user/work/radui-go (never edit them). Make your own worktree:
  `git -C /home/user/work/<repo> worktree add --detach /home/user/work/wt-<AREA> origin/v2`. Put repro tests there only. Remove it at the end (`git -C ... worktree remove --force /home/user/work/wt-<AREA>`).
- Env: `export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=$(mktemp -d)`. The local go is 1.24; GOTOOLCHAIN downloads 1.26.12 the first time.
- Machine: 4 cores shared by 3 workers. Run only targeted tests (`go test -count=1 -run X ./pkg`), never `./...`. Race only for concurrency findings.

## Project rules that shape what counts
Stdlib only, no cgo. Feature freeze: only BUGS count: wrong output, crash/panic on input, race, leak, deadlock, hang, swallowed error, unbounded memory/CPU on untrusted input, security weakness. API gaps, style, perf without DoS, missing features are NOT findings. The 2.0 break list is locked: don't propose API breaks. DECISIONS.md (on v2) records deliberate choices: read the lines for your packages and don't report a documented choice as a bug.

## Already known (don't re-file)
- Every issue ever filed: /mnt/project-files/reviews/bughunt-v2b/existing-radlib-go.txt and existing-radui-go.txt. Skip anything there unless you show its fix doesn't hold.
- Earlier v2 hunts and reviews, in radlib-go `reviews/archive-2026-12-14/`: bughunt-v2-radlib-net.md, bughunt-v2-radlib-term.md, bughunt-v2-breaks-radui.md, bigreview-v2-radlib.md, bigreview-v2-radui.md. Read the one for your area first. For each finding there that was fixed, spot-check that the fix holds and look for the same bug in sibling code (a failing fix is a finding).

## Bar for a finding
CONFIRMED = you wrote a repro test and ran it (failing now; paste command + output), or for platform code that can't run here (darwin/windows, real devices), you traced the exact path with file:line so a reviewer can verify it in under 5 minutes. Only CONFIRMED findings go in the JSON. Keep "suspected" ones (few) in the report only.

## Output (network mount: write each file once at the end, then re-read it after ~10 s)
1. Report: /mnt/project-files/reviews/bughunt-v2b/<AREA>.md: per finding ID (<AREA>-n), severity, labels, title, file:line, what's wrong, trigger, impact, evidence, suggested fix. Plus a "Earlier v2 fix check" section (one line per item checked). Plus suspected items.
2. Repro tests: /mnt/project-files/reviews/bughunt-v2b/repro-tests/<repo>/<pkg path>/zz_v2b_<area>_test.go (package-internal tests, funcs TestV2B...).
3. Findings JSON: /mnt/project-files/reviews/bughunt-v2b/findings/<AREA>.json, a list of
   `{"id":"VT-1","repo":"radlib-go","severity":"high|medium|low","labels":["bug"] or ["bug","security"],"needs_josh":false,"title":"pkg: what is wrong","body":"markdown: what is wrong (file:line), how to trigger, impact, suggested fix, repro test in a ```go block, the command, and its failing output"}`
   needs_josh=true only when confirming or fixing needs a real Mac, Windows or Linux desktop machine.

Final message back: IDs with severity and title, fix-check result in one line, report path, and the model you ran on. Under 200 words.
