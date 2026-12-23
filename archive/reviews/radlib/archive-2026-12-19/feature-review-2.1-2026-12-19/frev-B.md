# 2.1 feature review, frev-B (Dec 19 2026)

Reviewer: engineer-reviewer on Fable 5.2, medium effort. Repo radlib-go, base origin/v2.1, detached worktree (removed). Linux amd64 box; `GOARCH=386` tests and `GOOS=windows`/`GOOS=darwin` vet only, no real Windows or Mac.

Overall verdict: **Changes required** for media/tags (#477), sys/proc (#484) and math/geom (#485). The other four are OK.

| Feature | Verdict | Issues filed |
|---|---|---|
| #477 media/tags (reading) | Findings | #546 HIGH, #547 HIGH |
| #478 + #541 net/download | OK | none |
| #481 text/textenc Detect | OK | none |
| #483 unicode/emoji | OK | none |
| #484 sys/proc | Findings | #548 MEDIUM, #549 MEDIUM |
| #485 math/geom | Findings | #550 HIGH |
| #488 app/cron | OK | none |

## #477 media/tags (reading; write*.go skipped)

Verdict: findings.

Issues filed:
- **#546 HIGH**: `vorbis.go:18-22`, a Vorbis comment vendor length of 2^31 or more goes negative as `int` on 32-bit and panics (`slice bounds out of range [-2147483628:]`). Proved with a 24-byte FLAC under GOARCH=386.
- **#547 HIGH**: the key string is rebuilt per value and not charged to the budget. ID3v2 TXXX (`id3.go`, `"TXXX:"+desc` in the loop): a 72 KB file keeps 281 MiB. Matroska nested SimpleTag (`matroska.go`, `walk`, `prefix + "/" + name`): quadratic time, 629 KiB takes 5.2 s; empty children are not counted by MaxFields.

LOW / NIT:
- `ape.go:27,33,41`: a damaged APEv2 footer (bad size or item count) fails the whole Read with ErrFormat; the package doc says a damaged tag is skipped. Fix: return `end, nil` and skip the tag.
- `mp4.go` mvhd, `ogg.go` lastGranule, via `media.ToDuration`: a crafted 64-bit duration or granule overflows to a negative or garbage `Tags.Duration`. Fix: clamp in tags (or saturate in ToDuration).
- `id3.go` `latin1` and `decodeID3`: a Latin-1 or UTF-16 frame is decoded through a `[]rune` (4 bytes per input byte, transient) and the result is not charged; worst case a few times MaxBytes. Fix: decode straight into a strings.Builder and spend the output size.
- `matroska.go` `walk`: the `maxDepth` check has no test (replacing it with `if false` leaves the suite green). Add a test with 17 nested SimpleTags.

Checked and fine: budget accounting for reads, zlib frames and base64; MP4 box sizes (0, 1, 64-bit); EBML vint and SeekHead handling; Ogg packet assembly; MP3 header and Xing/VBRI offsets; FLAC block walk. Existing tests pass on amd64 and 386.

## #478 net/download, with the Reader from #541

Verdict: OK. No HIGH or MEDIUM finding.

LOW / NIT:
- `download.go` `run`: the backoff resets whenever an attempt wrote data (documented), so a server that sends one byte per attempt and drops, or that alternates a partial 200 with a wrong 206, keeps a download retrying until ctx ends or MaxSize is reached. Fix, if wanted: an overall cap on attempts or on restarts from zero.
- `download.go` `run`: when `openPart`/`takeOver` fails before the first attempt, a newly created empty ".part" file is left behind (the doc says an empty one is removed).

Checked and fine: resume with If-Range and the 200/206/416 paths; validator file parsing and symlink refusals; lock then same-file check; MaxSize with and without Content-Length; ToDir naming, SafeName (device names, bidi controls, length), ParseDisposition; Reader block cache, single-flight fetch, waiter retry after another caller's cancel, Close during a fetch, Seek overflow, ErrChanged/ErrNoRange. Mutations of the If-Range header, the Content-Range check and the Reader size check each fail the suite. Tests use httptest on loopback and temp dirs only.

## #481 text/textenc Detect

Verdict: OK.

Checked: BOM, UTF-16 without BOM, binary, ASCII/ISO-2022-JP, UTF-8 prefix rules, `nonASCIILines` budget cut, line-ending counts. FuzzDetect ran 20 s (800k execs) clean. A mutation of the binary check fails the suite.

Not covered: the statistical quality of the legacy models in `detect_legacy.go` (read for structure only, not re-measured against a corpus).

## #483 unicode/emoji

Verdict: OK.

Checked: data loading, tone variants, shortcode replacement (linear, 64-byte cap), `IsPossible` (256-byte cap, tag sequences), ReadAnnotations limits (bytes, lines, line length), search, the per-locale annotations subpackage and its parent chain. A mutation in ReplaceShortcodes fails the suite.

Not covered: the generated tables against the Unicode and CLDR source files; `gen.go`.

## #484 sys/proc

Verdict: findings.

Issues filed:
- **#548 MEDIUM**: `group_unix.go` `members` matches on process group ID for as long as the Group lives. After the head is reaped and its PID reused by a new group leader, `Stop` and `Kill` signal that unrelated group. Proved on Linux by steering PIDs with `ns_last_pid`.
- **#549 MEDIUM** (by code reading, not run on a Mac or Windows): `EndTree` and `WaitExit` do not refuse pid 0 or negative pids. On macOS `find(0)` succeeds through `kill(0, 0)`, the tree of pid 0 is every process, and `sendSignal` reaches `kill(0, sig)`. On Windows the tree of pid 0 includes System.

LOW / NIT:
- Linux start times have 10 ms resolution, so a PID reused within one clock tick has the same ident and passes `stillSame` (seen while writing the #548 probe; noted in #548).
- `proc_darwin.go` `procArgs`: allocates a KERN_ARGMAX buffer (about 1 MiB) for every process on every List. Fix: reuse one buffer per listing.
- `proc.go` `Descendants`: the start-time check drops a child that is older than its current parent, which is also true of orphans adopted by a subreaper that started after them. Fix: document it, or apply the check on Windows only.

Checked and fine on Linux: /proc parsing and caps, pidfd signalling, group stop with grace, escapees and orphans, WaitExit. A mutation of `stillSame` fails the suite. Tests start only their own helper processes.

Not covered: macOS and Windows behaviour at run time (struct offsets, job objects, WM_CLOSE); they vet clean and the package Status says they are untested.

## #485 math/geom

Verdict: findings.

Issue filed:
- **#550 HIGH**: `rtree.go` `splitNode` compares areas and margins that are +Inf or NaN for finite boxes with large extents. 40 inserts of a box spanning ±1e200 leave 6 entries (Len says 40); a box 2e308 wide panics in `splitNode`.

LOW / NIT:
- `arc.go` `Cubics`: for |Sweep| over 16384 quarter turns the segment count is capped, so each cubic spans more than 90° and the curve is wrong without an error. Fix: reduce Sweep modulo 2π past one full turn, or return nothing.

Checked and fine: Orient2D and InCircle filters and exact paths (a mutation that always trusts the filter fails the suite), segment intersection, ring winding and orientation, convex hull, both simplifiers and their work limits, Bézier and arc bounds, length and nearest, root finder, path flattening, R-tree bulk load, delete with reinsertion, search and nearest.

Not covered: `affine.go` and `point.go` in detail; agreement of the matrix convention with image/gfx and doc/pdf.

## #488 app/cron

Verdict: OK.

LOW / NIT:
- `scheduler.go` `dueLocked`, CatchUpSkip: when several runs were missed and the latest is within Grace, the earlier ones are dropped without an OnSkip call. The doc reads as if every dropped run is reported once. Fix: call OnSkip for the latest dropped one, or say so in the doc.

Checked and fine: parser (ranges, steps, names, 0 and 7 for Sunday, never-matching specs), Next and Prev around DST. A probe over 8 zones and 16 specs (38,400 random times, including Lord_Howe, Apia, St_Johns, Casablanca) found Next strictly after t, Prev(Next(t)+1ns) == Next(t) and no run between. Scheduler locking, wake on Add/Remove, queue and catch-up policies, shutdown wait. Tests pass with -race and on 386; three mutations (day rule, fall-back rule, grace) each fail the suite.

## Gates run

- `go test -short` on all seven packages: pass. `net/download` also without -short: pass.
- `GOARCH=386 go test -short ./app/cron/`: pass. `GOARCH=386 go vet` on the other six: clean.
- `CGO_ENABLED=1 go test -race -short ./app/cron/`: pass.
- `GOOS=windows go vet` on all seven and `GOOS=darwin go vet` on net/download and sys/proc: clean.

## Not covered overall

- No run on Windows or macOS.
- -race only on app/cron.
- API additivity against 2.0 (`internal/apicompat`) was not run; all seven are new packages or, for textenc, new symbols only.
- media/tags writing (#540), by instruction.
