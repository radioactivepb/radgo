# Bug hunt 3 — radui-go (main 6da7588), worker brief

Role: engineer-reviewer / engineer-security-auditor (rad-engineering-team). Read-only hunt. Do NOT push, commit to origin, open PRs, or file issues. Never print $RADON_GIT_TOKEN or any remote URL.

Setup: reference clone at ~/work/radui-go (do not edit it). Make your own copy: `cp -r ~/work/radui-go ~/work/w-<area>` and put any repro tests there.
Env: `export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod`.
Rules of the project: no cgo to build, stdlib + radlib-go only. Feature freeze: only BUGS count (wrong behaviour, crash/panic, race, leak, deadlock, swallowed error, security weakness). API gaps, style and missing features are NOT findings.
Machine has 4 cores shared with other workers and a background `go test -race ./...` run: run only targeted tests (`go test -count=1 -run X ./pkg`), never the full suite.
Two earlier bug hunts fixed 35 findings; known issues are in /mnt/project-files/reviews/bughunt3/radui-existing-issues.txt — skip anything already listed there (open or closed) unless you can show it regressed.

Bar for a finding: CONFIRMED means you either wrote a failing test/repro and ran it (paste the command and output), or traced the exact code path with file:line so a reviewer can verify it in under 5 minutes. Mark anything weaker as "suspected" and keep those few. Platform code that cannot run here (darwin/windows) may be confirmed by code tracing; say so.

Output: write your report to /mnt/project-files/reviews/bughunt3/radui-<area>.md (network mount: write once at the end, then re-read it after ~10 s). Per finding:
- ID (<AREA>-n), severity (High/Medium/Low), labels (bug and/or security)
- Title (one line, "pkg: what is wrong")
- file:line, what is wrong, how to trigger, impact, evidence (repro test code + output or trace), suggested fix (one or two lines)
Final message back to me: the list of IDs with severity and title, the report path, and the model you ran on.
