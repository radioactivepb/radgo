# Changelog

All notable changes to radui-go. Full notes for each release are in `release/vX.Y.Z-notes.md`. Versions follow semantic versioning; the tag is `vX.Y.Z`.

## Unreleased (2.1)

- a11y: Windows screen-reader support (#51, Experimental): `Open` on Windows serves the tree to UI Automation (Narrator, NVDA) through a provider written in Go without cgo. Needs `Options.Native` (the HWND). Not yet checked on a Windows PC; the checks are on #51.

## v1.3.0 (2026-12-16)

Requires radlib-go v1.3.0. Adds `CodeEditor.Find`, `ReplaceAll` and `a11y.TextLine.XStart`; CodeEditor big-file support (#115); bug hunt 3 fixes (#137-#170, #157 only partly fixed) and bug hunt 4 fixes (#168, #172-#178). Real-machine checks still open: #94, #61, #81, #109, #85. See [release/v1.3.0-notes.md](release/v1.3.0-notes.md).

## v1.2.0 (2026-12-14)

Rollback point before 1.2.1. Requires radlib-go v1.2.0. Includes the former v1.1.1 checks (no v1.1.1 tag). See [release/v1.2.0-notes.md](release/v1.2.0-notes.md). Real-machine checks still open (#94, #61, #81, #109, #85) moved to v1.2.1.

## v1.1.0 (2026-12-13)

See [release/v1.1.0-notes.md](release/v1.1.0-notes.md).

## v1.0.1, v1.0.0 and earlier

See the `release/` notes and the closed milestones.
