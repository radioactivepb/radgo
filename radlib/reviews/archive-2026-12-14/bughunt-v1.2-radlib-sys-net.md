# Bug hunt v1.2: radlib-go, everything except font/ doc/ text/ encoding/ image/ compress/ math/

Hunter: engineer-reviewer + engineer-qa, Opus 5.5, 2026-12-14. Worktree `~/work/wt/bh-lib-b` at origin/main 9f71a1db (detached).
Scope: `git diff v1.1.0..origin/main` in sys/ net/ auth/ unicode/ archive/ internal/ app/ (and the rest outside the excluded dirs):
sys/fileop (new), sys/ffi + dynlink 386, sys/dbus PeerUID, net/ssh write-failure/leak fixes, auth/oidc JWKS fetch, auth/jose
MaxCandidateKeys, unicode/segment GraphemeState, archive/sevenzip PPMd check + internal/ppmdopt, net/mimesniff 32-bit fix.
Checked against open issues (none of these is filed). Linux cloud only (root); Windows and macOS by reading.

**Count: 1 high, 2 medium, 7 low.**

| id | sev | package | file:line | bug | proof | fix |
|---|---|---|---|---|---|---|
| H1 | high | sys/fileop | fileop.go:415-443 (place), 427 | Copy/Move of a folder holding `README` and `Readme` to a case-insensitive destination (exFAT/FAT USB stick, NTFS, default macOS APFS, SMB) silently overwrites one with the other; a cross-device Move then deletes both sources, so one file is lost for good. Move and Copy return nil. | probe on a case-insensitive FUSE mount (below) | M |
| M1 | medium | sys/fileop | fileop.go:600-604, 427, 760-773 | Two sources with the same base name plus a remembered Replace (applyAll): the second replaces the first one this same call just moved there; with Move the first source is gone. | probe test (below) | S-M (same fix as H1) |
| M2 | medium | sys/fileop | fileop.go:848-850 | `os.Chmod` on the temp file is fatal: on file systems that refuse chmod (gvfs MTP phones / SMB FUSE mounts, sshfs to some servers) every Copy and cross-device Move fails, nothing is copied. `cp` succeeds there. Chtimes errors are already ignored. | FUSE mount whose chmod returns ENOTSUP (below) | S |
| L1 | low | sys/fileop | fileop.go:438, 920-928 | KeepBoth across kinds numbers by the existing item's kind: file `report.pdf` meeting a folder `report.pdf` becomes `report.pdf (2)` (extension lost); a folder `a.b` meeting a file becomes `a (2).b`. | probe | S |
| L2 | low | sys/fileop | fileop.go:369-371, 600 | Merge Move where a destination child is a hard link to the source child: `rename` of two links to one inode is a POSIX no-op, so the source file and its folder stay, and Move returns nil (silent partial move; nothing lost). | probe | S |
| L3 | low | sys/fileop | fileop.go:304-321 | `Move([a, a/b], dst)`: a is moved (with b), then the call fails with `lstat a/b: no such file`. Nothing lost, but an error after full success. | probe | S |
| L4 | low | sys/fileop | fileop.go:305, 594, 607, 778, 889 | Cancellation is not honoured during `measure` (whole-tree walk before any work, and again before every Move rename and every Skip) nor `checkMovable`; on a big tree on a network share the call ignores ctx for a long time. | reasoning | S |
| L5 | low | sys/fileop (doc) | fileop.go:27-38, 92-94 | Copy and cross-device Move drop Windows alternate data streams, including `Zone.Identifier` (Mark of the Web), and on macOS Copy also drops the quarantine xattr: copying a downloaded program strips the OS's download warning. Doc only says "extended attributes" and mentions quarantine only for Move. | reasoning | S (doc) |
| L6 | low | sys/ffi | ffi_linux.go:163-169, 187-193, 205-211 | `Open`/`Sym` call `dlerror` in a second cgocall without `LockOSThread`; dlerror is per-thread, so after a goroutine migrates the message is empty or another call's (`ffi: dlopen x: `). Pre-existing on amd64, now on 386 too. | reasoning | S |
| L7 | low | sys/ffi | narrow_regs.go:25-30, ffi_darwin.go Bool | darwin/arm64: Apple's ABI packs a 1-byte bool stack argument into 1 byte; `Bool` (via `Int`) takes an 8-byte slot, so a Bool followed by Bool/Int32/Float32 on the stack (past 8 int args) lands at the wrong offset. The new Int32 doc states the 8-byte behaviour as correct. | reasoning (no Mac) | S |

