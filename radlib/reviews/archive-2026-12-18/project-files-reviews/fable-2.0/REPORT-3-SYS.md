# Final 2.0 bug hunt, pass 3, area SYS (Fable 5.2 reviewer), report

Target: radlib-go `v2` at 7d956050. Area: every top-level folder except net, auth, crypto, encoding, doc, image, font, media, video, compress, archive, cad: that is sys/, app/, web/, text/, unicode/, intl/, storage/, script/, hash/, internal/. Read-only review: nothing pushed, no issues filed. The run was cut off once by a usage limit and continued from local notes.

## Verdict

**Changes required.** Nine confirmed findings: 4 medium (one of them a licence question for Josh), 5 low. No crash on untrusted input and no hang was found in this area, and one race (SYS-7, macOS only); the medium ones are a write that fails on a healthy database (storage/kv), a file deletion through a symlink (text/vt, off by default), a watcher that goes quiet on macOS (sys/fswatch), and two packages ported from MPL/LGPL/GPL sources that NOTICE does not list (text/spell, text/hyphen).

| ID | Severity | Labels | Evidence | Title |
|---|---|---|---|---|
| SYS-1 | medium | bug | trace (macOS/BSD, not run) | sys/fswatch: kqueue backend (macOS, BSD) stops reporting a file after it is replaced by rename, and leaks descriptors of deleted roots |
| SYS-2 | low | bug | failing test | sys/fswatch: AddRecursive of a symbolic link to a directory returns nil and watches nothing |
| SYS-3 | medium | bug | failing test | storage/kv: Put of a valid key that sorts first fails with "corrupt database: page N does not fit its page" when a branch page is nearly full |
| SYS-4 | medium | bug, security | failing test | text/vt: kitty graphics t=s follows a symlink in /dev/shm and deletes its target, so terminal output can delete any file of the user |
| SYS-5 | medium | bug, needs-josh | file:line, needs Josh | text/spell, text/hyphen: ports of Hunspell 1.7 and libhyphen 2.8 (MPL/LGPL/GPL code) in an MIT library, not listed in NOTICE |
| SYS-6 | low | bug | trace (macOS, not run) | sys/tray: macOS menu item tags restart at 1 on every SetMenu, so a click queued before SetMenu runs another item's callback (sibling of #339) |
| SYS-7 | low | bug | trace (macOS, not run) | sys/hotkey: on macOS a Close during HandleEvent panics with "send on closed channel" |
| SYS-8 | low | bug | trace (Windows, not run) | sys/assoc: Targets turns file:///C:/dir/a.txt into \C:\dir\a.txt on Windows |
| SYS-9 | low | bug | failing test | intl/number: currency decimal and group symbols of the locale are ignored unless the numbering system is latn (fr-CH with thai digits writes 5,93 CNY) |

All repro tests are in `repro-tests/radlib-go/<pkg>/zz_fable3_sys_test.go` (the kqueue one is `zz_fable3_sys_kqueue_test.go`); the four that can run here fail at 7d956050 with the output quoted below.

## Findings
### SYS-1 (radlib-go, medium, bug) sys/fswatch: kqueue backend (macOS, BSD) stops reporting a file after it is replaced by rename, and leaks descriptors of deleted roots

**Where:** `sys/fswatch/kqueue_bsd.go` (`watchFile` :62-84, `sync` :125-153, `loop` :206-209). Traced by reading; not run (no macOS or BSD machine in the review box).

**What is wrong.** The backend keeps one open descriptor per watched *path* (`k.files[path]`). A descriptor follows the inode, not the name.

1. `watchFile` returns at once when the path is already in `k.files` (:65-67). When a file inside a watched directory is replaced by rename (the way editors, `os.Rename` based savers and package managers write files), the directory event makes `loop` call `rescan` and then `sync` (:206-209). `sync` calls `watchFile(child, path)` for the name, finds the old entry and keeps the descriptor of the old, now deleted inode. If the temporary file was seen in between, its descriptor (which is the new inode) is closed at :147-150 because its name is gone.
2. From then on a write in place to the file (append to a log, `echo >> f`, a second save by a program that truncates and writes) changes neither the directory nor the old inode, so no kevent arrives, `rescan` never runs and no `Write` event is reported, until something else changes the directory.
3. Same key problem for roots: when a watched root is deleted, `rescan` drops it from `scanner.roots` (poll.go:242-243) and the following `sync(root)` returns at :135-137 without unwatching anything. The root's descriptor (and any child still owned by it) stays open until `Close`, and stays in `k.files`. With `AddRecursive` on a tree where directories come and go (build output, caches) this leaks one descriptor per deleted directory; a later `Add` of a re-created path finds the stale entry at :65 and reuses the dead descriptor, so the new directory is never watched.

**Trigger:** `w.Add(dir)`; replace `dir/notes.txt` by rename; append to `dir/notes.txt`. No event for the append.

**Impact:** on macOS (and the BSDs) a watcher silently stops seeing changes to any file after its first atomic save: live reload, config reload and log tailing miss changes. Descriptor leak in long-running recursive watches.

