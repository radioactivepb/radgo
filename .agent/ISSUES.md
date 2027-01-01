# Items to verify

At setup, three issues remained open in the v1.3.3 milestone.

- [#801](https://git.radon.win/radon/radgo/issues/801) covers RADV VP9 10-bit interframes.
- [#706](https://git.radon.win/radon/radgo/issues/706) covers system video decoding.
- [#707](https://git.radon.win/radon/radgo/issues/707) covers GPU drawing of decoded frames.

Compare their acceptance criteria with [PR #825](https://git.radon.win/radon/radgo/pulls/825)
and the [hardware test guide](../radlib/video/internal/vkvideo/HARDWARE_TESTS.md)
before classifying them as regressions or closing them.

The mirror job failed on c1450eb. Check Forgejo Actions for the current
result. Preserve the [mirror safeguards](../scripts/mirror-github.sh).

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
- Check that the Forgejo bench job can push its `bench-data` branch.
- Some review reports may exist only in the old project folder, not under
  `archive/reviews/`.