## Details

### H1 (high): case-insensitive destination: one of two same-name-but-case files is lost

`place` (`fileop.go:415-443`) treats any existing `dst` below a merge or a freshly created folder as a conflict with an
earlier destination item and, for same kind, Replaces it without asking (`top` false, `res = Replace`). When the
destination file system folds case (or Unicode normalisation, as APFS and SMB do), the "existing" item is the copy of a
*sibling source* that this very operation wrote a moment earlier. The second file silently replaces the first. For a
cross-device Move both source files are in `o.pending` unchanged, so `removeCopied` deletes both: the first file's
content is gone everywhere.

Proof: a case-insensitive, case-preserving passthrough FUSE file system (fusepy + libfuse2, probe only, at
`/root/probe/cifs.py`), mounted at `/root/probe/mnt`; source on /tmp (so the Move is a real EXDEV cross-device move).
Probe test (removed afterwards), `src/P/README` = "upper", `src/P/Readme` = "lower", default options:

```
move=false err=<nil>
  dest README = "lower"
  source left: 2 entries
move=true err=<nil>
  dest README = "lower"
  source left: 0 entries (open .../P: no such file or directory)
```

This is the main file-manager case "move my folder to the USB stick". Other routes, reasoned only: NFC vs NFD names
(`café`) to APFS or SMB; Windows trailing dot/space names; a WSL / per-directory case-sensitive folder moved to a
normal NTFS folder.
Fix: remember the identities (or the destination paths, compared after `Lstat` + `SameFile`) of every item this call
created; when a conflict's `dst` is one of them, never Replace: use KeepBoth (`README (2)`) or return an error
naming both sources. Add a test with a fake case-folding hook or a `t.Skip` test on a casefold mount.

### M1 (medium): Replace-all overwrites an earlier source of the same call

Same root cause at top level. `Move([a/y, a/x, b/x], dst)` where only `dst/y` exists; `OnConflict` answers Replace with
applyAll for `y`. `a/x` is renamed to `dst/x`, then `b/x` meets `dst/x`, the remembered Replace applies without
asking, and `rename(b/x, dst/x)` replaces it. Probe output: `err=<nil> asked=1 dst/x="b's x" a/x exists=false`:
the user's `a/x` is gone. Without applyAll the user is asked "dst/x exists" about a file that did not exist when they
started, which also misleads. Fix: as H1 (items this call created are not "existing" destinations).

### M2 (medium): chmod failure aborts Copy

`copyFile` returns the `os.Chmod(tmp, ...)` error (`fileop.go:848-850`) and removes the temp file, while the next
line ignores `os.Chtimes` errors. Proof: FUSE mount whose chmod returns ENOTSUP (`/root/probe/nochmod.py`):
`cp` works, `cp -p` warns "preserving permissions ... Operation not supported", and
`Copy` returns `chmod .../.fileop-3419567505: operation not supported` with nothing copied; Move the same. gvfs
(MTP phones, `smb://` via gvfsd-fuse) behaves like this, so a GNOME user cannot copy to a phone.
Fix: ignore chmod errors (or ignore ENOTSUP/EPERM/ENOSYS), as for Chtimes; doc "permission bits kept where the file
system allows".

### L1-L3 probes (plain Linux tmp dirs)

- L1: dest has folder `report.pdf`, `Copy(src/report.pdf file, dest, nil)` -> entries `report.pdf` (dir),
  `report.pdf (2)` (file). `UniqueName` stats `dst` (the existing item) to decide whether to keep the extension. Fix:
  pass the source's kind to the numbering (internal helper), keep `UniqueName` as is.
- L2: `dst/P/x` hard link of `src/P/x`, `Move([src/P], dst, Replace)` -> `err=<nil>`, `src/P/x` still there. Fix:
  in `place`, `SameFile(li, d)` below a merge -> treat as moved (remove the source name with `os.Remove` after the
  check) or skip it and report.
