# Changelog

All notable changes to radlib-go. Full notes for each release are in `release/vX.Y.Z-notes.md`. Versions follow semantic versioning; the tag is `vX.Y.Z`.

## Unreleased (v2.1)

- storage/kv: a bucket that has used the new Bucket.NextSequence is stored in a form kv 2.0 does not read: 2.0 opens the file, but that bucket reports a CorruptError, DeleteBucket on it fails and DB.Check fails for the whole file. Files whose buckets never used NextSequence are unchanged (#499).

## v1.3.0 (2026-12-16)

Formerly planned as v1.2.1; renamed because the release adds API on the radui-go side. radlib-go itself adds no exported API: bug hunt 3 (#229-#296) and bug hunt 4 (#299-#327) fixes, the LZMA encoder fix (#328, high severity), hardening limits and a few behaviour changes. See [release/v1.3.0-notes.md](release/v1.3.0-notes.md). Real-machine checks #185, #50, #49 were not run (Josh: assume good) and are untested. #51 and #15 were moved off v1.3.0.

## v1.2.0 (2026-12-14)

Rollback point before 1.2.1. Includes the former v1.1.1 checks (no v1.1.1 tag). New API, fixes and behaviour changes: see [release/v1.2.0-notes.md](release/v1.2.0-notes.md). Real-machine checks still open (#185, #50, #49, #51, #15) moved to v1.2.1.

## v1.1.0 (2026-12-13)

See [release/v1.1.0-notes.md](release/v1.1.0-notes.md).

## v1.0.1, v1.0.0 and earlier

See the `release/` notes and the closed milestones.
