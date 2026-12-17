# Bug hunt 2 (pre-2.0): radlib-go sys, text, unicode, intl, app and the other remaining top-level dirs

Reviewer: engineer-reviewer + engineer-qa, Opus 5.5, 2026-12-14.
Worktree ~/work/wt/bh2-sys-text, detached at origin/v2 ada7d09b ("Merge main into v2").
Scope: sys/, text/, unicode/, intl/, app/, hash/, storage/, video/, script/, internal/ (non-sketch). The whole of each dir, not only the v2 diff. Read first: bigreview-v2-radlib, bughunt-v2-radlib-term, bughunt-v1.2-radlib-sys-net, bughunt-v1.2-radlib-formats, fix-w2-sys, fix-w2-enc-compress-text, fix-fileop-bughunt, and the open Forgejo issues (#15 #49 #50 #51 #52 #96 #120 #128 #181 #185 #224). text/vt, text/vt/keys, sys/pty and the fileop H1-L7 items were covered by earlier hunts and are not repeated.

**1 high, 2 medium, 4 low.** All seven are also on main (1.x).

| id | sev | package | file:line | bug | proof | fix | on main? |
|---|---|---|---|---|---|---|---|
| K1 | high (rare trigger) | storage/kv | commit.go:118-126 (meta write, then the second `db.sync()`), doc at commit.go:9-10 | If the fsync **after** the meta page write fails, Commit returns the error and keeps the old state in memory, but the new meta page is already written. The next write transaction reuses the failed commit's pages as free pages. If that transaction then stops before its own meta write (a crash, a power cut, or any error), the reopened file uses the failed commit's meta over pages that now hold other data. Check reports `page 5 is used by both bucket b and the free list`. Reads give a mixture: commit 1's values with commit 3's deletes, which is neither commit. Later writes overwrite live pages. This breaks the "On error ... the database is as it was" doc, and the crash-safety promise of a Stable package. | probe `storage/kv/zz_bh2_test.go` `TestBH2SyncFailureThenReuse` (a file that keeps writes and fails one Sync, as the page cache does after EIO). Result: `Check after reopen: kv: page 5 is used by both bucket b and the free list`, then `mixture of commits: map[missing:67 one:133]`. | S-M | **yes**: storage/kv is the same on main and v1.1.0 |
| M1 | medium | sys/idle, sys/power | idle/linux.go:27,31,55,82; power/linux.go:181,206 | These index `vs[0]` of a D-Bus method reply without a length check. A service that answers with an empty body **panics the program**. That service can be a stub or another implementation of org.freedesktop.ScreenSaver or org.gnome.Mutter.IdleMonitor, or any session process that takes the unowned name (on KDE, the Mutter name is free). Every other sys/ package checks `len(vs)` first, as dbus.GetProperty does. | probe `sys/idle/zz_bh2_test.go` `TestBH2EmptyReply`: GetActive returning no value gives `Locked panicked: runtime error: index out of range [0] with length 0`. | S | yes |
| M2 | medium | app/update | install.go:465 (Apply, file case), doc at install.go:438-440 | On Windows, Apply replaces the **running** executable with `os.Rename(staged, target)`, which is MoveFileEx with REPLACE_EXISTING. Windows refuses to replace or delete the image file of a running process (ERROR_ACCESS_DENIED), but it does allow renaming it away. So the normal self-update, with Target() = os.Executable(), always fails on Windows. The usual fix is to rename the running exe aside first (`.old`), then rename the new one in, then delete `.old` on the next start. The Windows test binary that PLAN.md waits for uses temp targets, not the running exe, so it will not catch this. | reasoning (no Windows machine). Go's os.Rename on Windows is MoveFileEx(MOVEFILE_REPLACE_EXISTING), and a mapped image cannot be deleted. Self-update libraries such as minio/selfupdate move the old exe aside for this reason. | S-M | yes (and v1.1.0) |
| L1 | low | sys/idle | idle.go:62-104 (Watch) with linux.go:23-46 | `Watch` polls `Time` and `Locked` every 1-5 s, and each call dials a **new** session bus connection, and the system bus too on the logind fallback. Each connection is a Hello and two NameOwnerChanged broadcasts to every bus client that watches names. This runs for the life of the app (about 200k connections a day at the 1 s poll). | probe `TestBH2ConnChurn`: `new bus connections in 5 s of Watch: 12` (threshold 4 s). | S (hold one client for the Watch goroutine) | yes |
| L2 | low | sys/power | linux.go:107,109 | `time.Duration(now / rate * float64(time.Hour))` overflows when the battery reports a tiny POWER_NOW or CURRENT_NOW (under about 20 µW at 50 Wh). Converting an out-of-range float is implementation-defined in Go: amd64 gives **-2562047h47m16s**, and arm64 saturates. | probe `sys/power/zz_bh2_test.go` `TestBH2TinyRate`: `negative TimeToEmpty -2562047h47m16.854775808s`. | S (clamp before converting) | yes |
| L3 | low | sys/netmon | events_unix.go:13-15 | The netlink (Linux) or routing-socket (BSD/macOS) reader goroutine exits on the first Read error. Netlink returns ENOBUFS when its receive buffer overflows during a burst of route or address changes (a VPN coming up, docker or k8s networks). After that, change events stop silently and only the 30 s poll remains. | reasoning: `if _, err := f.Read(buf); err != nil { return }`. ENOBUFS is the documented netlink overflow signal (netlink(7)). | S (on ENOBUFS call `changed()` and keep reading) | yes |
| L4 | low | intl/number | decimal.go:88,108 (parseDecimal), doc at format.go:397 | FormatString's doc says values beyond the float64 range "format as infinity". But an exponent past ±1e8 is an **error**: `"1e2000000000"` and even `"0e999999999"`. Tiny values below 1e-100000 also error, although `"1e-400"` gives "0". Intl.NumberFormat formats all of these: as ∞ (or with the max digits) and as 0. | probe `intl/number/zz_bh2_probe_test.go`: `"1e400" -> "∞"`, `"1e10000000" -> "∞"`, `"1e-1000000" -> error`, `"1e2000000000" -> error`. | S (saturate the exponent: big gives inf, tiny nonzero gives 0, and zero mantissa first) | yes |

## Details

**K1 (storage/kv).** The commit order is: write data pages, sync, write the meta page into slot txid%2, sync (commit.go:110-126). When the second sync fails, the deferred `tx.finish()` runs and `db.m`, `db.free` and `db.pending` keep their old values (commit.go:128-137 is skipped). The meta write is already in the page cache, and a failed fsync does not take it back, so after a restart the file normally shows that commit. That alone contradicts the doc: a commit that returned an error is applied. The real damage comes next. The next write transaction computes `txid = old.txid + 1`, the same number, and takes its pages from `db.free`, which still holds every page the failed commit used. It writes over them. If it then does not reach its own meta write, the slot still holds the failed commit's meta, now pointing at overwritten pages. The page checksums are still valid, because the pages were rewritten whole, so nothing detects the swap except Check. The probe shows exactly this. `TestCrash` cannot catch it, because its memFile fails every operation after the first failure.

Fix options:
- (a) After an error at or after the meta WriteAt, mark the DB as failed: every later Begin(true) returns that error, and the caller must Close and reopen. Reopening rereads the metas, so it is correct either way. This is the smallest fix, and it matches what SQLite and PostgreSQL do after fsync errors.
- (b) Treat such a commit as "maybe applied": keep its pages out of the free list, and advance in memory to the new meta.

Update the Commit doc either way. Add a regression test using a file that fails one Sync but keeps the writes.

**M1.** The pattern is `vs, err := bus.Call(...); if err == nil { x, _ := vs[0].(T) }`. dbus.Client.Call returns the reply body as decoded, so a method that declares no out arguments, or a hostile or buggy peer, gives `len(vs) == 0`. The type assertions already tolerate the wrong type, so only the index is the problem. power.go:181 runs when an app calls `power.Inhibit(ctx, InhibitIdle, ...)`. Any session process can answer that, because it is whoever owns org.freedesktop.ScreenSaver. power.go:206 is the logind reply on the system bus (trusted, but the same one-line fix). Fix: add `len(vs) == 1 &&` at each site.

**M2.** In the directory (.app) case Apply renames the old target aside first, so it is fine. Only the plain-file case, Windows, running executable fails. On Unix, rename over a running file is fine. Restart is unsupported on Windows (restart_other.go), so a Windows app has to restart itself as well. Suggest:
1. On Windows, `os.Rename(target, target+".old-<rand>")`, then `os.Rename(staged, target)`, and on failure rename back.
2. Clean up the `.old` file on the next Download or Apply (it cannot be deleted while the old process runs).
3. Add one line to Josh's Windows checklist: run the test exe as the target (Target empty) and check that Apply succeeds.

**L1.** The fix is to dial one session client (and the system client if needed) in Watch's goroutine and reuse it. Re-dial only after an error.

## Checked and holds (no finding)

- **storage/kv:**
  - meta and page decoding (cell offsets, uvarint lengths, overflow chain loop bounds, free-list counts and duplicates)
  - reader/pending free-page release order (pages freed by commit T are reused only once no reader has a snapshot below T)
  - Windows LockFileEx range
  - TestModel/TestCrash coverage
  - 150 s of my own random mutations (byte insert/delete/overwrite, resealed and raw) gave no hang and no exercise over 2 s
- **app/update:** signature-before-parse, prehashed-only default, the Name check, the size+hash on every fetch, FileSize/FileSHA256 for compressed downloads, the bsdiff output size check, re-verify before Apply (symlink and FIFO refused), and Compare's semver precedence (pre-release, build metadata, numeric vs alphanumeric).
- **app/instance:** frame limits, Close interrupting silent peers, private runtime dir fallback, socket path shortening.
- **app/pack and app/build:** universal Mach-O header and alignment math, the desktop Exec `%` escaping, glob `**` matching, dedupSorted aliasing, the Forgejo upload pipe teardown.
- **text/fts:** ReadFrom validation (field and doc counts, postings order, positions in range), compaction remap, re-Add of an id.
- **text/spell:** per-Check and per-Suggest work budgets, max word length.
- **intl:** number option ranges (fraction 0-100, significant 1-21, integer 1-21), the message nesting limit, plural operand parsing. A probe fuzzer for intl/locale (Parse/String round trip, Canonical idempotence, Maximize/Minimize, FromPOSIX, Lookup) ran 60 s with no failure.
- **sys:**
  - fswatch inotify record parsing
  - mpris property setters and seek overflow saturation
  - hotkey parsing
  - dirs checkPrivate (owner, mode, sticky ancestors)
  - memfd fallback
  - serial termios bits and Linux speed table
  - netmon NetworkManager and portal enum mapping
  - dbus fd hand-off (unclaimed fds are closed)
  - keyring padding check (constant time)
  - win32 clipboard and registry NUL handling and limits
- **hash/xxhash:** streaming buffers, XXH3 stripe accounting.
- **video/av1:** MaxPixels check before every frame allocation.

## Evidence

All commands were run in ~/work/wt/bh2-sys-text with HOME and XDG_* sent to /tmp/bh2-home. The machine was shared with other hunters (load average 25-60).

```
GOOS={windows,darwin,freebsd} go vet ./sys/... ./app/... ./text/... ./storage/...   clean
GOOS=windows GOARCH=386 go vet ./sys/... ./app/...                                  clean
GOARCH=386 CGO_ENABLED=0 go test -short -count=1 -p 1 ./sys/... ./text/... ./unicode/... ./intl/... ./app/... \
  ./hash/... ./storage/... ./video/... ./script/... ./internal/{utf8g,ucd,rtable,deadline}/...    63 ok, 0 FAIL
CGO_ENABLED=1 go test -race -count=1 -p 1 -skip BH2 storage/kv app/instance app/update sys/fswatch sys/netmon \
  sys/idle sys/power sys/mpris sys/hotkey text/fts text/buffer sys/serial sys/portal sys/assoc sys/autostart \
  sys/dirs sys/memfd                                                                 all ok
Existing fuzz targets, 60 s each (-parallel 2), all 51 in scope: all PASS, no new crashers
  (app/pack, hash/xxhash, internal/utf8g, intl/{collate x2,datetime x4,displaynames,duration,message,number x2},
   script/js/ast, storage/kv, sys/{dbus x3,dirs,keyring,mpris}, text/{buffer,fts x2,fuzzy x2,highlight,hyphen x2,
   ocr x3,regex x2,spell x2,textenc x3,vt x4}, unicode/{bidi,linebreak,norm,segment x2,width}, video/av1)
Probe fuzzer FuzzBH2Parse (intl/locale, which has none) 60 s                         PASS
Probes: go test -run BH2 ./storage/kv ./sys/idle ./sys/power ./intl/number           K1, M1, L1, L2, L4 shown above
```

Probes are kept uncommitted in the worktree:
- storage/kv/zz_bh2_test.go (K1), zz_bh2_hang_test.go, zz_bh2_fuzz_test.go
- sys/idle/zz_bh2_test.go (M1, L1)
- sys/power/zz_bh2_test.go (L2)
- intl/number/zz_bh2_probe_test.go (L4)
- intl/locale/zz_bh2_fuzz_test.go

## Not done or not verified

- **Weak fuzz targets (test quality, not a product bug):**
  - storage/kv FuzzOpen made only **6 execs in 60 s**, on a lightly loaded rerun too. video/av1 FuzzDecode made 20, app/pack FuzzRuntimeBytes 11, sys/dbus FuzzReadSkip 397, and text/highlight 814.
  - For kv I traced the stall with gdb: the worker sits in the fuzz engine's minimizer for the 37 KB seed image. It is not stuck in kv code: a wrapper with a 10 s per-input watchdog never fired.
  - So these targets give almost no coverage. Smaller seeds, or a mention of `-test.fuzzminimizetime=0` in their doc comments, would fix that.
- **Platform code read only:** Windows (update Apply, serial, win32, kv lock, fswatch fileid) and macOS/BSD code paths were checked by reasoning and vet. Nothing ran on real Windows or Mac hardware.
- **Lower-priority areas:** internal/sketch was not read (it is not imported by any shipped package). app/build steps other than glob/release/Checksums, text/highlight grammar semantics and text/ocr recognition quality got only a skim.
- **Not a finding, unverified:** KDE's org.freedesktop.ScreenSaver.GetSessionIdleTime may return milliseconds rather than the spec's seconds (sys/idle/linux.go:31 assumes seconds). This needs a real KDE check (issue #50 territory).