**Suggested fix:** in `sync`, compare the identity of the open descriptor (fstat of `wf.f`: dev/ino) with the entry's identity in the fresh snapshot (the scanner already has `fileID`) and reopen when they differ; in `sync` when `r == nil`, call `unwatchFile` for everything `owned(path)` returns.

**Repro test (not run; darwin/BSD only), `sys/fswatch/zz_fable3_sys_kqueue_test.go`:**

```go
//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SYS-1 (NOT RUN: no BSD or macOS machine in the review box; written from
// the trace in the report). After a file in a watched directory is replaced
// by rename (how editors save), the kqueue backend keeps the descriptor of
// the old, deleted inode under the path (kqueue_bsd.go:65-67) and closes the
// one it had on the temporary name, which is the new inode (:147-150). A
// later write in place to the file then raises no kevent, so no event.
func TestFable3KqueueWriteAfterAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(f, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	drain := func() {
		for {
			select {
			case <-w.Events:
			case <-time.After(400 * time.Millisecond):
				return
			}
		}
	}
	// Atomic save: write a temporary file, rename it over the original.
	tmp := filepath.Join(dir, ".notes.txt.tmp")
	if err := os.WriteFile(tmp, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let the watcher see the temporary file
	if err := os.Rename(tmp, f); err != nil {
		t.Fatal(err)
	}
	drain()
	// Now append in place, as a logger or `echo >> notes.txt` does.
	h, err := os.OpenFile(f, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	h.WriteString("more")
	h.Close()
	select {
	case ev := <-w.Events:
		t.Logf("got %v", ev)
	case <-time.After(2 * time.Second):
		t.Fatal("no event for a write to the file after it was replaced by rename")
	}
}
```

### SYS-2 (radlib-go, low, bug) sys/fswatch: AddRecursive of a symbolic link to a directory returns nil and watches nothing

**Where:** `sys/fswatch/fswatch.go:199-224` (`AddRecursive`), the `filepath.WalkDir` call at :207.

**What is wrong.** `filepath.WalkDir` does not follow a symbolic link given as the root: it calls the function once with a `DirEntry` whose `IsDir()` is false. The callback then adds nothing, `WalkDir` returns nil, and `AddRecursive` returns nil with the path recorded in `w.recursive` but no watch at all. The same happens for a regular file. `Add` on the same link works (its doc at :184-187 names "a symlink and its target" as two watchable paths), so the two calls disagree and the failure is silent.

**Trigger:** `w.AddRecursive("/path/to/link-to-dir")`, common when a project folder or a config folder is a symlink.

**Impact:** no events are ever delivered and no error says why (both the inotify and the poll backend).

**Suggested fix:** stat the root first; if it is a symlink to a directory, walk the target's entries under the link's name (or `be.add(path)` the root and walk `path + "/"`); return an error for a root that is not a directory.

**Repro test, `sys/fswatch/zz_fable3_sys_test.go`:**

```go
package fswatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SYS-2: AddRecursive of a symbolic link to a folder returns nil and watches nothing.
func TestFable3AddRecursiveSymlinkRoot(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	os.MkdirAll(filepath.Join(realDir, "sub"), 0o755)
	link := filepath.Join(base, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skip(err)
	}
	for name, o := range map[string]*Options{"native": nil, "poll": {PollInterval: 15 * time.Millisecond}} {
		t.Run(name, func(t *testing.T) {
			w, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			// Add follows the link (the doc says a symlink and its target are both watchable).
			if err := w.AddRecursive(link); err != nil {
				t.Fatalf("AddRecursive: %v", err)
			}
			os.WriteFile(filepath.Join(link, "top.txt"), []byte("x"), 0o644)
			os.WriteFile(filepath.Join(link, "sub", "deep.txt"), []byte("x"), 0o644)
			select {
			case ev := <-w.Events:
				t.Logf("got %v", ev)
			case <-time.After(1500 * time.Millisecond):
				t.Errorf("AddRecursive(%q) returned nil but no event arrived for files created under it", link)
			}
		})
	}
}
```

`go test -count=1 -run TestFable3AddRecursiveSymlinkRoot ./sys/fswatch`

```
--- FAIL: TestFable3AddRecursiveSymlinkRoot (3.01s)
    --- FAIL: TestFable3AddRecursiveSymlinkRoot/native (1.50s)
        zz_fable3_sys_test.go:36: AddRecursive(".../001/link") returned nil but no event arrived for files created under it
    --- FAIL: TestFable3AddRecursiveSymlinkRoot/poll (1.50s)
        zz_fable3_sys_test.go:36: AddRecursive(".../001/link") returned nil but no event arrived for files created under it
```

### SYS-3 (radlib-go, medium, bug) storage/kv: Put of a valid key that sorts first fails with "corrupt database: page N does not fit its page" when a branch page is nearly full

**Where:** `storage/kv/tx.go:446-461` (`putInto`, branch case).

**What is wrong.** When the new key is lower than every key of the subtree, the branch replaces its first key with it (`n.keys[0] = key`, :447). A longer key makes the branch page bigger. If the child then does not split, the function returns at :459-461 (`if right == nil { return nil, nil, nil }`) and never reaches the size check and split at :469-472. The branch is left larger than a page and `Commit` refuses it: `kv: corrupt database: page 32 does not fit its page`.

