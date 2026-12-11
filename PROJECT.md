# Project rules

These rules are permanent: they apply to radlib-go and radui-go now and in later versions. Both repos have the same file. The dated decisions behind each rule are in DECISIONS.md, and day-to-day state is in HANDOFF.md.

- **64-bit only** (Josh, 2026-12-11). radlib and radui support 64-bit targets only. 32-bit (386, arm, mips) is not a supported target. A failure that shows up only on 32-bit, whether a build failure or a crash, blocks nothing, 1.0 included. CI and release checks have no 32-bit step.
- **Desktop only until 2.0** (Josh, 2026-12-11). A distant stretch goal is a Go application framework built on radlib and radui. Nobody builds toward it now. Where it costs nothing, API choices keep that option open.
- **Go without cgo.** Pure Go, built with `CGO_ENABLED=0`.
- **MIT licence**, "Copyright (c) 2026 Joshua Casady".
