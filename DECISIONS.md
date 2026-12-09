# Decisions: radlib-go

One dated line per decision: who decided and why. Add a line when a decision is made; do not reopen one without new evidence (say so in your handoff). Only decisions already written in PLAN.md, API.md or the project handoff are recorded here, with where to find them. Kept next to [PLAN.md](PLAN.md); radui-go has the same file.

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

## radlib-go specific

- 2026-12-08, lead PM: cad/dwg removed from radlib-go because it was derived from LibreDWG (GPL) notes, so not clean-room. Any DWG work is a clean-room rewrite from the ODA specification only, by a session that never saw LibreDWG or Print2CAD's DWG notes; every structure is cited in `cad/dwg/PROVENANCE.md`. (PLAN.md "Clean-room cad/dwg writer: brief", handoff section 7.)
- 2026-12-08, coordinator for Josh: cookiejar treats an empty last `Domain=` as host-only (RFC 6265bis 5.6.3, Chromium); the HTTP cache gets optional partitioning (`WithPartition`). (PLAN.md, cookiejar and httpcache notes.)
- 2026-12-08, lead PM: app/update is not adopted on Windows by any app until Josh's run of its test binary passes. (PLAN.md "app/update on Windows".)
- 2026-12-08, Josh: no package removals; the library is a wealth of tools, and app PRs add only what the app uses. (PLAN.md, 0347880, 4d56e31.)
- 2026-12-08 9:21 PM CT, lead PM: Vulkan loading by a fake-cgo shim with conditions; details in PLAN.md "GPU: permanent loader plan" (pending decisions with Josh).
- 2026-12-08 to 12-09: `app/build` is orchestration only. It drives `go build` and never replaces it; not built on purpose: watch mode, plugins, a standalone CLI, a CI workflow generator. v2 replaced the `Exe` type with one `*Step` type and `release` refuses to tag from an untagged or dirty tree without `-Dversion`. Uploads refuse plain http except localhost. (handoff section 2.)
- 2026-12-08: the JS engine's performance goal is within 3x of Node.js with its JIT off on four standard benchmarks, secondary to test262 conformance; open for Josh to change. (handoff section 1, PLAN.md.)
- 2026-12-08: the repo-survey candidates (RadTerm vt/unidata/shell, gurl socks/netrc/glob/ftp/ldap/mail, radlux calc/fuzzy/ai, radlink vcard) are not folded in until Josh picks; radlux fuzzy and gurl glob go into the existing sketch/fuzzy and sketch/glob. (handoff sections 1 and 7.)
- 2026-12-08: API sketches (`sketch/*`) are design stubs, not merge material; each is recorded in PLAN.md as a planned item. Before adding a PLAN.md item, check for an open branch or PR that covers it. (handoff sections 7 and 8.)
- 2026-12-08: `textenc.EncodeFile` really writes UTF-16 for files; its HTML error mode can write `&#NNNN;` into files, so its doc must warn (open item). (handoff section 3 and 5.)