**Trigger:** any tree with a branch page close to full, then a `Put` of a longer key that sorts before all others. With 512-byte pages: 57 keys `m0000`... with 100-byte values, then one 64-byte key `aaaa...` (the documented maximum). With the default 4096-byte pages it was reproduced with 1543 keys `user:%06d` with 200-byte values and then a 400-byte key.

**Impact:** `Update` returns an error that says the database is corrupt for a healthy database and a valid key; the write is lost, and the same `Put` keeps failing until other writes happen to split that branch. Nothing is damaged on disk (the commit is refused).

**Suggested fix:** do not return early at :459-461; when `right == nil` fall through to the `n.size() <= tx.ps()` check so the branch is split when the new first key made it too big.

**Repro test, `storage/kv/zz_fable3_sys_test.go`:**

```go
package kv

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"
)

// SYS-3: a branch page that is nearly full takes a new, longer lowest key in place of
// its first key (tx.go putInto: n.keys[0] = key) and returns without the size
// check when the child did not split. The page no longer fits and Commit
// fails with "does not fit its page" (ErrCorrupt) on a healthy database.
func TestFable3BranchFirstKeyGrows(t *testing.T) {
	const ps = 512
	for fill := 1; fill <= 400; fill++ {
		db, err := Open(filepath.Join(t.TempDir(), fmt.Sprintf("t%d.db", fill)), &Options{PageSize: ps, NoSync: true})
		if err != nil {
			t.Fatal(err)
		}
		// Short keys "m0001"...: all valid, all within the documented limits.
		err = db.Update(func(tx *Tx) error {
			b, err := tx.CreateBucket("b")
			if err != nil {
				return err
			}
			for i := 0; i < fill; i++ {
				if err := b.Put([]byte(fmt.Sprintf("m%04d", i)), bytes.Repeat([]byte{'v'}, 100)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("fill %d: %v", fill, err)
		}
		// One more Put: a 64-byte key (the documented maximum for 512-byte
		// pages) that sorts before every other key, with a tiny value.
		long := bytes.Repeat([]byte{'a'}, ps/8)
		err = db.Update(func(tx *Tx) error {
			b, err := tx.Bucket("b")
			if err != nil {
				return err
			}
			return b.Put(long, []byte("x"))
		})
		if err != nil {
			t.Fatalf("after %d short keys, Put of a valid %d-byte key that sorts first: %v", fill, len(long), err)
		}
		if err := db.Check(); err != nil {
			t.Fatalf("fill %d: Check: %v", fill, err)
		}
		db.Close()
	}
}
```

`go test -count=1 -run TestFable3BranchFirstKeyGrows ./storage/kv`

```
--- FAIL: TestFable3BranchFirstKeyGrows (0.79s)
    zz_fable3_sys_test.go:48: after 57 short keys, Put of a valid 64-byte key that sorts first: kv: corrupt database: page 32 does not fit its page
```

### SYS-4 (radlib-go, medium, bug+security) text/vt: kitty graphics t=s follows a symlink in /dev/shm and deletes its target, so terminal output can delete any file of the user

**Where:** `text/vt/graphics.go:661-721` (`readMedium`), the `consume` closure for medium `s` at :708-709.

**What is wrong.** For shared memory transmission (`t=s`) the name is joined to `/dev/shm`, then `filepath.EvalSymlinks` resolves it (:674) and every later step uses the *resolved* path. Once the bytes decode as an image, `consume` runs `os.Remove(path)` on that resolved path. `/dev/shm` is world-writable, so the entry can be a symbolic link to any file, and `mediumPathAllowed` allows every regular file outside /proc, /sys and /dev. Raw pixel formats (`f=24`, `f=32`) accept any bytes as an image (3 bytes are a 1x1 image), so the "only delete what decoded as an image" guard (comment at :655-660) does not hold. kitty itself calls `shm_unlink(name)`, which removes the name in /dev/shm and never the target.

**Trigger:** `Options.FileMedia` (or `SetFileMedia(true)`) is on; a link `/dev/shm/x -> /home/user/notes.txt` exists (any local user can make it, or an earlier harmless-looking command); the terminal shows output containing `ESC _ G a=T,f=24,s=1,v=1,t=s;<base64 "x"> ESC \\`. The file `notes.txt` is deleted and the reply is `OK`.

**Impact:** deletion of arbitrary files the terminal's user may delete, driven by program output (a file shown with `cat`, a remote host over ssh) plus a planted link. Off by default (FileMedia is false), so medium.

**Suggested fix:** for `t=s` never remove the resolved path: refuse a name whose resolved path is not directly inside `shmDir` (compare `filepath.Dir(resolved)` with the resolved `shmDir`), or open with `O_NOFOLLOW` on `shmDir/name` and remove exactly `filepath.Join(shmDir, name)`.

**Repro test, `text/vt/zz_fable3_sys_test.go`:**

