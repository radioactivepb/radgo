# Archive 2026-12-18: everything outside the repos at the handoff

Gathered on Dec 17, 2026, about 11 PM US Central, when the team handed over. Nothing here is built. Go files are renamed `*.go.txt`.

- `project-files-reviews/`: the old shared project folder `reviews/`.
  - `fable-2.0/`: the 2.0 hardening passes 3-8, with briefs, reports, findings JSON, repro tests, harnesses and the filed-issue lists.
  - `v2.1/`: the 2.1 worker brief (BRIEF.md) and reviews REVIEW-1, REVIEW-2 and REVIEW-3-confirm.md.
  - `bughunt-v2b`, `bughunt3`, `bughunt3-radlib`, `bughunt4-radlib`, `bughunt4-radui`: earlier hunts. `bughunt3-radlib/06-regex-possess.patch` was a ready fix for #262/#263, applied long ago.
  - `decisions-proposals-2026-12-15.md` and `smoke-1.2.1-wording-review.md`.
- `worker-notes/`: each worker's working notes.
  - F6-F8: the fix passes.
  - P4-P8: the review passes.
  - NET, FMT, SYS, UI: the Fable areas.
  - WIN and WIN2: the Windows smoke test fixes.
  - `v21-*`: one note per 2.1 branch.
- `smoke-reports-josh/`: Josh's uploaded smoke reports and per-item logs. It holds the 1.3.0 Mac run, the 2.0 Windows x86_64 run and the 2.0 macOS runs. Each file name starts with an upload id.
- `fuzz-crashers-2.0/`: the one plist fuzz input from the final sweep. It was a harness false alarm, fixed in 5a689ed.
- `scripts/`: the fuzz sweep and commit helper scripts, the net fuzz target lists, and `scripts-v21/`.
- `fable3-radui-untracked-tests/`: three radui test files a Fable reviewer left untracked (`apps/notes`, `widget`). They were never committed. They are kept for their test ideas.

Not kept: Go build and module caches, scratch folders, generated test data and raw race or fuzz logs. They can all be regenerated.
