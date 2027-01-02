# Items to verify

The live list is the [tracker](https://git.radon.win/radon/radgo/issues).
Checked on 2027-01-01 (CT):

- #801, #706 and #707 are closed; they were released in 1.3.3
  ([PR #825](https://git.radon.win/radon/radgo/pulls/825)).
- [#784](https://git.radon.win/radon/radgo/issues/784) is closed. To check
  terminal resizing, run `CGO_ENABLED=0 go test -count=1 ./radlib/text/vt`
  without `-short`, and RadTerm's `./internal/resizetest` with both modules
  in a temporary workspace (`RADTERM_STRESS=1` for its long tests).
- Apple Terminal on macOS 27 keeps copies of a prompt that is drawn during a
  drag. The cause is unknown, so LiveResize waits there (#118).
- macOS refuses to record another program's sound without a question if the
  app that started the program lacks NSAudioCaptureUsageDescription (#723).
- Forgejo's runner stops every job at 3 hours and has 64 GB for all jobs
  together: keep `-p=4` in ci.yml, and nightly fuzzing in parts.
- The GitHub copy failed from 2026-12-28 to 2026-12-31: a new author address
  was missing in the private mailmap. It works again. On "still in a
  commit's author" look for a new address first.
- Go bug [golang/go#81238](https://github.com/golang/go/issues/81238): on
  machines with AMX a nil pointer fault that is recovered can still crash the
  program. go1.26.12 has it. Move the toolchain in go.mod once a release
  fixes it; until then tests must not provoke such a fault.

## Older notes, not checked since

From the former plan and handoff (noted 2026-12-19 to 2026-12-26). Verify
before acting.

- Never confirmed on real machines, open in the old trackers: radlib #563,
  #564; radui #322, #324, #326.
- Noted, not filed: the debouncer reports a temp-file save to a new path as
  Write (documented); radlib #569 turns a swap via a temp name into two
  Creates; Unity backend with two Entries and one DesktopID; the Windows
  launcher does not re-send on TaskbarButtonCreated; Windows printer names of
  32 or more characters leave DEVMODE empty; media/tags does not update
  saio/iloc and Ogg Skeleton offsets when data moves; on Windows sys/proc may
  send CTRL_BREAK to a reused PID. Also DocView pinch and X11 touch.
- The bench job no longer pushes to `bench-data` (#791).
- Some review reports may exist only in the old project folder, not under
  `archive/reviews/`.