```go
//go:build unix

package vt

import (
	"os"
	"path/filepath"
	"testing"
)

// SYS-4: kitty graphics t=s (shared memory) resolves symlinks before it
// reads, and then deletes the RESOLVED path once the bytes decode as an
// image. Raw RGB (f=24) accepts any bytes, so a symlink in /dev/shm (a
// world-writable directory) makes terminal output delete any file the user
// owns. kitty itself shm_unlinks the name, never the target.
func TestFable3ShmSymlinkDeletesTarget(t *testing.T) {
	shm := t.TempDir()
	old := shmDir
	shmDir = shm
	defer func() { shmDir = old }()

	victim := filepath.Join(t.TempDir(), "important.txt")
	if err := os.WriteFile(victim, []byte("my notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(shm, "img")); err != nil {
		t.Skip(err)
	}
	s, rep := newGfxScreen(20, 10)
	s.SetFileMedia(true)
	s.Write([]byte("\x1b_Ga=T,f=24,s=1,v=1,i=7,t=s;" + b64("img") + "\x1b\\"))
	t.Logf("reply %q", *rep)
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("the symlink's target outside the shm directory was deleted: %v", err)
	}
}
```

`go test -count=1 -run TestFable3ShmSymlinkDeletesTarget ./text/vt`

```
--- FAIL: TestFable3ShmSymlinkDeletesTarget (0.02s)
    zz_fable3_sys_test.go:32: reply "\x1b_Gi=7;OK\x1b\\"
    zz_fable3_sys_test.go:34: the symlink's target outside the shm directory was deleted: stat .../002/important.txt: no such file or directory
```

### SYS-5 (radlib-go, medium, bug, needs Josh) text/spell, text/hyphen: ports of Hunspell 1.7 and libhyphen 2.8 (MPL/LGPL/GPL code) in an MIT library, not listed in NOTICE

**Where:** `text/spell/doc.go:6` ("It is a port of Hunspell 1.7"), `text/spell/check.go:39,54,340` ("cleanWord is HunspellImpl::cleanword2", "spell is HunspellImpl::spell", "checkword is HunspellImpl::checkword"), `text/spell/suggest_top.go:16,101` ("HunspellImpl::suggest", "suggest_internal"), `text/spell/phonet.go:73` ("phonet is Hunspell's phonet"), `text/spell/aff.go:26,50,65`; `text/hyphen/doc.go:34` ("The libhyphen engine is a port of libhyphen 2.8"), `text/hyphen/engine.go:43-398` (each function is named after its C original: `hnj_ligature`, `hnj_hyphen_strnlen`, `hnj_hyphen_lhmin`, `hnj_hyphen_rhmin`, `hnj_hyphen_hyph_depth`, `hnj_hyphen_nohyphen`, `hnj_hyphen_hyphword`, `hnj_hyphen_norm`). `NOTICE` (package map, lines 9-21) lists HarfBuzz, pdf.js, the Unicode data and fzf, but neither Hunspell nor libhyphen.

**What is wrong.** Both packages say in their own comments that they are function-by-function ports of the C/C++ sources. Hunspell and libhyphen are tri-licensed MPL 1.1 / GPL 2 / LGPL 2.1; none of the three allows relicensing a derived work as MIT, and the MPL and LGPL both need at least their notice and the source of the covered files kept under that licence. radlib is MIT ("Copyright (c) 2026 Joshua Casady", DECISIONS.md:171) and `NOTICE` says it lists the works packages derive from. The project already acted on the same problem once: `cad/dwg` was removed because it was derived from LibreDWG (GPL) notes and rewritten clean-room (DECISIONS.md:61). `text/hyphen/patterns/SOURCES.md` shows the same care for the pattern *data* (GPL/LGPL pattern files were left out), but the engine code did not get it.