- L3: `Move([a, a/b], dst)` -> `lstat .../a/b: no such file or directory`. Fix: drop sources inside an earlier source
  (or a missing source whose parent was moved) before starting, or document.

### L6 (ffi dlerror)

`Open`: `f.Call(dl.Dlopen)` then `dlerror()` makes a new `runtime_cgocall`; nothing pins the goroutine to the thread
between them. glibc's dlerror state is thread-local. Fix: `runtime.LockOSThread()` / `defer UnlockOSThread()` around
each dlopen/dlsym + dlerror pair (or a single trampoline call that does both).

### L7 (darwin/arm64 Bool on stack)

Apple arm64 "Writing ARM64 code for Apple platforms": stack arguments use their natural size and alignment, a bool
takes 1 byte. `Bool` calls `Int`, which past the 8 int registers calls `Stack` (8-byte slot, `half` cleared). Fix:
route a stack Bool through a 1-byte packer like `pack4`, or document Bool as unsupported past the int registers on
darwin/arm64. No Mac here: unverified.

## Checked, no new bug found

- sys/fileop beyond the above: temp-file + rename, set-aside restore on error/panic/Goexit, cancel between chunks
  (temp removed, old item restored), cross-device sync before source removal, `removeCopied` guards, link-chain
  guard, into-itself by identity, Windows `crossDevice` (errno 17 via `LinkError.Unwrap`), `os.Rename` = MoveFileEx
  REPLACE_EXISTING (dir-over-file goes through set-aside, so Windows never needs to rename over a folder), Windows
  junction / cloud-file reparse handling in Go 1.24 `Mode()` (only name surrogates become irregular), darwin
  `File.Sync` falls back from F_FULLFSYNC on ENOTSUP. Earlier review (takeover-133) findings stay fixed.
- sys/ffi 386: trampoline frame offsets (136/140/144/176/180), 16-byte alignment, FXAM empty test (0x4100 under mask
  0x4500), callee-popped struct pointer, fake-cgo frames against Go 1.24.7 runtime/cgo. Dynlink 386 tests run and
  pass here with `libc6-i386` (`RADLIB_386_LOADER=/usr/lib32/ld-linux.so.2`).
- sys/dbus PeerUID: closed conn gives `net.ErrClosed` (poll.ErrNetClosing), 386 uid wrap matches `os.Getuid`,
  non-Linux and non-Unix errors as documented.
- net/ssh: `fail` and `OpenSessionContext` both take `c.mu`, so no channel is added after the failure snapshot;
  double Close and Close after a failed write return nil as documented.
- auth/oidc: single-flight fetch, results published before `close(done)`, stale-while-refresh, StaticKeySet paths.
  auth/jose candidate-key cap. unicode/segment GraphemeState vs FirstGrapheme rule by rule (same GB9c variant in
  both). sevenzip PPMd check / ppmdopt (same Resolve as compress/ppmd). mimesniff isMP4 32-bit compare.

## Gates (run by me, worktree at 9f71a1db)

- `CGO_ENABLED=0 go build ./...`: ok
- `go vet ./sys/... ./net/ssh/ ./auth/... ./unicode/... ./archive/sevenzip/ ./internal/ppmdopt/ ./net/mimesniff/`: ok;
  `GOOS=windows|darwin|freebsd go vet` on sys/dbus sys/fileop net/ssh auth/oidc: ok; `GOOS=darwin GOARCH=arm64 go vet ./sys/ffi/...`: ok
- `CGO_ENABLED=1 go test -race -count=1` on sys/fileop sys/dbus net/ssh auth/... unicode/segment net/mimesniff
  internal/ppmdopt archive/sevenzip: all ok
- `GOARCH=386 go test -short -count=1` on the same plus sys/ffi/...: all ok; run386 child with i386 glibc: PASS
- Probes were throwaway `zz_probe*_test.go` files in the worktree, deleted; FUSE probe scripts under `/root/probe/`.

## Not verified

Real Windows, real macOS, real exFAT/NTFS/APFS/MTP media (H1 and M2 were shown with FUSE stand-ins), real 32-bit machine.
