# Changelog

All notable changes to radlib-go. Full notes for each release are in `release/vX.Y.Z-notes.md`. Versions follow semantic versioning; the tag is `vX.Y.Z`.

## Unreleased (v2.1)

- app/build: Builder.App now embeds Windows resources (icon, version information, manifest) in Windows programs by writing zz_appbuild_windows_ARCH.syso into the main package's directory; add it to .gitignore (an untracked file marks the build as modified in its VCS information), or set the new AppSpec.NoWindowsResources to keep the 2.0 behaviour. An AppSpec.Icon func is now also called at 20, 24 and 40 pixels (#495).
- storage/kv: a bucket that has used the new Bucket.NextSequence is stored in a form kv before 2.0.1 does not read (2.0.1 reads it, #538): 2.0.0 opens the file, but that bucket reports a CorruptError, DeleteBucket on it fails and DB.Check fails for the whole file. Files whose buckets never used NextSequence are unchanged (#499).
- doc/markdown: with TaskLists, a list item starting with an escaped or entity-written bracket (`\[x] a`, `&#91;x] a`) is no longer read as a task item; it is text, as in cmark-gfm (#514).

## Unreleased (2.0.1)

- `storage/kv`: a file written by kv 2.1 opens again: 2.0.x reads the 16-byte catalog entry of a bucket that used `NextSequence` (root page and sequence) and keeps the sequence when it rewrites the entry, so the file goes back to 2.1 intact (#538).

- `sys/fswatch`: on macOS and the BSDs (kqueue), a directory renamed or moved below an `AddRecursive` root no longer stays watched under its old name: the watches of the old name and of everything below it end (no descriptor leak, no later REMOVE under the old name or from outside the tree) and the new name is watched afresh. A deleted directory is still reported with what was in it (#564).

- `sys/fswatch`: on Windows, opening a directory that fails for a moment with a sharing violation (a virus scanner or the indexer holding a just-renamed directory) or access denied (a directory being deleted) is tried again for about 150 ms before it is reported on `Errors`, on both the native and the polling backend (#563).

- `sys/fileop`: the Windows rule for an absolute link target no longer asks the host's `filepath.VolumeName`, so a target such as `1:foo` (no drive is named "1:") is relative on Windows as everywhere else, and TestIssue455RootTarget passes on Windows (#562).

## v2.0.0 (2026-12-18)

New major version: the module path is `git.radon.win/radon/radlib-go/v2`, so every import changes. Locked API breaks (listed in [api-breaks.txt](api-breaks.txt)): `sys/notify` and `sys/tray` `New(ctx, *Options)` (#192), `text/atom` renamed `text/intern` (#195), `RecommendedCallTimeout` renamed `DefaultCallTimeout` with a 25 s default bound (#222); apicompat against v1.3.0 reports 0 failing. Also: 10 new experimental packages (net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo, text/vt, text/vt/keys, encoding/ics, sys/trash), the 2.0 bug-hunt fixes (#329-#463) and the Dec 18 bug dive fixes (#522-#533, #536), and behaviour changes listed in the notes. See [release/v2.0.0-notes.md](release/v2.0.0-notes.md). The real-machine smoke kit passed on macOS arm64 and Windows 11 x64 (Dec 17); Windows 11 arm64, Fedora KDE Wayland and Raspberry Pi 5 were not run before the tag (Josh) and are untested. Fixes go out as 2.0.x.

## v1.3.0 (2026-12-16)

Formerly planned as v1.2.1; renamed because the release adds API on the radui-go side. radlib-go itself adds no exported API: bug hunt 3 (#229-#296) and bug hunt 4 (#299-#327) fixes, the LZMA encoder fix (#328, high severity), hardening limits and a few behaviour changes. See [release/v1.3.0-notes.md](release/v1.3.0-notes.md). Real-machine checks #185, #50, #49 were not run (Josh: assume good) and are untested. #51 and #15 were moved off v1.3.0.

## v1.2.0 (2026-12-14)

Rollback point before 1.2.1. Includes the former v1.1.1 checks (no v1.1.1 tag). New API, fixes and behaviour changes: see [release/v1.2.0-notes.md](release/v1.2.0-notes.md). Real-machine checks still open (#185, #50, #49, #51, #15) moved to v1.2.1.

## v1.1.0 (2026-12-13)

See [release/v1.1.0-notes.md](release/v1.1.0-notes.md).

## v1.0.1, v1.0.0 and earlier

See the `release/` notes and the closed milestones.
