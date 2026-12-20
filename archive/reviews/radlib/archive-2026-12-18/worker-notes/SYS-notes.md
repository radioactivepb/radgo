# SYS pass-3 notes. Read first after restart.
- worktree (mine): /root/work/wt-sys3 (radlib 7d956050). 
- env: export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/gotmp-sys
- outputs: REPORT-3-SYS.md, findings/FABLE-3-SYS.json (IDs SYS-1..), repro-tests/radlib-go/<pkg>/zz_fable3_sys_test.go
## progress log
- pty read fully: nothing. fileop read fully: only uniqueName int overflow 'a (MaxInt)' -> negative number (cosmetic; suspected list); windows dir cross-volume rename may give ACCESS_DENIED not 17 (unverified)
- SYS-1 CONFIRMED(trace, darwin) sys/fswatch kqueue medium: kqueue_bsd.go watchFile:77-80 keys fds by path only; after a file is replaced by rename (atomic save) or dir deleted+recreated, the old inode's fd is kept (sync:139-158 never reopens), so later in-place writes / new entries are not reported. Also sync returns early at :149 when root gone -> root's own fd never closed (leak; and re-Add reuses the dead fd). Need darwin repro test file (unrun).
- SYS-2 CONFIRMED(test) sys/fswatch low: AddRecursive(symlink to dir) (and of a regular file) returns nil, watches nothing (fswatch.go:209 WalkDir lstat root). test in /root/work/keep3/radlib-go/sys/fswatch/
- fswatch suspected: inotify loop clear(moves) per read -> From lost if MOVED_FROM/TO split across reads.
- serial read fully (unix+windows): nothing
- hotkey read fully: darwin HandleEvent send-after-unlock vs Close close(m.events) race -> panic (carbon_darwin.go ~150; low, candidate SYS-3). portal read fully: nothing (Session.Close uses Background ctx: hangs on hung portal; suspected)
- power, idle, netmon read fully: nothing (State.String panics out of range: trivial)
- assoc read fully: candidate SYS-4 low (windows trace): Targets file:///C:/x -> FromSlash(u.Path) = \C:\x (assoc.go Targets). 
- autostart, memfd, dirs read fully: nothing
- objc, keyring/keychain_darwin, notify/darwin, tray/status_darwin, trash/darwin read fully.
- candidate SYS-5 low (darwin trace): tray/status_darwin.go SetMenu `next := 0` renumbers tags each SetMenu and replaces t.items; a click queued in the Collector before SetMenu is run by Poll against the new layout -> wrong OnClick (sibling of F-10/#339 fixed only in sni.go).
- ffi (linux frames), win32 (all wrappers) read: nothing. Proc.Call is uintptrescapes (don't strip comments when checking!).
- keyring items/native/crypto, mpris, dbus client.go serve/dispatch read: nothing. sys/ DONE except: trash/tray-sni/notify-fd/keyring.go/dbus core (prior passes), ffi asm
- app/update install.go, app/instance read fully: nothing confirmed (instance accept loop exits on any Accept error e.g. EMFILE -> Messages closed while lock held: suspected)
- app/pack read fully, app/build release/glob/source/step/build read (gosteps/pack/app/ui skimmed not): nothing
- SYS-3 CONFIRMED(test) storage/kv medium: tx.go putInto branch path: `n.keys[0] = key` (new lowest key, longer) then `if right == nil { return nil,nil,nil }` skips the n.size() > ps split check -> Commit fails "page N does not fit its page" (CorruptError) for a valid Put. ps=512: 57 short keys + 64-byte 'aaa..' key. ps=4096: fill 1543 x "user:%06d"/200B + 400-byte key. Fix: don't return early; fall to size check. Test keep3/radlib-go/storage/kv. Model test with var-len keys otherwise clean (40 seeds).
- storage/kv read fully (page, db, commit, tx, bucket, check; lock files not).
- script/js/ast read (wtf8, scope): nothing
web/sri read: nothing. web/fetch fetch.go is types only (loader unimplemented)
web/fetch headers.go, web/origin read fully: nothing
text/intern, internal/{deadline,errs,lzmaopt,ppmdopt,rtable,ucd,utf8g} read fully: nothing (intern doc quick start says atom.NewTable - stale name, nit). text/highlight highlight.go+tokenize.go read, #335 holds (tests pass). text/buffer buffer.go, mark.go read: nothing
- RESTART 2 (12-17): fuzzall.sh restarted (30s x61 targets, log keep3/fuzz.log). Remaining to read: web/css*, web/html, text/{vt,spell,fts,fuzzy,ocr,hyphen,textenc,regex}, unicode/*, intl/*, hash/xxhash, internal/sketch, sys/{trash,tray sni F-10 recheck,notify,dbus}
- unicode/norm: diff vs x/text 3M strings clean (only Unicode>15 chars differ). segment/linebreak/width: property test 2M clean (harness /root/work/sysh/un). fts, fuzzy algo/fold/fuzzy/rank read: nothing
- text/vt: monkey (20k seeds, grammar escapes+resize+queries) no panic; reflow roundtrip/track/FindIn property 6k seeds clean (sysh/vt)
- SYS-4 candidate (needs_josh, licensing): text/spell is a function-by-function port of Hunspell 1.7 (MPL/GPL/LGPL) [doc.go:6, check.go:39,54,340, suggest_top.go:16,101, phonet.go:73]; NOTICE has no Hunspell entry, lib is MIT
  + same for text/hyphen (libhyphen 2.8 port, doc.go:34; GPL/LGPL/MPL). DECISIONS.md:61 removed cad/dwg for GPL derivation -> same policy. NOTICE map also lacks xxhash (BSD-2, xxh3.go:3), vscode-textmate (MIT, highlight/doc.go:6), ICU collation code port (intl/collate/collate.go:5)
- SYS-5 CONFIRMED(test) text/vt medium security: graphics.go readMedium t=s: EvalSymlinks then consume = os.Remove(resolved path) (graphics.go:718) -> symlink in /dev/shm + f=24 raw (any bytes decode) deletes any user file. Needs FileMedia on. test keep3/radlib-go/text/vt. Fix: remove filepath.Join(shmDir,name) / require resolved path under shmDir
- VERIFIED candidates for the report (final IDs): SYS-1 kqueue (trace kqueue_bsd.go:65-67 reuse stale fd; :147-150 closes tmp's fd = new inode; :135-137 gone root leaks fds), SYS-2 AddRecursive symlink (test), SYS-3 kv putInto (test), SYS-4 text/vt shm symlink delete (test; graphics.go:718), SYS-5 licensing spell+hyphen (needs_josh), SYS-6 tray darwin SetMenu tags restart (status_darwin.go:166, :157, Poll :216-230; sibling of #339), SYS-7 hotkey darwin HandleEvent send after unlock vs Close close(m.events) (carbon_darwin.go:143-151 vs :168) panic, SYS-8 assoc Targets file:///C:/x on windows -> \C:\x (assoc.go:103); also file://host/share dropped silently.
- css property syntax/match, cascade custom read: nothing (all/any >64 kids bitmask overflow: suspected only). vt parser/query/clipboard/tcap/keys read. fts model test 1500 seeds clean.
- TODO left: app/build gosteps/pack/app/ui; text/ocr; intl; web/html; regex vm; spell logic; then write report.
- intl/number vs Node22(ICU78.3): 180k formats; diffs: (1) explicit useGrouping:auto + compact (V8 quirk, radlib = spec), (2) scientific+minIntDigits>=4 ICU groups mantissa (minor/suspected), (3) SYS-9 candidate low: format.go:195-199 currencyDecimal/currencyGroup only when nu==latn (dead branch) -> fr-CH CNY nu=thai '๕,๙๓ CNY' vs ICU '๕.๙๓ CNY'; (4) foreign ns on locales (nb/sv+arab etc., my unitPattern) = data resolution differences, not judged (36/500 pairs). harness sysh/intl
- 386 short tests pass (intl web unicode sys app internal script). #335 harness (hl N=1500) + buf harness pass. intl plural/reltime/list/collate (315 cfg x 4000 pairs) vs Node: zero diffs.
- report build script /root/work/keep3/out/build.py -> FABLE-3-SYS.json (9 findings SYS-1..9 final). html ParseFragment vs x/net 150k: all diffs traced = x/net bugs except <form><form> in template-context fragment (radlib nests like Blink; spec letter says ignore) suspected. windows ocr vtable/GUID trace OK. cross-OS vet clean.
- DONE (12-17): all 61 fuzz targets pass (30s each). Outputs written and verified on the mount: REPORT-3-SYS.md, findings/FABLE-3-SYS.json (SYS-1..SYS-9), repro-tests/radlib-go/{sys/fswatch,storage/kv,text/vt,intl/number,sys/assoc}/zz_fable3_sys*_test.go, harness3-sys/. Local copies: /root/work/keep3/out, /root/work/keep3/radlib-go, harness /root/work/sysh. Worktree wt-sys3 removed.
