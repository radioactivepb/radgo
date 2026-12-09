# Handoff part: RE (release engineer), 2026-12-09

Role: release engineer, Sonnet 5.5. Plain English; the other team (OT) reads this.

> Saved to the repo by PM from Josh's copy, Dec 9 3:40 PM CT. Files cited under /mnt/project-files/ were never pushed and are not in the repo: release/v0.5.0-notes-draft-lead-team.md, release/v0.5.0-test-plan.md.

## State
- Release prep for v0.5.0 is on hold. Josh said no release work for now (relayed 2:42 PM CT). Task 24 is paused.
- Nothing was tagged, pushed, branched or published by me. I only cloned both repos read-only to /tmp/rel, which is lost with this session.
- No claim in TASKS.md was ever made for my work, since the only output is a file in the project folder.

## What I made
- /mnt/project-files/release/v0.5.0-notes-draft-lead-team.md: draft v0.5.0 notes for this team's merged work only (commits whose trailer is `session_01GMp4W*`), against radlib-go main f16eff4 and radui-go main 3a2ee0d. It covers: 7z header bomb fix, jwt null claim, ssh empty payload, pdf per-use glyph text (RTL), markdown linear lists, dxf TextHeight, and the radui submenu, Cmd+W, Windows file: URL and fileURLPath fixes. It has Behaviour changes (7z DefaultMaxFiles 1,048,576 to 262,144, override ReaderOptions.MaxFiles; the lead ruled it is not an api-breaks.txt entry), Untested platforms, and Risks.
- It does not repeat the OT notes (rel/v050 `release/v0.5.0-notes.md` in both repos). It cross-references them for app/build v2 and the break list.

## What OT does when Josh lifts the hold
1. Re-read rel/v050 notes and checklist. Merge this draft into them as one set of notes per repo; do not publish two sets.
2. Recount commits since the tags (draft used 267 radlib-go and 98 radui-go at the time; the OT notes said 196 at 82634aa).
3. Drop or narrow the OT Known Issues line on Hebrew/Arabic marks: our doc/pdf fix (5c9f0d5, radui 99c7817) removes the root cause. Confirm first on their branch.
4. fix/v050-race-timing (OT) and main 28a1410 both change doc/markdown/blocks.go and the race tests; the second to merge resolves the conflict.
5. Re-check the draft's claims against main at that time. Review status in it came from DECISIONS.md and TASKS.md, not a re-check.
6. Gate before any tag: every commit since radlib v0.4.0 and radui v0.3.0 reviewed, clean `go test -race ./...` on main, apicompat clean, Josh's explicit yes. Remove the committed test binaries (zstd.test, svg.test, cascade.test) before tagging (listed in OT notes).
7. Still open from the handoff: no build.go pins the AppImage runtime checksum, and `release` has never run against the real server.
