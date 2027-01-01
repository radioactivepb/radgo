# Checkpoint

2026-12-31 4:10 PM CT · project thread · branch `claude/project-thread-stkoum`
from main 727312e

Josh removed the root HANDOFF, DECISIONS, PLAN, TEAM and TASKS files from
main on 2026-12-30 and asked for their content to live in `.agent/`. Current
rules and facts are now in the records here; full copies of the first four
are in `history/`. TASKS.md only pointed to the tracker. No product code
changed. No Go tests were run.

Carried over from [PR #827](https://git.radon.win/radon/radgo/pulls/827),
which this replaces:

- v1.3.3 (c1450eb) is the latest release.
  [PR #825](https://git.radon.win/radon/radgo/pulls/825) records Fedora tests
  on an RTX 4090 and AMD graphics: TestCards 268 passes, 0 failures, 284
  skips. HEVC sharing needed larger fixtures.
- The release commit's push checks failed (radlib-checks, radlib-386,
  radui-checks, radui-desktop, notes-packages, bench, mirror); causes are not
  verified. Keep the mirror privacy checks on.
- #801, #706 and #707 are still open ([open items](ISSUES.md)). Device
  reports [#735](https://git.radon.win/radon/radgo/issues/735) and
  [#736](https://git.radon.win/radon/radgo/issues/736) are separate.

Seen on 2026-12-31: the GitHub copy of main was at f0e85cc, well behind
Forgejo. Read from Forgejo.

No product work is assigned by this checkpoint. For CI triage, compare the
first failing steps on c1450eb with the latest main runs.
