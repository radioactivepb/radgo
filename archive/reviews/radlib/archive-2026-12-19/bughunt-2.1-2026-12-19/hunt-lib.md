# Bug hunt Dec 19 2026: hunt-lib (engineer-reviewer, Opus 5.5 medium)

Scope: radlib-go v2.1 integration across the new 2.1 packages (item 2) and main's #538 (item 3). Item 1 (radui binding) skipped: another hunter has it.
Trees: detached worktrees at origin/v2.1 (7282d403) and origin/main (8f74fb4d), both removed when done. The repro tests lived in internal/hunt/ in those worktrees only, and nothing was pushed.

## Result
No confirmed bugs, so no issues filed. About 35 checks are listed below.

## Item 3: radlib #538 (kv catalog), main and v2.1
- Read the full diff bdc19d09: decodeCatalog/encodeCatalog, Commit, Check, Bucket.seq. Main and v2.1 have the same codec. Between main and v2.1 only bucket.go differs in kv core; db.go, page.go, tx.go, commit.go and check.go are identical.
- Cross-version round trip, as real files between the two builds:
  1. 2.1 makes a file with a table.Collection that uses NextSequence plus a unique index, a plain bucket with seq 1000, and a bucket "gone" with a sequence.
  2. main runs Check, then Buckets, then 3000 Puts in the seq bucket (splits and root changes), touches the collection bucket, deletes "gone" (16-byte entry), creates "gone2", and runs Check again.
  3. 2.1 runs Check, table Check, seq==1000, gone missing, gone2 seq 0 and next id 6.
  All steps PASS.
- The same round trip passes on 2.1 CompactTo and Backup outputs (2.1, then main, then 2.1).
- go test -short ./storage/kv on main: ok. GOARCH=386 issue538 on main: ok. GOARCH=386 ./storage/kv/... on v2.1: ok.
- Edge cases read and OK: DeleteBucket followed by CreateBucket in one tx resets seq to 0, same as 2.1. Only dirty buckets are rewritten. Compact keeps seq.
- No regression found.

## Item 2: 2.1 integration (depth per area)
- app/settings with sys/atomicfile, sys/flock and sys/fswatch: read Open, Update, Save, Reload, Close, notify queue, saveLocked merge, reloadOutside, startWatch and lifetimes. Ran a stress test of two watched stores on one file, concurrent Update and Save, -race, count=5. Both keys persisted, no races, PASS.
- app/update Checker State inside app/settings: TOML round trip of update.State (times, nested Trial, Starts++, clearing Trial). PASS.
- app/update Checker state machine read: Apply, keepOld, Start, MaxStarts, Rollback, Healthy, forget, and Windows replaceAside with keep. No bug found.
- net/download with net/retry, sys/flock and sys/atomicfile: read the run loop, lockPart and its symlink checks, takeOver/resume, 200/206/416 handling, the finish rename under lock, and ToDir pickName. Also read Reader's block cache, waiter refetch, Close and evict, and the retry Limiter reader chunking. No bug found.
- storage/kv/table with kv sequences: read meta/open/migrate, the index key encoding (Tuple, uvarint prefix-free ids), put/del, unique checks and NextSequence. kv backup/compact read: WriteTo zeroing free pages, compact builder page fit (maxKey ps/8 means at least 7 branch keys per page).
- app/cron Scheduler lifetimes: Run, defer, wg, Remove during a run, queued runs after cancel, Add during shutdown, OnSkip lock contract, @every bounds, never-matching specs (rejected at parse).
- sys/proc: EndTree and Group.Stop tree state machine, pidfd signalling, Linux and Unix group, Windows job object (code read: Close does not kill, since there is no KILL_ON_JOB_CLOSE).
- net/ssh forwarding: Dial, Listen, Accept, listener Close, the late cancel-tcpip-forward path, the pending window and acceptOpen backpressure, chanConn deadlines.
- net/mdns #545 host claims and heir handover, and Close goodbyes. Also net/ice's use of Register.
- app/logging rotation across processes (flock on .lock), and sys/recent xbel directory lock with atomic replace.
- GOARCH=386 go test -short on app/cron, app/settings, app/update, net/download, net/retry, sys/proc, net/mdns, sys/flock, sys/atomicfile, app/logging, sys/recent and net/ssh: all ok.

## Unconfirmed / low (not filed)
1. net/mdns dnssd.go UnregisterService: when the service owns its host and has no heir, it deletes r.names[host]. That also removes a plain Responder.Register(host, ...) the program made for the same name after the service was published. This only matters when a program mixes the two APIs on one name. Low.
2. net/mdns: a RegisterService prepared while host H is published by service A (sharedHost) can publish after A was unregistered and D republished H with other addresses. Its returned Service.Addrs are then A's old addresses (prepare clones existing). The answers on the wire are right (r.names). Low, only the return value is cosmetic.
3. app/update docs: the Checker rollback needs save to persist before it returns. The README and example only say so in a comment ("write the settings here"). With app/settings' default SaveDelay, a naive store.Update loses Starts++ if the new version crashes within the delay, which is exactly the case rollback is for. Suggest the example call store.Save() (or use SaveDelay<0). Docs nit.

## Not covered
radui side of the 2.1 integration (another hunter has it). Windows and macOS were not run: the proc, flock and atomicfile Windows paths were code-read only. These single packages were not reviewed line by line, since per-package reviewers have them: net/mdns wire, ssh crypto, cron DST maths, download disposition. The rest of the ~77 merges were not looked at (format and parser packages such as feed, ics, msgpack, age and the image formats).