**Impact:** radlib 2.0, and every program that links text/spell or text/hyphen (radui's widget/spellcheck and apps/notes import text/spell), would ship code derived from MPL/LGPL/GPL sources under an MIT notice. This is a licence and provenance decision, not something a code fix settles: needs Josh.

**Options:** (a) keep those files under the MPL (a per-file licence: the rest of radlib stays MIT), mark the files, and add the notices to NOTICE and LICENSES; (b) move them out of the 2.0 stable promise until a clean-room rewrite from the format documentation (hunspell(5) man page, TeX patterns paper) is done, as for cad/dwg; (c) take legal advice on whether a port written from reading the source counts as derived (the comments say it follows the original step by step).

Smaller gaps in the same NOTICE map, no licence conflict: `hash/xxhash/xxh3.go:3` (ported from xxhash.h, BSD 2-clause, which asks for its notice), `text/highlight/doc.go:6` (port of vscode-textmate, MIT; the grammars folder has its licences but NOTICE does not name it), `intl/collate/collate.go:5` (port of ICU's collation code; NOTICE section 5 covers the Unicode data, and the same licence covers ICU code, but the text speaks only of tables).

No repro test (not a runtime bug). Check: `grep -n -i hunspell text/spell/*.go NOTICE`, `grep -n hnj_ text/hyphen/engine.go`.

### SYS-6 (radlib-go, low, bug) sys/tray: macOS menu item tags restart at 1 on every SetMenu, so a click queued before SetMenu runs another item's callback (sibling of #339)

**Where:** `sys/tray/status_darwin.go:153-168` (`SetMenu`: `t.items = map[int]*MenuItem{}` at :157, `next := 0` at :166), `buildMenu` :188-190, `Poll` :216-231, `click` :233-237. Traced by reading; not run (macOS).

**What is wrong.** #339 fixed this for the D-Bus (StatusNotifierItem) backend: menu ids now go on counting across `SetMenu`, so a click sent for the previous layout names no item. The macOS backend still numbers tags from 1 for each menu. Clicks are not delivered at once: AppKit adds the clicked `NSMenuItem` to the collector array and the callbacks run in the next `Poll`. If the program calls `SetMenu` between the click and that `Poll` (a status menu rebuilt from a timer or after a state change is the normal use), `Poll` reads the old item's tag (:222) and `click(tag)` looks it up in the *new* `t.items`, so the callback of whatever item now has that number runs.

**Trigger:** menu [Pause, Quit]; user clicks Pause (tag 1); before the next Poll the app calls SetMenu([Quit, Resume]); Poll runs Quit's OnClick.

**Impact:** a wrong menu action runs (same as #339, which was filed low).

**Suggested fix:** keep the tag counter in the Tray (`t.nextTag`) and never reset it, as sni.go does with `nextID`; old tags then find no item and are dropped.

### SYS-7 (radlib-go, low, bug) sys/hotkey: on macOS a Close during HandleEvent panics with "send on closed channel"

**Where:** `sys/hotkey/carbon_darwin.go:143-153` (`HandleEvent`) and :158-169 (`Close`). Traced by reading; not run (macOS).

**What is wrong.** `HandleEvent` reads `m.closed` under `m.mu`, unlocks (:146), and only then sends on `m.events` (:150-153). `Close` takes the same mutex, sets `closed` and closes `m.events` (:168). The manager has the mutex because the two are meant to run on different goroutines (the event loop thread calls `HandleEvent`; the program calls `Close` from wherever it shuts down). When `Close` runs between :146 and :151, the send hits a closed channel. A `select` with `default` does not protect a send on a closed channel: it panics.

**Trigger:** a hotkey press being handled on the main thread while another goroutine calls `Close` (program shutdown, re-registering hotkeys after a settings change).

**Impact:** rare crash at shutdown or on re-registration; macOS only.

**Suggested fix:** do the non-blocking send while holding `m.mu` (the send never blocks), or do not close the channel in `Close` while `HandleEvent` can run (guard with the same lock).

### SYS-8 (radlib-go, low, bug) sys/assoc: Targets turns file:///C:/dir/a.txt into \C:\dir\a.txt on Windows

**Where:** `sys/assoc/assoc.go:100-105` (`Targets`), `filepath.FromSlash(u.Path)` at :103. Traced; the Windows half cannot run here.

**What is wrong.** For a file URL with a drive letter, `url.Parse` gives `u.Path == "/C:/dir/a.txt"` (checked on Linux in the test below). `filepath.FromSlash` only swaps the separators, so on Windows the returned "path" is `\C:\dir\a.txt`, which no file API accepts. The doc of `Targets` says "file: URLs are converted to paths". The UNC form `file://server/share/a.txt` (non-empty host) is dropped without a trace: it is neither in `urls` nor in `files`.

**Trigger:** a program registered with `assoc.Register` is started by a browser or another program with a `file:///C:/...` argument and passes `os.Args[1:]` to `Targets`.

**Impact:** the file cannot be opened (wrong path), or the argument vanishes (UNC). Windows only.

**Suggested fix:** on Windows strip the leading slash when the path starts with `/X:` (`len(p) >= 3 && p[0] == '/' && p[2] == ':'`), and map a non-empty host to `\\host\share\...`; on other systems keep refusing a foreign host but return it in `urls` rather than dropping it.

**Repro test, `sys/assoc/zz_fable3_sys_test.go` (the second half runs only on Windows):**

```go
package assoc

import (
	"net/url"
	"path/filepath"
	"runtime"
	"testing"
)

// SYS-8: Targets turns a file: URL into a path with
// filepath.FromSlash(u.Path). For the Windows form file:///C:/dir/a.txt
// u.Path is "/C:/dir/a.txt", so the result on Windows is `\C:\dir\a.txt`,
// which is not a usable path. The check of u.Path below runs anywhere; the
// second half only on Windows.
func TestFable3TargetsWindowsFileURL(t *testing.T) {
	u, err := url.Parse("file:///C:/dir/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/C:/dir/a.txt" {
		t.Fatalf("u.Path = %q", u.Path)
	}
	if runtime.GOOS != "windows" {
		t.Skip("the wrong path only shows on Windows; see assoc.go:103")
	}
	_, files := Targets([]string{"file:///C:/dir/a.txt"}, "")
	if len(files) != 1 || !filepath.IsAbs(files[0]) || files[0] != `C:\dir\a.txt` {
		t.Fatalf("Targets(file:///C:/dir/a.txt) = %q, want [C:\\dir\\a.txt]", files)
	}
}
```

### SYS-9 (radlib-go, low, bug) intl/number: currency decimal and group symbols of the locale are ignored unless the numbering system is latn (fr-CH with thai digits writes 5,93 CNY)

**Where:** `intl/number/format.go:193-200` (the dead condition is at :197).

**What is wrong.** For style "currency" the formatter replaces the decimal and group symbols with the locale's `currencyDecimal` / `currencyGroup`. The fallback branch reads `else if v, ok := numbersData.Get(f.loc, "sym.latn.currency"+k); ok && f.nu == "latn"`: with `f.nu == "latn"` the first lookup already asked for the same key, so the branch can never do anything, and for any other numbering system the locale's currency symbols are skipped. The other symbols do fall back to the locale's latn set (fr-CH with thai digits groups with `'`), so the amount gets the locale's group separator but the wrong decimal separator.

**Trigger:** `number.New("fr-CH", Options{Style: "currency", Currency: "CNY", NumberingSystem: "thai"}).Format(5.93)` gives `๕,๙๓ CNY`; ICU 78.3 / CLDR 48 (Node 22 `Intl.NumberFormat`, the package's reference) gives `๕.๙๓ CNY`, as radlib does with latn digits (`5.93 CNY`). Same for every numbering system but latn, and for a `-u-nu-` locale keyword.

**Impact:** wrong decimal separator in currency amounts for the few locales that have a currency-specific separator (fr-CH and others with `currencyDecimal`/`currencyGroup`) when another numbering system is asked for. Found by a differential run against Node (180,000 formats); the rest of the differences were V8 or data-version quirks (see the report).

**Suggested fix:** drop `&& f.nu == "latn"` (apply the latn currency symbols whenever the numbering system has none of its own).

**Repro test, `intl/number/zz_fable3_sys_test.go`:**

```go
package number

import "testing"

// SYS-9: the locale's currencyDecimal / currencyGroup symbols (fr-CH: ".")
// are only applied when the numbering system is latn. With another
// numbering system the other latn symbols of the locale are still used
// (fr-CH group "'"), but the currency decimal is not, so the amount is
// written with a decimal comma. ICU 78.3 / CLDR 48 (Node 22
// Intl.NumberFormat) gives "๕.๙๓ CNY" and "١٬٢٣٤٫... -> ٥.٩٣".
func TestFable3CurrencyDecimalOtherNumberingSystem(t *testing.T) {
	latn, err := New("fr-CH", Options{Style: "currency", Currency: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := latn.Format(5.93), "5.93\u00a0CNY"; got != want {
		t.Fatalf("latn: got %q want %q", got, want)
	}
	for nu, want := range map[string]string{
		"thai":     "๕.๙๓\u00a0CNY",
		"fullwide": "５.９３\u00a0CNY",
		"deva":     "५.९३\u00a0CNY",
	} {
		f, err := New("fr-CH", Options{Style: "currency", Currency: "CNY", NumberingSystem: nu})
		if err != nil {
			t.Fatal(err)
		}
		if got := f.Format(5.93); got != want {
			t.Errorf("fr-CH CNY numberingSystem=%s: got %q, want %q (as with latn digits and in ICU)", nu, got, want)
		}
	}
}
```

`go test -count=1 -run TestFable3CurrencyDecimalOtherNumberingSystem ./intl/number`

```
--- FAIL: TestFable3CurrencyDecimalOtherNumberingSystem (0.33s)
    zz_fable3_sys_test.go:29: fr-CH CNY numberingSystem=thai: got "๕,๙๓\u00a0CNY", want "๕.๙๓\u00a0CNY" (as with latn digits and in ICU)
    zz_fable3_sys_test.go:29: fr-CH CNY numberingSystem=fullwide: got "５,９３\u00a0CNY", want "５.９３\u00a0CNY" (as with latn digits and in ICU)
    zz_fable3_sys_test.go:29: fr-CH CNY numberingSystem=deva: got "५,९३\u00a0CNY", want "५.९३\u00a0CNY" (as with latn digits and in ICU)
```

## Earlier fixes in this area

- #335 (F-1, text/highlight stale tokens): holds. Pass 1's incremental-against-fresh harness passes at 7d956050 with 1,500 seeds for each of the 9 grammars.
- #339 (F-10, sys/tray menu ids): the D-Bus fix holds (read `sni.go` buildMenu and GetGroupProperties). The macOS backend has the same fault: SYS-6.
- The other 15 fixes are outside this area.

## Suspected or minor (not confirmed as bugs, not in the JSON)

- **web/html:** `ParseFragment("<form><form>x", <template>)` nests the second form. By the letter of the standard the fragment case has no template on the stack of open elements, so the form element pointer is set and the second `<form>` is ignored (x/net does that); Blink nests, as radlib does. Every other difference from x/net in 150,000 fragment parses (27 context elements) was traced to an x/net fault.
- **intl/number against Node 22 (ICU 78.3):** (1) `notation: "scientific"` or `"engineering"` with `minimumIntegerDigits` of 4 or more: ICU groups the padded mantissa (`0,001.831E1`), radlib does not (`0001.831E1`). (2) `notation: "compact"` with an explicit `useGrouping: "auto"`: V8 formats as min2 (`ja` 1000 gives `1000`), radlib follows ECMA-402 and groups (`1,000`); judged a V8 quirk. (3) A numbering system the locale does not define (nb or sv with arab, zh with arab currency, ko with arab): 36 of 500 locale/numbering-system pairs differ in which symbols or patterns fall back to the locale's latn set and which to root; CLDR JSON does not keep the root aliases, so this was not judged, apart from SYS-9. (4) `my` with `currencyDisplay: "name"` puts the name first where Node puts the number first; radlib's CLDR 48.2 data says `{1} {0}`, so this is data version.
- **web/css/property:** `all` and `any` (`&&`, `||`) track used alternatives in a 64-bit mask (`match.go` `1<<len(kids)-1`); a value definition with more than 64 alternatives in one group, only reachable through a registered `@property` syntax or `ParseSyntax`, would match wrongly. The step budget still bounds the work.
- **sys/fswatch (inotify):** the loop clears its rename-cookie map per read, so a rename whose MOVED_FROM and MOVED_TO land in two reads is reported as Remove plus Create instead of Rename with From. Not reproduced.
- **app/instance:** the accept loop returns on any `Accept` error (for example EMFILE), which closes `Messages` while the lock is still held; later launches then get no answer until restart. Not reproduced.
- **sys/portal:** `Session.Close` uses a background context, so it waits without bound on a portal that never answers.
- **sys/fileop:** `uniqueName` on a name ending in " (9223372036854775807)" wraps to a negative number (cosmetic). On Windows a directory rename across volumes may report ACCESS_DENIED rather than ERROR_NOT_SAME_DEVICE, which would skip the copy fallback (not checked on a machine).
- **text/vt:** OSC 1337 CurrentDir has no length cap of its own (hunt v2b noted it; bounded by the 8 MiB OSC cap).
- **text/intern:** the package doc's quick start still says `atom.NewTable` (stale name after #195; doc only).

## Coverage: every package in the area and how deeply

"Read fully" means every non-test, non-generated line of the files named. Fuzz runs are the package's own targets, 30 s each, 1 worker (61 targets, see the end).

**sys/** (macOS and Windows code traced by file and line; vtable slots, GUIDs and flag values checked from memory of the SDKs)
- assoc (all files incl. windows.go, darwin.go): read fully. SYS-8.
- autostart (incl. launchd_darwin.go), memfd, dirs (incl. known_windows.go), idle (incl. darwin.go), power (incl. darwin.go), netmon: read fully; nothing.
- dbus: client.go serve and dispatch read fully; the wire codec by its 3 fuzz targets and earlier passes.
- ffi: the Linux call-frame code read fully; nothing. The darwin files, dynlink and the assembly were not read closely.
- fileop (incl. Windows files): read fully; see suspected.
- fswatch (fswatch.go, poll.go, inotify_linux.go, kqueue_bsd.go, fileid_*.go): read fully. SYS-1, SYS-2.
- hotkey (portal and carbon_darwin.go): read fully. SYS-7.
- keyring: items, native, crypto, keychain_darwin.go read fully; keyring.go by pass 1.
- mpris, portal, pty (incl. open_darwin.go), serial (unix and windows files): read fully; nothing confirmed.
- notify: darwin.go read fully; notify.go, freedesktop.go, portal.go by pass 1.
- objc: read fully. trash: darwin.go read fully; xdg.go, windows.go by pass 1.
- tray: status_darwin.go and sni.go read fully. SYS-6.
- win32 (every wrapper file): read fully; nothing.
- `GOOS=windows`, `darwin`, `freebsd` `go vet` of sys, app, text, storage: clean. `GOOS=windows GOARCH=386 go build`: clean.

**app/**
- instance, pack, update (install.go; update.go and version.go by pass 1): read fully; nothing confirmed.
- build: release.go, glob.go, source.go, step.go, build.go and most of pack.go read; gosteps.go, app.go, ui.go skimmed only.

**storage/**
- kv: page, db, commit, tx, bucket, check, lock_* read fully; model test with variable-length keys (40 seeds). SYS-3.

**text/**
- buffer: buffer.go, mark.go read; pass 1's model harness re-run, passes. nav.go not read.
- fts: read fully; model test against a naive search (1,500 seeds of add, remove, save/load and AND/OR/NOT/phrase/prefix/field queries), race test; nothing.
- fuzzy: algo.go, fold.go, fuzzy.go, matcher.go, rank.go read fully; stroke.go (table) and span.go not; race test of Pattern.Match; nothing.
- highlight: highlight.go, tokenize.go read; #335 harness. grammars, themes: not read (data).
- hyphen: provenance only (SYS-5); engine not reviewed for bugs beyond its 2 fuzz targets.
- intern: read fully.
- ocr: windows.go read fully and traced (WinRT vtable slots, IIDs, the uintptrescapes rule): nothing. net.go and builtin.go allocation sizes checked; layout.go not read.
- regex: not read in this pass (pass 1 compared 460,000 patterns with V8); 2 fuzz targets.
- spell: property test (Misspellings offsets and agreement with Check, Add/Remove), race test with concurrent Add/Remove; provenance (SYS-5). The affix, compound and suggestion logic was not read.
- textenc: not read in this pass (pass 2 tested every encoding); 3 fuzz targets.
- vt: parser.go, query.go, clipboard.go, tcap.go, the file-medium part of graphics.go, keys/keys.go read fully; random test of escape sequences, resizes and every query method (20,000 seeds); reflow round-trip, tracked-position and search test (6,000 seeds). SYS-4. control.go, reflow.go, history.go, the rest of graphics.go, shellint.go, search.go, keys/kitty*.go: tested as above, not read line by line.

**unicode/**
- norm: compared with golang.org/x/text on 3 million strings (all four forms, IsNormal, Append, idempotence): equal except for code points newer than x/text's tables.
- segment, linebreak, width: 2 million strings: graphemes, words and sentences tile the text, First* agree with the iterators, GraphemeState agrees with Graphemes, Breaks agrees with Breaker and Segments, width.String equals the sum over clusters. Nothing.
- bidi: resolve.go read fully; bidi.go rules by its conformance tests and fuzz target.
- Table generators and tables: not read.

**intl/**
- number: 180,000 random option sets and values against Node 22 (ICU 78.3, CLDR 48). SYS-9 and the notes above. format.go symbol and pattern selection read; the rest not.
- plural (cardinal and ordinal, 50 locales x 400 numbers), reltime (50 locales x 3 styles x 2 numeric x 150 cases), list (50 locales x 9 option sets x 15 lists), collate (35 locales x 9 option sets x 4,000 string pairs): every result equal to Node's.
- datetime, displaynames, duration, message, locale: only a race test (six goroutines making and using formatters of every intl package) and their fuzz targets; not read. The authors' Node golden files cover datetime.
- internal/cldrdata, cldrgen, icuhook: not read.

**web/**
- css: cascade/custom.go, property/syntax.go, property/match.go read fully; the rest by its 6 fuzz targets (hunt 4 read the other files).
- fetch: headers.go read fully (fetch.go is types only). origin, sri: read fully. Nothing.
- html: ParseFragment against x/net/html, 150,000 inputs over 27 context elements (see suspected); pass 2 did whole documents. Tokenizer and tree builder not read line by line.

**script/js/ast:** wtf8 and scope read; nothing. **hash/xxhash:** not read in this pass (pass 1 compared streaming with one-shot); fuzz target.

**internal/**
- deadline, errs, lzmaopt, ppmdopt, rtable, ucd, utf8g: read fully; nothing.
- apicompat, testutil, docgen/fixmd: not reviewed (tools; hunt 4 read apicompat).
- sketch/... (27 packages): not reviewed. Nothing outside internal/sketch imports them, so they are not part of what 2.0 ships to users.

**Tools and gates run:** `GOARCH=386 go test -short` on intl, web, unicode, sys, app, internal, script: all pass. Race detector on the new tests for text/spell, text/fts, text/fuzzy and intl: clean. Existing fuzz targets, 30 s each: all 61 in the area pass (unicode 6, intl 11, text 22, web 11, hash 1, internal 1, storage 1, script 1, sys 6, app 1). Whole-repo gates (`go build ./...`, `go vet ./...`, `go test -race ./...`) were not run by me.

**Not reviewed at all (a later team should start here):** text/spell affix, compound and suggestion logic; text/hyphen engine; text/regex vm.go and onig.go; text/vt control.go, reflow.go and history.go line by line; text/ocr layout.go; text/buffer nav.go; intl/datetime, message, duration, displaynames, locale code; web/html tokenizer and tree builder code; web/css files other than the three named; app/build gosteps.go, app.go, ui.go; internal/apicompat; internal/sketch. Nothing in this area was run on a real macOS or Windows machine: SYS-1, SYS-6, SYS-7 and SYS-8 are traces.

## Handoff

- **Status:** Done (with the "not reviewed" list above).
- **Role and task:** engineer-reviewer and engineer-security-auditor, Claude Fable 5.2 (claude-fable-5-2); final pre-2.0 bug hunt, area SYS, radlib-go v2 7d956050.
- **Result:** 9 confirmed findings (4 medium, 5 low); 4 with failing tests run here, 1 with a test that needs Windows for its second half, 3 traces for macOS/BSD, 1 licence question.
- **Evidence:** this file, `findings/FABLE-3-SYS.json`, `repro-tests/radlib-go/{sys/fswatch,storage/kv,text/vt,intl/number,sys/assoc}/`. Commands and failing output are quoted in each finding. Platforms: Linux amd64 container only (386 by GOARCH for tests; Windows, macOS, FreeBSD by `go vet`/`go build` only).
- **Not done or not verified:** see "Not reviewed at all". The kqueue test (SYS-1) has never been run.
- **Risks and open questions:** SYS-5 needs Josh before 2.0 is tagged: it is the same kind of problem cad/dwg was removed for. SYS-4 matters only for terminals that turn FileMedia on.
- **Next:** engineer-lead takes SYS-5 to Josh; engineer-senior fixes SYS-3, SYS-4, SYS-9, SYS-2 with the repro tests as regression tests, and SYS-1, SYS-6, SYS-7, SYS-8 with a run on a Mac and a Windows machine (engineer-qa); I re-check the fixes.
