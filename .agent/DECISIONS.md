# Decisions

Standing rules and confirmed decisions. Policy changes need Josh's yes. Add
one dated line per new decision, with who and why. The full dated log up to
2026-12-27, with the original wording and sources, is in
[history/DECISIONS.md](history/DECISIONS.md). Code comments that cite
DECISIONS.md mean that log. Times are US Central.

## Releases and merging

- Tags and releases: Josh's standing yes holds. "Release everything and
  anything when you're satisfied and they pass ci" (2026-12-25 7:05 PM),
  confirmed 2026-12-31 4:07 PM. This replaces the earlier rule of a separate
  yes for each release.
- Fixes merge once review, tests, vet and CI pass, with no per-fix approval.
  Reviewed, gate-passing merges to `main` and the next minor's branch are the
  lead's call (2026-12-15).
- `main` and the next minor's branch are the only long-lived branches.
  Delete a branch as soon as it is merged; server storage is low
  (2026-12-11, 2026-12-18).
- Nothing that changes how text or controls look merges before Josh sees it.
- From 1.0.0 nothing Stable breaks before 2.0, and later 1.x releases read
  files that a Stable package wrote (2026-12-26, [API.md](../API.md)).

## Code and scope

- No cgo to build and no dependencies outside the standard library and this
  module. Tests may use cgo, for example `-race`.
- If the standard library has it, extend it; never duplicate it. Depth over
  breadth. No package removals.
- Correctness first: API gaps are fine, wrong behaviour is not. Zero values
  and nil options keep their meaning.
- Documentation is a merge gate ([the gate](DOCUMENTATION-GATE.md)).
- Desktop only. 32-bit builds must pass, for FFI. Intel Macs are only
  compiled, never tested.
- Tests leave no files behind.
- The README promise text stays as written (2026-12-20).
- X11 stays supported, best effort, marked untested on real machines.
- App projects (RadTerm, gurl, radlux, radlink) contribute only through PRs,
  which the team reworks and merges. Never copy code from app repos.

## Working rules

- Forgejo issues and milestones are the tracker; keep them current. Feature
  ideas get the `idea` label, never a release milestone. The lead sorts new
  ideas onto the next minor, the one after or the backlog.
- Every real bug that GitHub CI finds gets a Forgejo issue (2026-12-20).
- Work in parallel wherever possible. Keep output small and don't redo work.
- "Halt and prepare for handoff": stop at the nearest stopping point, push
  everything, update the `.agent/` records and the tracker. "Halt" alone:
  stop at once and resume only on "go". "Wind down": finish what is in
  flight and start nothing new.
- Never `git stash` or rewrite history. One worktree per worker.
- Never push, tag or write to the old radlib-go and radui-go repos.
- Never print the Forgejo token or a remote URL that carries it.
- Models (later than the log, from Josh in the project): Sonnet 5.6 high for
  easy and medium work (2026-12-24); Opus 5.6 for hard parts and key
  reviews, and never the 5.5 models (2026-12-21); Fable only for release
  reviews and deep bug hunts. These replace the older model and review-tier
  rules in the log.
- Talking to Josh: times in US Central, lead with what needs him, keep it
  short, no praise. Ask only when a decision is really his.

## Machine checks and smoke kits

- Kits, files and reports go only in `~/Downloads/radtest-<version>/`.
- Hands-on visual checks cover only what changed in that release.
- Scripts run all they can, with skip-auto and start-at flags. Each step
  pairs its instruction with its expected result ("Do X. You should see Y."),
  and a separate reviewer reads the steps before the kit ships. Failure lines
  print whole in red, instructions in cyan.
