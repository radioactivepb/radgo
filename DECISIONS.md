# Decisions: radui-go

One dated line per decision: who decided and why. Add a line when a decision is made; do not reopen one without new evidence (say so in your handoff). Only decisions already written in PLAN.md, API.md or the project handoff are recorded here, with where to find them. Kept next to [PLAN.md](PLAN.md); radlib-go has the same file.

## Rules for the whole project (both libraries)

- 2026-12-07, Josh: no cgo to build, no outside dependencies; only the Go standard library and radlib-go. (README "Rules", PLAN.md.)
- 2026-12-09, Josh: cgo may be used in tests (for example `-race`), but nothing may need it to build. Builds and releases are `CGO_ENABLED=0`. (radui-go PLAN.md "Ground rules".)
- 2026-12-07, Josh: if the Go standard library has it, use it; build only what it lacks, and extend it through its own interfaces (wrappers such as `http.CookieJar` or `RoundTripper`). (API.md, PLAN.md.)
- 2026-12-07, Josh: TLS is `crypto/tls` from the standard library; no custom TLS 1.3. (Project notes; PLAN.md networking section.)
- 2026-12-07, Josh: general-purpose code goes in radlib-go and radui-go imports it. radlib-go keeps every reusable engine piece; niton keeps only the browser app (lead PM, 2026-12-08 6:10 PM CT). (PLAN.md.)
- 2026-12-08 9:31 PM CT, Josh via the lead PM: documentation is a merge gate in both libraries (package doc with quick start, godoc on every export, runnable Examples, self-contained docs, top-level guide). Restated 10:50 PM CT. Reviewers reject undocumented or context-dependent interfaces. (PLAN.md "Documentation gate".)
- 2026-12-08, Josh: correctness first. API gaps are fine; wrong behaviour is not. A package not checked against a reference is marked Experimental (`# Status` section in its package doc plus a README mark). (API.md "Stability", PLAN.md.)
- 2026-12-08 4:55 PM CT, lead PM: every code change goes to a branch, gets an independent review, then the Library Manager merges it. Builders do not push code to main; only PLAN.md updates go straight to main. (PLAN.md "Review then merge".)
- 2026-12-09 12:20 AM CT, reviewer: no tag until every commit since the last tag has been reviewed. Why: v0.4.0 and v0.3.0 were tagged with unreviewed commits from other sessions. Other projects push to branches, never main; the reviewer merges. (PLAN.md "Reviewer notes", handoff-2026-12-09.md.)
- 2026-12-09, Josh via the lead PM: `go test -race` on linux/amd64 is a merge gate, and a tag needs a clean `go test -race ./...` on main. (radui-go PLAN.md "Ground rules".)
- 2026-12-09 5:49 AM CT, lead PM: major.minor match across radlib-go and radui-go (patch numbers are independent). Strict semver from v0.5.0: patches never change API, and a breaking change is listed in api-breaks.txt and the release note and waits for the next minor. Pending Josh's word for v0.5.0 as the first matched pair. (PLAN.md "Versioning policy".)
- 2026-12-09 5:18 AM CT, Josh via the lead PM: bugs and removing Experimental labels come before large features; huge browser features (JS engine, GPU renderer, web/dom, web/layout, CSS engine) stay paused. Work order: read in, bugs, minor, major, features. (PLAN.md "Priorities", handoff-2026-12-09.md.)
- 2026-12-08, Josh: zero values and nil options keep their meaning forever; add rather than change; replace an API with a `// Deprecated:` note. (API.md "Compatibility and deprecation".)
- 2026-12-09, Josh (confirmed): Print2CAD and MentorSoft are completely out of this project's scope; do not work on them at all. His words to his personal agent at 6:59 AM CT, relayed by the lead: "I did remove them. It's just the rad libraries now." Plans that existed only for those apps (pins, switch-overs, their releases and waiting-board rows) were removed from PLAN.md and the ready briefs; older review notes stay as records. Their branches (`feat/scan`, `release/v0.4`, `rv/mentorsoft-sys`) are left untouched until Josh decides to keep or delete them.

## radui-go specific

- 2026-12-08 11:49 PM CT, Josh's RadPad testing: `TextArea` Tab inserts a tab by default and Shift+Tab outdents (also on multi-line selections); Esc then Tab moves focus; `SetIndent("")` restores focus-moving. This affects every multi-line field, forms included. (handoff section 4.)
- 2026-12-08 10:55 PM CT, review of Josh's todo: the Run/Step loop sketch is rejected as written (it used names that do not exist, `window.App.Poll` is an iterator and a bool loop loses `Root.Deadline()` pacing, it dropped `Frame` errors, and it was single-window). Plan: extend `widget.Run` with options (`RunOptions`, nil for defaults) plus a one-root `Root.Step(ev) error` for apps that own their loop, using concrete types. (PLAN.md "Verdicts on Josh's logic".)
- 2026-12-08, same review: shortcuts use a single `Primary+` token resolved once in `window`, no separate `Mod+`; the Mac exceptions such as Control+Tab stay explicit. (PLAN.md, Josh's review list.)
- 2026-12-08, same review: the stale `*gfx.Surface` image cache is fixed (content hash or opt-in cache), not only documented. The pdfcanvas `ActualText` fix uses the smallest larger cluster in the run, else `run.End` (the proposed LTR-only fix was not enough). The Windows `file://` URI also needs the leading slash before the drive letter. (PLAN.md "Verdicts".)
- 2026-12-08, Josh's rule for `a11y`: crash guards for `Properties.Set`, `indexInParent` and darwin class lookup; `a11y.Open` takes `*Options`; `RADUI_A11Y` parsing matches across platforms. (PLAN.md review list.)
- 2026-12-08: Windows is a native backend (experimental, unverified until Josh runs examples/widgets on real Windows); macOS stays Experimental until run on a Mac (stuck-menu, submenu and Cmd+W fixes are untested there). (PLAN.md, README.)
- 2026-12-08 to 12-09: `window.Options.HandleCloseKey` sends Cmd+W to the app, so an app must close the window when Cmd+W has nothing left to close. (handoff, RadPad Cmd+W section; documented in `HandleCloseKey`.)
- 2026-12-08: the GPU renderer is reopened for the browser but waits (paused 2026-12-09 with the other huge browser features). (PLAN.md.)
