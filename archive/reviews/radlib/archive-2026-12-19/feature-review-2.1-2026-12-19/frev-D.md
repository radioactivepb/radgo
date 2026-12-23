# 2.1 feature review, frev-D (engineer-reviewer, Fable 5.2 medium)

Date: Dec 19 2026. Repo radlib-go, tree origin/v2.1 at 7282d403, diffed against v2.0.0. Detached worktree /root/wt-frev-D, removed when done; probe tests lived only there and nothing was pushed.

Verdict: **Approve with two Should-fix issues filed** (#555, #556). No blockers.

## Checks run on all eight features
- `go test -short` on sys/sysinfo, app/update, sys/pty, doc/markdown, encoding/ics, net/mdns, net/ssh, net/socks, text/linkify, internal/autolink: all ok.
- `GOOS=windows go vet`, `GOOS=darwin go vet`, `GOARCH=386 go vet` on the same packages: clean.
- `GOARCH=386 go test -short` on encoding/ics, sys/sysinfo, text/linkify, internal/autolink, net/socks: ok.
- `go test -race -short` on net/socks, app/update, internal/autolink: ok.
- `gofmt -l` on the packages: empty. `go run ./internal/apicompat -only-breaks`: 0 failing, 243 compatible.
- Mutation checks (one key line changed, tests rerun): 10 of 12 mutants were caught. See each feature below.

## Issues filed
| Issue | Severity | Feature | Summary |
| --- | --- | --- | --- |
| #555 | MEDIUM | #516 | net/mdns Responder answers unicast (QU and legacy) queries from any source address: off-link information leak, and a 31-byte query got an 8429-byte unicast reply (x271) in the probe. |
| #556 | MEDIUM | #537 | text/linkify with BareDomains can start a link inside a UTF-8 rune ("a_é.com" gives text "\xa9.com"), so text and URL are invalid UTF-8. |

## #507 sys/sysinfo: OK
- Read all of parse.go, linux.go, windows.go, darwin.go, sysinfo.go. Checked the Windows struct offsets (MEMORYSTATUSEX, SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION, DISK_PERFORMANCE, MIB_IF_ROW2 at 1352 bytes) and the macOS ones (vm_statistics64, if_msghdr2, if_data64, loadavg, xsw_usage) against the SDK layouts by hand: they match.
- Bounds on file size, entry counts and CPU state totals are in place. Mutation: removing the CPU state cap fails a test.
- Status is Experimental and says Windows and macOS have never run. Correct.
- No findings.

## #509 app/update Checker: OK
- Read checker.go and the install.go change (apply with keep, linkOrCopy). Walked Apply, Start, Healthy, Rollback and forget through: first install, install over a pending trial, crash between save and swap, missing previous copy, changed previous copy.
- Mutations on the MaxStarts comparison and on Rollback's Skipped were both caught (5 and 4 failing tests).
- Hunter's item 3 (docs): **confirmed, stays LOW**. `checker.go:125` does say save must have written the state when it returns, but there is no Checker example, and the README does not say that app/settings' default SaveDelay (500 ms) breaks that. Fix: add an ExampleChecker that calls `store.Save()` (or uses a negative SaveDelay) in the save function.

## #513 sys/pty ConPTY: OK (code read only)
- Read pty_windows.go fully: pipe and pseudo console lifetimes, the three relay goroutines, error paths in start, the owner-only named pipe, the attribute list in LocalAlloc memory, COORD packing, the environment block. `win32.Proc.Call` has `go:uintptrescapes`, so the pointer arguments are safe.
- Nothing was run: no Windows machine or Wine here. The package Status says the backend is untested. Correct.
- No findings.

## #514 doc/markdown FromHTML: OK
- Read the first 420 lines of fromhtml.go (options, limits, block conversion, KeepUnknown tag writing). The rest of fromhtml.go and mdwrite.go were checked by behaviour, not line by line.
- Hostile input: 15 adversarial documents (deep block quotes and lists, 300x300 and 100000-column tables, 2.4 MB of markup characters, nested emphasis, 100000 links, 3.4 MB of white space), each with and without KeepUnknown. All linear, the slowest 0.6 s for 2.6 MB.
- Round trip: 13 hand-written documents converted and rendered back with ToHTML. Output matched the source structure (list starts, nested code blocks, escapes of "1.", "#", "-", "+", ">", "===", table pipes, task lists, link destinations with spaces and parentheses, backtick runs).
- FuzzFromHTML for 45 s (215000 execs): no failure.
- No findings.

## #515 encoding/ics recurrence (with #542): OK, two LOW
- Read rrule.go, rrule_iter.go, recur.go and vtimezone.go fully.
- Hostile input: `FREQ=SECONDLY` with an open window ends at MaxOccurrences in 0.11 s. `FREQ=SECONDLY;COUNT=2147483647` from 1970 with a 2026 window ends with ErrTooLarge in 1.4 s (default MaxSteps, zoned start). Acceptable.
- Mutation: dropping the "time does not exist" check fails 2 tests. Dropping the `k <= s.last` duplicate check in recurSet.next survives; it only matters for the BYSECOND=60 case below, so no test reaches it.
- LOW 1: `rrule_iter.go:251`. BYSECOND=60 is added as second 60, which is the next minute's second 0. `FREQ=MINUTELY;BYSECOND=0,60;COUNT=4` yields 3 instances: the duplicate time is counted toward COUNT and then removed by the set. Fix: reject or drop 60 (RFC 5545 allows it only for leap seconds), or do not count a time equal to the previous one.
- LOW 2: `vtimezone.go:365`. The TZif abbreviation index is one byte, but up to 255 types with 17-byte names can make the name table 4 KB. A VTIMEZONE with more than about 15 long distinct TZNAMEs gets wrong or empty zone abbreviations (probe: 40 observances named ZONENAMELONG0000 to 0039 gave "", "0" and "8"). Offsets stay right. Hostile input only. Fix: return an error, or fall back to the numeric name, when the name table passes 255 bytes.

## #516 net/mdns DNS-SD (with #545): findings
- Read wire.go, transport.go, dnssd.go, mdns.go and the socket option files fully.
- Filed #555 (MEDIUM), see the table.
- Parser bounds hold: questions, records, TXT strings, addresses, name length and compression jumps. Mutation: removing the Browse instance cap fails a test. Removing the compression jump limit makes the tests hang instead of fail, so that limit has no direct test with a short timeout.
- Hunter's item 1 (UnregisterService removes a plain Register of the same host): **confirmed by reading `dnssd.go:723`, stays LOW**.
- Hunter's item 2 (stale Addrs in the returned Service): **confirmed by reading `dnssd.go:488`, stays LOW**.
- LOW 3: `dnssd.go:473` with `wire.go:255`. Service.Host is not checked. A host label over 63 bytes is silently left out by appendName, so "longlabel.local" is probed and published as "local". The total name length (instance + type + a caller's Domain) is not checked against 255 either. Fix: validate Host and the full name in prepare.
- LOW 4: `dnssd.go:1004`. ResolveService returns IPv6 link-local addresses without a zone, because the reader drops the receiving interface. Such an address cannot be dialled. Fix: document it, or record the interface and set the zone.
- LOW 5: `wire.go:336` and `dnssd.go:919`. Messages are built up to 8972 bytes whatever the interface MTU, and Browse's known-answer list is cut silently with no TC bit. With many instances this relies on IP fragmentation. Fix: cap at the usual 1500-byte MTU payload unless one record needs more.
- Not looked at again: the host-claim concurrency of #545 beyond one read (it has been reviewed twice and has 6 tests).

## #517 net/ssh forwarding, jump hosts, config: OK, one LOW
- Read forward.go, config.go, the client.go change and net/socks server.go fully. Checked: the global request lock and late replies, Listener close against acceptOpen, the pending window (64 connections x 64 KiB), deadline contexts, DialHost ownership of jump clients on every error path, Include nesting and conditions, ProxyJump parsing, SOCKS request bounds.
- Mutations: pending-connection cap, window growth on Accept, first-value-wins in Lookup, and the SOCKS command check were all caught.
- LOW 6: `config.go:107`. An Include pattern that matches a directory (for example `Include config.d/*` with a subfolder) makes LoadConfig fail with a read error. Fix: skip entries that are not regular files.
- Status note in the package doc says the new parts are tested against an in-process server only. Correct.

## #537 text/linkify finder in internal/autolink: findings
- `go list -deps ./doc/markdown` no longer has net/psl or net/idna, as the issue asks.
- Read internal/autolink/autolink.go and text/linkify/linkify.go fully.
- Filed #556 (MEDIUM), see the table.
- Tried to make the same mid-rune path quadratic (200000 non-ASCII letters before an unknown TLD): it stayed linear, 155 ms for 400 KB.
- Mutation on the bracket balance check is not caught by internal/autolink's own tests but is caught by text/linkify's.

## Not covered
- Windows and macOS: nothing was run. sys/pty and the sysinfo Windows and macOS backends are code-read only.
- doc/markdown: fromhtml.go after line 420 and mdwrite.go were tested by behaviour and fuzzing, not read line by line.
- encoding/ics: no new comparison against dateutil or libical. I relied on the existing 400-rule reference file.
- net/mdns on a real network or against Avahi or Bonjour. #555's probe uses the in-memory link.
- net/ssh against OpenSSH. Crypto and transport code from 2.0 were not reviewed.
- README files were checked only where a finding touched them.
- `-race` was run only on net/socks, app/update and internal/autolink (shared box).
