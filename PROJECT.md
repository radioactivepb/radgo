# Project rules

These rules are permanent: they apply to radgo (RadLib and RadUI) now and in later versions. The two old repos carried the same file. The dated decisions behind each rule are in [.agent/DECISIONS.md](.agent/DECISIONS.md), and day-to-day state is in [.agent/HANDOFF.md](.agent/HANDOFF.md).

- **32-bit and 64-bit** (Josh, 2026-12-11 5:43 PM CT, reversing the 64-bit-only rule of earlier that day: "there is 32 bit stuff we need for ffi"). 386 and other 32-bit targets are supported. `GOARCH=386` build and `go test -short` must pass for 1.0 and every later release; CI and the release checks include them.
- **Desktop only** (Josh, 2026-12-11, said "until 2.0", which was the old 2.0.0, now radgo 0.2.0; the decision records state the rule with no end date). A distant stretch goal is a Go application framework built on radlib and radui. Nobody builds toward it now. Where it costs nothing, API choices keep that option open.
- **Library first.** [docs/library-first.md](docs/library-first.md) says what belongs in radgo and what stays in an app.
- **Go without cgo.** Pure Go, built with `CGO_ENABLED=0`.
- **MIT licence**, "Copyright (c) 2026 RadioactivePb".
- **Delete merged branches** (Josh, 2026-12-11 about 6 PM CT; server storage is low). Delete a branch on the server as soon as it is merged, in both repos, including branches from app teams' PRs.
- **Track all work in Forgejo issues and milestones** (Josh, 2026-12-11 about 6:10 PM CT). Every piece of work, by every lead and worker, has an issue or milestone item kept current, so Josh can check progress there without asking.
- **App projects contribute by PR** (Josh, 2026-12-11 5:20 PM CT). RadTerm and other app projects send library pieces to radlib/radui as PRs. Never copy code from app repos; wait for their PRs and review them. Leads work closely with the RadTerm lead through PRs and issues in each other's repos.
