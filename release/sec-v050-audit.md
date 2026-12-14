# Security audit: v0.5.0 release range

Auditor: security-auditor (RadLib Security Auditor session). Date: 2026-12-09 (US Central).

Range audited:

- radlib-go `v0.4.0` (3c8cce3) .. `main` (dcf92ea): 106 files, +10079/-607.
- radui-go `v0.3.0` (0236f07) .. `main` (4e99158): 24 files, +785/-222.

`cad/dwg` and `feat/dwg` were not opened. `feat/scan` was not touched.

## Verdict

**Block the tag** until two fixes that already have branches are merged:
`fix/webauthn-fail-open` (8d9f296) and `fix/pkcs12-no-mac` (71e3909).
Both are fail-open defaults in authentication and key handling, both are one
commit ahead of main, and neither is on main at dcf92ea.

After those two land, the verdict becomes **tag with known issues**: finding
S1 below and the three known limits (regex, matroska, archive/extract) should
either be fixed or be listed in the release notes. Nothing found in the range
itself is worse than Medium.

## Findings in the range

### S1 (Medium): doc/pdf object-stream offsets overflow and refund the decode budget

- Where: `doc/pdf/reader.go:882` (`os.offs = append(os.offs, first+b.i)`) and
  `doc/pdf/reader.go:839` (`n := l.offset() - off`, then `r.decoded += n`).
- New in the range (lazy object-stream parsing).
- What happens: an object-stream header entry may give any offset up to
  2^63-1. `first+b.i` wraps to a negative `off`. `objStreamObject` only
  refuses `off > os.size`, the lexer clamps the seek to 0, and
  `n = l.offset() - off` wraps too. One such entry leaves `Reader.decoded`
  near -2^63 (every later decode is then refused: the file breaks itself,
  harmless). Two such entries wrap back and leave `decoded` lower than
  before by about twice `/First`. Each further pair refunds the same again,
  at a cost of about 50 header bytes per pair. A crafted file therefore
  gets as much of `Options.MaxDecodeTotal` back as it likes, and the
  total-decode limit (16 GB by default, or whatever the caller set) stops
  bounding work. `MaxStreamSize` per stream still applies. The entry also
  resolves to whatever object sits at offset 0 of the stream (the header's
  first number) instead of null.
- Failing test (package `pdf`, uses the helpers in `budget_test.go`); on
  dcf92ea it prints `decoded after one entry=-9223372036854775518, after
  two=-204533 (stream is 204855 bytes)`:

```go
func TestObjStmOffsetOverflow(t *testing.T) {
	hdr := "100 9223372036854775807 101 9223372036854775806 " + strings.Repeat(" ", 200<<10)
	z := flateStream(fmt.Sprintf("/Type /ObjStm /N 2 /First %d", len(hdr)), []byte(hdr+"[1 2 3]"))
	doc := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		z,
	)
	r, err := Open(bytes.NewReader(doc), int64(len(doc)), &Options{MaxDecodeTotal: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.xref[100] = xrefEntry{kind: 2, off: 4, idx: 0}
	r.xref[101] = xrefEntry{kind: 2, off: 4, idx: 1}
	r.mu.Unlock()
	r.Object(Ref{Num: 100})
	r.Object(Ref{Num: 101})
	r.budgetMu.Lock()
	d := r.decoded
	r.budgetMu.Unlock()
	if d < int64(len(hdr)) {
		t.Fatalf("decode budget refunded: charged %d for a %d-byte stream", d, len(hdr)+7)
	}
}
```

- Suggested fix: in `loadObjStream`, treat an entry with
  `b.i > int64(len(data))-first` as out of range (store an offset past
  `os.size`, which `objStreamObject` already answers with null) so the sum
  cannot wrap; and in `objStreamObject` refuse `off < 0` and never charge a
  negative `n`.

### S2 (Low): app/build follows redirects to plain http with the token and for the runtime download

- Where: `app/build/release.go:215` (Publish uses `http.DefaultClient` when
  `ForgejoRelease.Client` is nil) and `app/build/pack.go:210` (AppImage
  runtime download). `secureURL` (`app/build/pack.go:244`) checks only the
  first URL.
- By reading, not by test: `net/http` follows an https to http redirect, and
  it keeps the `Authorization` header when the redirect stays on the same
  host name. A server (or a proxy in front of it) that answers with a
  redirect to `http://` on its own name gets the release token sent in the
  clear; a redirect of the runtime download to http lets a network attacker
  swap an unpinned runtime. Both need the https server itself to send the
  redirect, so this is hardening, not an open hole.
- The file was only lightly changed in the range; the behaviour is older.
- Suggested fix: give both requests a client whose `CheckRedirect` runs
  `secureURL` on each hop (wrap a caller-supplied `Client` the same way).

### S3 (Low): radui-go release builds use an unpinned AppImage runtime

- Where: radui-go `build.go` (the `AppSpec` it passes to `Builder.App` sets
  no `AppImage.RuntimeSHA256`); radlib-go `app/build/pack.go:28` and
  `:101-110`.
- An empty `RuntimeSHA256` means "trust whatever the URL serves", and the
  default URL is a `continuous` release that is rebuilt in place. The field
  and its warning were added in this range, so the default is documented,
  but the first AppImages built for radui v0.5.0 would still start with an
  unverified runtime.
- Suggested fix: pin the two runtimes in radui-go's `build.go` before
  building release AppImages (PLAN.md already lists this as a junior task).

### S4 (Informational): web/origin trusts the stored reason byte

- Where: `web/origin/origin.go:673` (`IsPotentiallyTrustworthy` returns true
  for an opaque origin whose reason is `ReasonFile`) and `:965`
  (`UnmarshalBinary` accepts any reason from 1 to 7).
- The type's comment says the reason is informational and ignored by
  comparisons, yet it decides trustworthiness, and it round-trips through
  the binary encoding. Anyone who can alter stored origin bytes can turn an
  opaque origin into a "potentially trustworthy" one. Callers that persist
  origins already have to protect that storage, so no change is required;
  the godoc of `UnmarshalBinary` and of `NewOpaqueFromNonce` should say that
  the reason carries trust.

## Checked and found sound

- `compress/zstd`: the new `ReaderOptions.MaxWindow`. Zero means the 128 MiB
  default, values outside [1 KiB, 128 MiB] fail the constructor, and every
  `decoder` literal sets `maxWindow` (a missing one would refuse every
  frame, not accept it). Single_Segment frames are held to the same limit.
- `doc/pdf`: CMap entry and range caps, `/W` and `/W2` work caps, path
  segment cap, predictor row length computed in 64 bits and cut to the
  data, the stray-delimiter loop that replaced recursion, the end-marker
  cache, object-stream eviction, RC4 key length clamp. Only S1 found.
- `encoding/plist`: saturating budgets on 32-bit, cycle and depth checks in
  `Marshal`, stricter integer parsing.
- `cad/dxf`, `encoding/desktopentry`, `cad/cleanup`, `cad/drawing`,
  `font/outlinetext`, `text/textenc`: no new exposure to untrusted input
  beyond bounded maps keyed by table entries that were already limited.
- `net/http3`: connection cache keyed by server name and address, GOAWAY
  retry closes the old body and takes a fresh one. `net/httpcache`:
  `DiskStore` now counts and evicts only its own files (two hex characters,
  then 64 lower-case hex characters or `.tmp-`), so a `Dir` shared with
  other files no longer has them deleted; zero `MaxBytes` and
  `MaxEntryBytes` mean bounded defaults.
- `web/origin`: opaque origins compare by nonce only, tuples are validated
  and re-serialized on decode, `FromHeader` requires an exact round trip,
  `RelateChain` fails closed on invalid targets, binary input is capped at
  2.3 KiB.
- `app/build`: versions that reach file names are limited to
  `[0-9A-Za-z.+-]` and cannot start with a dot or dash, so a git tag cannot
  steer an output path; `TagPrefix` refuses glob characters; git runs with a
  fixed argv and a timeout. Versions given to MacApp and Flatpak go through
  the plist and XML encoders, not into paths.
- `app/instance`: frame body is read through a `LimitReader` instead of
  allocating the claimed size first.
- `sys/memfd`: the fallback file is made with `O_EXCL|O_NOFOLLOW`, mode
  0600, and unlinked at once. `sys/ffi`, `sys/objc`: NUL bytes refused
  before C sees a name, pointer arguments kept alive across the call,
  callee-saved registers restored in the stubs. `sys/win32`: DLLs load from
  System32 only; the handle slice is passed as a pointer. `sys/dirs`:
  relative home directories are dropped. `sys/assoc`: IDs, schemes and MIME
  types are validated before they reach file names and `mimeapps.list`;
  targets starting with `-` cannot be read as options by `open` or
  `xdg-open`.
- radui-go: Objective-C pool calls pinned to their thread, invalid UTF-8
  replaced before `NSString`, menu dismissal fix, notes app key handling.
  Nothing that parses untrusted input or handles credentials.

Fuzzing: nine targets ran 20 seconds each on dcf92ea with no failure
(see "Evidence" in the handoff): pdf `FuzzOpen`, `FuzzObject`, `FuzzFilter`;
zstd `FuzzDecodeOptions`, `FuzzSeekable`; plist `FuzzUnmarshal`; origin
`FuzzUnmarshalBinary`, `FuzzFromHeader`; dxf `FuzzRead`. Twenty seconds is a
smoke run, not coverage.

## Known issues, status on main dcf92ea

Not re-reported; listed so the sign-off can be checked.

| Issue | Status |
|---|---|
| auth/webauthn: zero `Session.Expires` accepted, allow list | Open on main (`auth/webauthn/webauthn.go:313` still skips a zero `Expires`). Fix on `fix/webauthn-fail-open` (8d9f296), not merged. **Blocks the tag.** |
| crypto/pkcs12: file with no MAC accepted | Open on main. Fix on `fix/pkcs12-no-mac` (71e3909), not merged. **Blocks the tag.** |
| text/regex: `BacktrackLimit` 0 means unbounded | Open on main (`text/regex/regex.go:38`). No branch seen. |
| media/matroska | Not checked: my brief names the package only, and no fix branch for it is on the remote. Treated as open. |
| archive/extract: `MaxBytes` 0 means no limit | Open on main (`archive/extract/extract.go:42`, `:311`). Not assigned. |

I will confirm the two blocking fixes in the code once their branches are on
main, and re-check the other three if they land before the tag.

## Records

- Secrets: every added line and commit message in both ranges was searched
  for token patterns (Gitea/GitHub/GitLab/AWS/Slack keys, private-key
  headers, JWTs, 40- and 64-digit hex strings, `token|secret|password|
  api key = "..."` assignments, URLs carrying a password) and for the live
  `$RADON_GIT_TOKEN` value. No hits except five test URLs of the form
  `https://user:...@example.com` in `web/origin/origin_test.go` and
  `web/origin/example_test.go` (commits 9f79761, 63c1394), which are fixtures
  for "credentials are never serialized". radui-go `build.go` reads the
  token from the environment.
- Licences: no vendored code, data tables or third-party test corpora were
  added in either range. The only new test data are four fuzz corpus files
  under `web/origin/testdata/fuzz/`, generated by `go test -fuzz`. No binary
  files were added.
- radui-go `go.mod` requires radlib-go at pseudo-version
  `v0.4.1-0.20261209060505-dc7a46cde6d4`, 128 commits behind radlib main. A
  matched v0.5.0 pair needs it moved to `v0.5.0` (release checklist item),
  otherwise radui v0.5.0 ships without the fixes merged since.

## Limits of this audit

- Read by one auditor in one pass; the diff was read in full for non-test
  code except `app/build/ui.go` (skimmed: terminal drawing and a 4 MiB log
  tail) and `font/outlinetext/holes.go` (geometry, no parsing).
- Darwin and Windows code was read, not run: no such machines here.
- S2 is from reading `net/http`'s redirect rules, not from a test.

## Addendum 1 (2026-12-09, about 10:40 AM CT): verdicts given after the audit

The overall verdict is unchanged: block the tag until
`fix/webauthn-fail-open` and `fix/pkcs12-no-mac` are on main, then tag with
known issues.

### Fix branches read ahead of their merge

Read with `git diff origin/main...<branch>` (non-test code); `go test
-count=1` on each head passed for its package on linux/amd64. No `-race`,
386 or vet run by me. Not yet confirmed on main.

| Branch | Head | Result |
|---|---|---|
| `fix/webauthn-fail-open` | 03dd16f | Closes the issue. Zero `Session.Expires` fails closed (`ErrSessionExpired`); `VerifyAssertion` checks the allow list and the session user; a nil session is an error; the break is in `api-breaks.txt`. |
| `fix/pkcs12-no-mac` | 71e3909 | Closes the issue. No MacData is refused with `ErrNoMAC` unless `DecodeOptions.AllowNoMAC`; zero options mean bounded defaults; key-derivation work is charged before it runs, and the PBES2 cost reader matches `crypto/pkcs8`, which still caps each derivation. |
| `fix/extract-zero-limits` | 3f53c4f | Closes the issue. Zero `MaxBytes` and `MaxFiles` mean 4 GiB and 65,536; only a negative value is unlimited; both breaks are in `api-breaks.txt`. |

Not read: the matroska and regex fixes, `fix/pdf-objstm-offset` (S1) and
`fix/build-redirect-http` (S2).

### auth/webauthn, older behaviour found by the reviewer and QA

- **W1 (Medium, conditional): a stored credential with an empty `UserID`
  skips the user-handle and session-user checks** (`webauthn.go:622` and
  `:680` on 03dd16f), in `FinishLogin` and `VerifyAssertion`. The signature
  is still verified against the stored key and the package never creates
  such a credential, so it matters only to an app that holds imported
  credentials without a `UserID` and takes the identity from the user handle
  or `s.UserID` instead of from the returned credential. Does not block.
  Suggested fix: fail when `cred.UserID` is empty and a user handle or
  `s.UserID` is present, listed in `api-breaks.txt`. Read in the code; QA's
  probes not re-run by me. The lead accepted it as a known issue for v0.5.0
  (DECISIONS.md, 67795a6). Release note rule: take the user from the
  returned `Credential`, never from the user handle, and store a `UserID` on
  every imported credential.
- **W2 (Low): an empty credential ID is accepted when the allow list is
  empty.** It needs a stored credential with an empty ID and its private
  key. Does not block; a one-line rejection of zero-length IDs fixes it.
  Accepted with W1.

### media/matroska

`fix/matroska-content-encoding` at 6616464 must not merge as it is: by the
reviewer's report it adds a quadratic CPU cost from unbounded
ContentEncodings and can return encrypted bytes as frames. If it is not
ready, v0.5.0 can go with matroska listed as a known issue; main's
behaviour is the smaller risk. Not read by me.

### archive/extract, older behaviour found by the reviewer

From the reviewer's report; not reproduced by me. Neither blocks.

- **E1 (Low to Medium): parent directories made for a deep entry are not
  counted toward `MaxFiles`** (`extract.go:306`): one entry 2,000 levels
  deep made 2,002 inodes under `MaxFiles: 1`, in quadratic time. Suggested
  fix: count each directory actually created and cap path depth.
- **E2 (Low): entries skipped by `OnEntry` are still decompressed and not
  charged to `MaxBytes`.** A doc line saying `MaxBytes` bounds bytes written
  only is enough for v0.5.0.

If neither is fixed before the tag, the release notes should say that the
default limits bound bytes written and entries, not directories created for
deep paths or the decompression of skipped entries.

## Addendum 2 (2026-12-09, about 10:45 AM CT): matroska inflated-block cap

From the reviewer's report on `fix/matroska-content-encoding` at fa87b80
(Changes required again); the branch was not read by me.

- The two blockers the reviewer names (nested zlib steps in one scope; decoded
  CodecPrivate unbounded across tracks) should be fixed as proposed: one zlib
  step per scope, and a total CodecPrivate budget of 64 MiB. I agree both
  block that branch from merging. They do not block the tag: main does not
  have the branch.
- **The 256 MiB per-block inflated cap is too high as a fixed default.** One
  small block may then cost 256 MiB of memory and most of a second of CPU,
  and a file may hold many. Verdict: acceptable only as an upper bound a
  caller may raise to. The default should be 64 MiB or less (the reviewer
  reports elements are already held to 64 MiB, so a decoded block has no
  reason to exceed what a stored one may be), with the usual rule that zero
  means the default and the limit cannot be turned off by a zero value. If
  the reader exposes no options yet, use a fixed 64 MiB.
- Severity if it ships at 256 MiB: Low to Medium (memory and CPU pressure
  from a small file, bounded per block). Not a tag blocker on its own.

## Addendum 3 (2026-12-09, about 10:50 AM CT): archive/extract zero limits confirmed on main

Confirmed on radlib-go main at 10110bf. Verdict for this item: fixed.

- `git branch -r --merged origin/main` lists `fix/extract-zero-limits`.
- `archive/extract/extract.go:273-277`: a zero `MaxBytes` or `MaxFiles`
  becomes `DefaultMaxBytes` (4 GiB) or `DefaultMaxFiles` (65,536); lines 302
  and 345 enforce the limit when positive, so only a negative value is
  unlimited. A nil `*Options` gets the defaults too (probe test of mine,
  not committed: zero options defaulted, negative kept).
- `api-breaks.txt` has both lines.
- `go test -count=1 -race ./archive/extract/` ok; `GOARCH=386 go test
  -count=1 ./archive/extract/` ok (linux, this container). The branch's own
  tests `TestZeroMaxFilesFailsClosed` and `TestZeroLimitsUseDefaults` are on
  main.

E1 and E2 (Addendum 1) are still open. The overall verdict is unchanged:
block until the webauthn and pkcs12 fixes are on main.

## Addendum 4 (2026-12-09, about 10:55 AM CT): S1 fix re-checked; new finding S5

### S1 fix, `fix/pdf-objstm-offset` at 65de879 (approved by the reviewer, not yet on main)

Closes S1. An entry offset past the stream is stored as `os.size+1` (null),
`objStreamObject` refuses `off < 0`, and a negative charge is clamped to 0.
My S1 test passes on the branch: `decoded after one entry=205114, after
two=205114 (stream is 204855 bytes)`. `go test -count=1 -race ./doc/pdf/`
ok; `GOARCH=386 go test -count=1 ./doc/pdf/` ok. To be confirmed on main.

### S5 (Medium on 32-bit targets, none on 64-bit): doc/pdf panics on a large object-stream index

Found by the reviewer; reproduced by me on main 10110bf. I missed it in the
first pass. The condition is older than the range.

- Where: `doc/pdf/reader.go:714`,
  `if int(idx) < len(os.nums) && os.nums[idx] == num`.
- `idx` is the `uint32` index from a type-2 cross-reference entry. On
  386 and 32-bit arm, `int(idx)` is negative for `idx >= 2^31`, the length
  check passes, and `os.nums[idx]` panics. A small crafted PDF crashes any
  32-bit program that resolves the object; the reader has no recover.
- Evidence: with `r.xref[100] = xrefEntry{kind: 2, off: 4, idx: 1 << 31}` on
  a one-member object stream, `GOARCH=386 go test` panics with `index out of
  range [2147483648] with length 1`; the same test passes on amd64.
- Fix: compare without narrowing, `uint64(idx) < uint64(len(os.nums))`.
- Verdict: does not block the tag by itself (32-bit only, a crash and not
  memory corruption), but it is a one-line fix to a parser crash on hostile
  input and 386 is a target the project vets and tests: fix it before the
  tag, in its own small branch with the 386 regression test. If it cannot
  land, list it in the release notes as a known issue for 32-bit builds.

## Addendum 5 (2026-12-09, about 11:00 AM CT): webauthn and S1 confirmed on main

Checked on radlib-go main at 25620e9. `git branch -r --merged origin/main`
lists `fix/webauthn-fail-open` and `fix/pdf-objstm-offset`.

- **auth/webauthn: fixed.** `webauthn.go:327` rejects a zero
  `Session.Expires` with `ErrSessionExpired`; `:315` and `:584` refuse a nil
  session; `VerifyAssertion` calls `checkAllowed` (`:677`), which never
  matches a zero-length ID against a non-empty list (`:639`). The break is
  in `api-breaks.txt`. Regression tests on main: `TestZeroExpiresRejected`,
  `TestVerifyAssertionAllowList`, `TestFinishLoginNilSession`,
  `TestAllowListEmptyID`. W1 and W2 (Addendum 1) remain, accepted as known
  issues.
- **S1 (doc/pdf decode-budget refund): fixed.** `reader.go:807`, `:840` and
  `:889` carry the three guards. My S1 test passes on main: `decoded after
  one entry=205114, after two=205114 (stream is 204855 bytes)`.
- `go test -count=1 -race ./auth/webauthn/ ./doc/pdf/` ok;
  `GOARCH=386 go test -count=1` on both ok (linux, this container).

### Where the verdict stands

**Still block**, on one item: `fix/pkcs12-no-mac` is not on main (the lead
reports a change to its defaults and PBMAC1 handling is in progress; I will
read the new head before confirming). After it lands the verdict is **tag
with known issues**:

| Item | State |
|---|---|
| S5 doc/pdf index panic on 32-bit | Fix in progress on `fix/pdf-objstm-idx-386`; wanted before the tag, otherwise a release note |
| S2 app/build redirects to http | Fix branch `fix/build-redirect-http`; not read yet |
| S3 radui-go unpinned AppImage runtime, S4 web/origin reason byte | Release notes |
| W1, W2 webauthn | Accepted known issues (DECISIONS.md) |
| E1, E2 archive/extract | Open; release notes unless fixed |
| text/regex `BacktrackLimit` 0, media/matroska | Open; release notes unless fixed |

## Addendum 6 (2026-12-09, about 11:05 AM CT): S5 fix read ahead of merge

`fix/pdf-objstm-idx-386` at e85b863 (in review, not on main): closes S5.
`doc/pdf/reader.go:714` now compares `idx < uint32(len(os.nums))`, and the
same narrowing in `doc/pdf/cmap.go` (`int(off) < len(r.list)`) is fixed the
same way. `GOARCH=386 go test -count=1 ./doc/pdf/` ok on the branch. A
search of `doc/pdf` for other `int(idx)` or `[idx]` uses found only the
guarded ones. To be confirmed on main.

## Addendum 7 (2026-12-09, about 11:10 AM CT): S5 confirmed on main

Checked on radlib-go main at 82634aa; e85b863 is an ancestor of main.
**S5: fixed.** `doc/pdf/reader.go:714` reads
`idx < uint32(len(os.nums))`, `doc/pdf/cmap.go:128` reads
`off < uint32(len(r.list))`, and the 386 regression test is in
`doc/pdf/budget_test.go`. `GOARCH=386 go test -count=1 ./doc/pdf/` ok;
`go test -count=1 -race ./doc/pdf/` ok.

The verdict is unchanged: block on `fix/pkcs12-no-mac` only.

## Addendum 8 (2026-12-09, about 11:15 AM CT): M1, doc/markdown footnote recursion (blocks the tag)

### M1 (High): a self-referencing footnote kills the process

Found by the reviewer; reproduced by me on main 82634aa. Older than the
range (the file is unchanged since v0.4.0), so it was outside my first pass.

- Where: `doc/markdown/autolink.go:236-239`, `collectFootnotes`. A
  definition is marked as seen (`counts[def]++`) only after `visit(def)`
  returns, so a definition that references itself (or two that reference
  each other) recurses without end.
- Impact: `fatal error: stack overflow`, which no `recover` can catch: the
  whole program dies. Twenty bytes of untrusted Markdown are enough, on
  every platform, with the default options (`ToHTML(src, nil)`), and
  `SafeHTML` does not help.
- Evidence (package `markdown`, main 82634aa): `ToHTML([]byte("[^1]: a
  [^1]\n\n[^1]\n"), nil)` ends with `runtime: goroutine stack exceeds
  1000000000-byte limit` / `fatal error: stack overflow`.
- Fix: mark the definition as visited before descending (for example a
  `seen` set, or assign `def.Index` and test that), with this input and a
  two-footnote cycle as regression tests.
- Verdict: **blocks the tag.** It is not a regression, but it is an
  unrecoverable crash from untrusted input in a package whose docs offer a
  mode for untrusted input, and the fix is one line.

### Where the verdict stands

Block on two items: `fix/pkcs12-no-mac` on main, and the M1 fix on main.

## Addendum 9 (2026-12-09, about 11:20 AM CT): matroska notes from the reviewer

From the reviewer's report on `fix/matroska-content-encoding` at f39ffd3;
not read or reproduced by me. None of these blocks the tag.

- Nested zlib steps and the CodecPrivate heap bound are reported fixed.
- The CodecPrivate budget charges nothing for a track that fails (about
  3.6 s per MB of hostile Tracks in `NewReader`): must be fixed on that
  branch before it merges, since the branch introduces the budget.
- Older, on main (`media/matroska/reader.go:745`): the header-stripping
  prefix has no cap and every block copies it, quadratic at about 0.95 s
  per MB. Low to Medium (CPU only). A separate branch with a cap is right;
  64 KiB is generous and fine. Release note if it misses the tag.
- 64 MiB inflated cap per block (about 3.8 s per MB of file, about 200 MiB
  peak for a 64 KB block): acceptable for v0.5.0 as a known issue. The
  remaining gap is that the cap is per block with no total: a later change
  should add a reader-wide budget for inflated bytes, zero meaning a
  bounded default.

## Addendum 10 (2026-12-09, about 3:45 PM CT): re-check of merges made without a security review

Brief from the lead (TASKS.md L2). Checked on radlib-go main at 9daef1f,
linux/amd64, this container. Tag talk is paused, so each item gets its own
verdict: fixed, or fix requested with a severity. F2 to F4 are the findings
of the earlier pass in `sec/pre-v040-pass.md` (branch `sec/pre-v040-pass`).

### Result per item

| Item | Merge | Verdict | How checked |
|---|---|---|---|
| F2 image/webp `DecodeAll` across frames | c79fa02 | Fixed | Probe: the 1,884-byte file of 40 frames of 4096 x 4096 now fails with `webp: image too large` before any pixel is allocated (0 MiB). Diff read. |
| F3 web/html quadratic tokenizer | 71a26a7 | Fixed | Probe: the six rows of the earlier report take 1 to 104 ms (were 1 to 36 s); five further shapes (long public identifier, script double escape, entities, table foster parenting, formatting elements) take 6 to 41 ms. |
| F4 web/html nesting | 71a26a7 | Fixed | Probe: 2,000,000 `<div>` parse, `Render`, `Text` and `Clone` in 0.4 s with no crash. Twenty hostile shapes of 100,000 repeats (formatting, foster parenting, tables, select, svg, math, templates, frameset, misnesting) all stay at depth 513 or less; `ParseFragment` too. A negative `MaxDepth` removes the limit, as documented. |
| web/css cascade and selector changes | 71a26a7 | No issue seen | Diff read only: substitution memo is bounded (2^20 values, then reset), copies by `var()` capped. |
| net/quic, net/doh | a89a663 | No issue seen | Diff read: RESET_STREAM final size held to the flow-control limit, retire queue bounded, DoH response over 65,535 bytes refused. |
| auth/oidc, crypto/cose, encoding/cbor | b618d6c | No issue seen | Diff read: out-of-range dates refused, RSA exponent and algorithm ranges checked, unhashable map keys refused. |
| text/regex, text/buffer, text/highlight | bb21fa7 | No issue seen | Diff read: long scans are charged to `BacktrackLimit`, `Apply` bounds check no longer overflows. The zero `BacktrackLimit` default is still unbounded on main (`fix/regex-default-limit` is not merged). |
| compress/zstd, archive/squashfs | b960e2e | No issue seen | Diff read: non-positive offsets and repeat codes refused on 32-bit, writer name and link limits. |
| intl | 808b5a0 | No issue seen | Diff read: locale paths linear, number parsing stricter. |
| M1 doc/markdown footnote cycle | 3107568 | Fixed | Probe: the self-reference and a two-footnote cycle finish at once; a chain of 2,000,000 footnotes (50 MB) finishes without a crash. |
| media/matroska ContentEncodings | 4f8f816 | Fixed for the items below; one fix requested (K1) | Diff read; K1 measured. |

For the "diff read" rows I ran no tests: the full test and race runs are
QA's task L1.

### media/matroska, the Addendum 9 items on main

- Nested zlib: refused (more than one zlib step per scope is
  `ErrUnsupported`), and at most 8 ContentEncoding elements. Fixed.
- CodecPrivate budget: 64 MiB shared by all tracks, and a failing track is
  charged for the bytes it inflated or stored. Fixed.
- A repeated or malformed ContentEncodings element fails the track and its
  CodecPrivate is dropped, so stored bytes are not handed out. Fixed.
- Inflated frames per block: 64 MiB, as asked in Addendum 2. Accepted.

### K1 (Medium): header-stripping prefix has no cap; empty laced frames multiply it

- Where: `media/matroska/encoding.go`, `compile` and `decodeContent` (the
  prefix is `ContentCompSettings`, any length), applied to every laced
  frame in `media/matroska/reader.go` `block`.
- What happens: a block may hold 256 laced frames of zero bytes, and each
  gets a copy of the prefix. The 64 MiB per-block limit is the only bound.
- Evidence (probe, package `matroska`, with the helpers in
  `encoding_test.go`): prefix of 240 KiB, each block 256 bytes of Xiph
  lacing. A 259,015-byte file with 50 blocks yields 12,800 packets, 3,000
  MiB, in 0.7 s; 298,466 bytes with 200 blocks yields 12,000 MiB in 3.1 s.
  So each further 263 bytes of file cost 60 MiB of copying: about 60 s of
  CPU and 230 GiB of packet data per MB of file. Memory stays bounded
  (packets are handed out one at a time).
- The reviewer reported the uncapped prefix before the merge; the cost
  with laced frames is new information.
- Fix requested: cap the header-stripping prefix. Real prefixes are a few
  bytes; 256 bytes (then `ErrFormat` or `ErrUnsupported` for the track)
  brings the gain down to about 250 times. A 64 KiB cap still leaves 16 MiB
  per 263-byte block, so it is too generous.

## Addendum 11 (2026-12-09, about 3:50 PM CT): pkcs12 confirmed on main

Checked on radlib-go main at 14da458; merge 92a319d is an ancestor.
**crypto/pkcs12 (no MAC accepted): fixed.**

- `crypto/pkcs12/pkcs12.go:321`: a file with no MacData is refused with
  `ErrNoMAC` unless `DecodeOptions.AllowNoMAC` is set. Probe: `Decode` on
  `testdata/nomac.p12` with four passwords, and `DecodeChainWith` with zero
  options, all return `pkcs12: no MAC in data`.
- Since the head I read earlier (71e3909): the total key-derivation budget
  default is 2,000,000 iterations (was 20,000,000), and an unknown MAC
  algorithm, PBMAC1 included, fails with the new `ErrUnsupported` (fail
  closed). No objection.
- `api-breaks.txt` has the pkcs12 lines. `go test -count=1 -race
  ./crypto/pkcs12/` ok; `GOARCH=386 go test -count=1` ok.

### State of the items that blocked the tag

Both blockers are now on main and confirmed: the webauthn and pkcs12
fail-open fixes (Addenda 5 and 11), and M1, the markdown footnote crash
(Addendum 10). Nothing I have checked blocks a tag any more. Open, as
known issues or requested fixes: K1 matroska prefix cap (fix in progress),
text/regex zero `BacktrackLimit` default (fix in review), S2, S3, S4, W1,
W2, E1, E2. Tag work itself is paused by Josh.

## Addendum 12 (2026-12-09, about 3:55 PM CT): K1 confirmed on main

Checked on radlib-go main at bb3884c; merge 50529c3 is an ancestor.
**K1 (matroska header-stripping prefix): fixed.** A prefix over 256 bytes
fails the track with `ErrTooLarge`. My probe from Addendum 10: with a 240
KiB or a 257-byte prefix every block is a track error and no packet is
produced; with a 256-byte prefix a 52,956-byte file yields 12,800 KiB in
14 ms (about 240 times the file, as expected). `go test -count=1 -race
./media/matroska/` ok; `GOARCH=386 go test -count=1` ok.

Still open in this package: a strip prefix feeding a zlib step (reported by
the lead, fix branch `fix/mkv-strip-zlib` pending); not examined by me yet.

## Addendum 13 (2026-12-09, about 4:10 PM CT): F2 to F4 measured for heap and time

The outgoing auditor's hand-off (section 4, item 1) asks for live heap and
time, the tokenizer at 1x and 4x input, and deep nesting through Parse,
Render, Text, Clone and selector queries. Addendum 10 had time for all
three but heap for F2 only, no 1x/4x rows and no selector queries; this
redoes it. radlib-go main at bb3884c, linux/amd64, 16 GiB container, each
probe in its own process. Heap is `runtime.MemStats.HeapAlloc` over the
value before the call: peak sampled every 2 ms during the call, live after
a forced collection with the result still held. Live figures under about
1 MiB are noise.

**Verdicts are unchanged: F2, F3 and F4 are fixed.** One low-severity note
(F4a) on a raised `MaxDepth`.

### F2 image/webp `DecodeAll` (frames of 4096 x 4096, one colour, 47 bytes each)

| Frames | File | MaxPixels | Result | Live heap | Allocated | Time |
|---|---|---|---|---|---|---|
| 40 | 1,884 B | default (2^28) | `webp: image too large` | 0 | 0 | 0 s |
| 17 | 826 B | default | `webp: image too large` | 0 | 0 | 0 s |
| 16 | 780 B | default | accepted | 1,024 MiB | 2,048 MiB | 5.1 s |
| 4 | 228 B | default | accepted | 256 MiB | 512 MiB | 1.2 s |
| 2 | 136 B | 2^24 | `webp: image too large` | 0 | 0 | 0 s |
| 1 | 90 B | 2^24 | accepted | 64 MiB | 128 MiB | 0.3 s |

The total is now bounded by `MaxPixels` and refused before any pixel is
allocated. What is left is F5 of the earlier pass (the 2^28 default): a
780-byte file may still hold 1 GiB and allocate 2 GiB. Callers with
untrusted input should set `MaxPixels`.

### F3 web/html tokenizer, `Parser.ParseString` at 1x, 4x and 16x

| Input | 1x | 4x | 16x | Peak heap at 16x |
|---|---|---|---|---|
| `<!--` then `<!-` repeated | 88 KB, 1.7 ms | 351 KB, 5.3 ms | 1.4 MB, 27 ms | 5 MiB |
| `<!--` then `- ` repeated | 59 KB, 1.2 ms | 234 KB, 3.0 ms | 936 KB, 12 ms | 3 MiB |
| `<?` then `a?` repeated | 59 KB, 1.3 ms | 234 KB, 3.4 ms | 936 KB, 16 ms | 3 MiB |
| `<!DOCTYPE ` then `a` repeated | 29 KB, 1.1 ms | 117 KB, 2.1 ms | 468 KB, 8 ms | 2 MiB |
| one tag, distinct attributes | 259 KB, 19 ms | 1.1 MB, 126 ms | 4.7 MB, 514 ms | 154 MiB (32 MiB live) |
| `<a><div>` repeated | 160 KB, 10 ms | 640 KB, 40 ms | 2.6 MB, 152 ms | 4 MiB |

Growth per 4x of input is between 2x and 6.6x, against 12x to 23x before
the fix: linear, with the first step also paying start-up cost. The
attribute row peaks at about 33 times the input (a map plus the attribute
slice for 480,000 attributes); bounded by input size.

### F4 web/html nesting: 2,000,000 `<div>` (10 MB), default `MaxDepth` 512

| Call | Time | Peak heap |
|---|---|---|
| `ParseString` | 0.49 s | 10 MiB |
| `Parse` (reader) | 0.64 s | 38 MiB |
| `Render` | 0.8 ms | under 1 MiB |
| `Text`, `Descendants` | under 0.1 ms | 0 |
| `Clone(true)` | 0.1 ms | under 1 MiB |
| `selector.QueryAll`, six selectors (descendant, child, `:has`, `:not`, sibling, `:nth-last-child`) | 0.3 to 4.4 ms | under 1 MiB |

Tags past depth 512 are dropped, so the tree has 512 elements and every
walker is trivial. A page that is both wide and deep (200 chains of 500
nested `<div>`, 1.1 MB, 100,000 elements): `div div` 11 ms,
`div:has(div div)` 105 ms, `div:not(:has(span)) div` 606 ms, peak 4 MiB;
four times the 50-chain times, so linear in the number of chains.

### F4a (Low): `:has()` is roughly cubic in depth once `MaxDepth` is raised

With `Parser.MaxDepth = 100000` and 200,000 `<div>` (1 MB):
parse 95 ms (34 MiB peak, 18 MiB live), `Render` 118 ms, `QueryAll("div
div")` 14 ms, but `QueryAll("div:has(div div)")` takes 58 s (9 MiB peak).
Not reachable at the default depth. The doc comment on `MaxDepth` already
says a raised or removed limit is for trusted input only; it should also
name selector cost, not just stack depth. No code fix requested.

## Record note (2026-12-09, about 4:20 PM CT)

This file was written on branch `sec/v050-audit` as `sec/v050-audit.md`
(last commit 9827ef9) and is kept here as a record; paths and branch names
above are as they were when each part was written. The companion record of
the earlier pass, by the other team's auditor, is
[sec-pre-v040-pass.md](sec-pre-v040-pass.md) (from branch
`sec/pre-v040-pass`, commit e602c51, unchanged).

State at radlib-go main cf8ab36: fixed and confirmed on main are the
webauthn and pkcs12 fail-open defaults, archive/extract zero limits, S1,
S5, M1, K1, and F2 to F4 of the earlier pass. Also fixed on main, from the
earlier pass:

- F1 (archive/sevenzip header bomb): merge 5a7e70f of
  `fix/sevenzip-header-limits` and 8e34a0a, recorded in DECISIONS.md with
  the other auditor's pass on that commit. Both commits are ancestors of
  main and `go test ./archive/sevenzip/` passes, `TestHeaderBombs`
  included. I did not re-run the original 2.5 KB probe: its file is one of
  the two lost files below.
- F6 (auth/jwt `Required` accepted a null claim): 1efab84, an ancestor of
  main. A `null` member now counts as missing; I read the change, and
  `TestRequiredNull` passes.

Open: S2, S3, S4, W1, W2, E1, E2, F4a, the text/regex zero
`BacktrackLimit` default, the matroska strip-then-zlib case, and F5 of the
earlier pass (2^28-pixel image defaults).

Two files the other team's auditor kept outside the repository, the
archive/sevenzip probe files and a DWG provenance note, are on no branch
of radlib-go or radui-go that I searched (every branch except `feat/dwg`,
which this role does not open) and are not in this record.

## Addendum 14 (2026-12-10): media/matroska and text/regex

Security auditor (Opus), radlib main 07b63bd, linux/amd64, live heap and time measured.

- fix/mkv-strip-zlib (319972f) and the 256-byte strip prefix cap (50529c3): confirmed. Strip-before-zlib fails with media.ErrUnsupported (ErrTooLarge past 256 bytes). A 1 GiB zlib bomb block fails at 160 MiB and 0.16 s; sixteen 64 MiB blocks (1 MB file) take 2.1 s at a 351 MiB peak; CodecPrivate bombs on 100 tracks stay under the shared 64 MiB budget.
- fix/regex-default-limit (merged 07b63bd): confirmed. Zero limits mean a linear work budget, negative means unbounded, budget arithmetic saturates on 32-bit, FindAll shares one budget, the *String helpers' fail-open is documented. 27 hostile patterns at 1 M units all stop with ErrBacktrackLimit (at most 5.4 s per MB under 64 instructions, 33 s per MB at 1024). Only caller text/highlight sets its own limits; failing open there is cosmetic.
- R1 (Medium, open): media/matroska parseTracks does not cap the track count, across all Tracks elements. 8,000,000 tracks in a 64 MB file: 3.0 GiB live heap, 19 s. Fix: DefaultMaxTracks (about 1024) and ErrTooLarge.
- R2 (Medium, open; only when the pattern is untrusted): text/regex charset.go builds classes in O(n^2 log n) (addRange sorts every time, addString dedups linearly); a 300 KB class compiles in 10.8 s, a 200 KB v-flag \q class in 27.6 s. Fix: normalize once per class, dedup strings with a map, optionally cap pattern size.

## Addendum 15 (2026-12-10): v0.5.0 release range

Security auditor (Opus). Range radlib cf8ab36..07b63bd plus pre-merge reads of feat/dwg 9e1c2e1, exp/scan-2 and fix/dcz-large-dict (all merged by dcc5655); radui 4e99158..27f9a74.

Verdict: TAG WITH KNOWN ISSUES (R1, R2). N1 (Low: image/bmp and image/ico stubs registered panicking decoders with image.Decode) was fixed before the tag (fix/stub-image-register, merged in dcc5655's history).

- Batch-4 sketches (web/csp, web/dom, web/eventloop, web/layout, script/js, font/fontconfig, font/fontset, image/incremental, image/gfx/displaylist, web/wpt): no reachable parser of untrusted input; entry points panic or return ErrUnsupported. web/fetch header rules are linear and capped; IsBadPort matches the Fetch Standard. net/httpencoding ParseCodings is linear and capped at 4 codings.
- sys/ffi/dynlink: builds and tests with CGO_ENABLED=0; the cgo file is behind the cgo tag; nothing else imports it; NOTICE carries Go's BSD licence.
- sys/dbus, notify, tray, portal (c651183): reply senders checked, unused fds closed, portal replies checked. Remaining: replies to calls to unfollowed well-known names accept any sender (documented).
- sys/serial, sys/win32 (e328c6d), markdown/gfx/colorspace (85c9600): hardening only.
- radui a11y over AT-SPI: arguments type-checked, offsets clamped, hidden/disabled/read-only targets ignored, password fields expose dots only.
- feat/dwg: writer only; WriteFile uses an O_EXCL temp file and rename; inputs capped. exp/scan-2: MaxPixels 2^27 and MaxShapes 10,000 by default, no model weights shipped.
- Third-party data: WPT (BSD-3) and json-patch-tests (Apache-2.0 plus BSD) licences present. Neither repo has a root LICENSE file (predates the range; Josh to decide).
- Secrets: none found in added lines or commit messages.

## Addendum 16 (2026-12-10): re-check of R1 and R2; new R3, R4

Security auditor (Opus), linux/amd64, on fix/mkv-max-tracks 765d9bd and fix/regex-charset-compile 89d0e4d (both merged by radlib main 77641ed).

- R1 FIXED. 8M tracks in 64 MB fail with ErrTooLarge in 0.17 s (was 19 s, 3.0 GiB); split Tracks elements, duplicate or missing track numbers all fail fast; 1024 accepted, 1025 rejected. Residual (Low, TASKS L35): raw CodecPrivate is not charged to the 64 MiB header budget (1024 x 1 MiB retains 1 GiB, about 1:1 with input).
- R2 FIXED. Class building is linear: 371 KB u-class 32 ms; 273 KB \q class 125 ms; \p{L} x20k iu 0.55 s. Worst found about 60-70 ms per KB (many distinct large folded classes); a pattern-size cap is still advisable for untrusted patterns.
- R3 (Medium, new, TASKS L33): media/matroska parseCues re-sorts all collected cues on each Cues element, no cue-count cap; quadratic (1 MB 9.2 s, 2 MB 36.9 s) inside NewReader. Fix: sort once, cap total cues.
- R4 (Medium, untrusted patterns only, new, TASKS L34): text/regex named groups: each named backreference stores every same-named group index (10k + 10k: 2.4 s, 939 MiB retained, quadratic); distinct names looked up linearly (100k groups: 33 s). Fix: name→indices map, shared ref list, count caps.

## Addendum 17 (2026-12-10): re-check of R3, R1 residual and R4 on the fix branches

Security auditor (Fable), linux/amd64, go1.24.7, on fix/matroska-cues-budget 5b0e194 and fix/regex-named-groups b718d99 (neither merged when checked). Harnesses were local test files, not committed. Overall risk of the two branches: Low; both are safe to merge. `go vet` and `go test -race` pass for media/matroska and text/regex on the branches. govulncheck not run (not installed here; neither branch touches go.mod).

- R3 FIXED. One-cue Cues elements before the first Cluster, NewReader: 25k / 50k / 100k elements (0.4 / 0.8 / 1.6 MB) took 10.3 s / 43.4 s / 165.6 s on main and 18 / 38 / 76 ms on the branch. Cap: 2,097,151 cues in one Cues (25 MB, descending times) 1.5 s, 52 MiB retained; 4096 Cues x 512 (exactly the cap) 1.2 s; one over the cap, or 3M one-cue elements (53 MB), fail with ErrTooLarge in 0.55 s, nothing retained.
- R3, ReadPacket/Seek path: no quadratic or unbounded work found. step reads only the first Cues met after the header (`!rd.cuesRead`), and loadCues runs once, so late Cues are parsed and sorted at most once: 200k Cues interleaved with 200k clusters (6.7 MB) drain in 0.11 s, 1 cue kept. A late over-cap Cues is dropped (0 cues, stream continues); a late Cues of cap-1 cues costs 1.5 s once, then 17 ms per Seek. Without cues Seek scans every cluster header on each call: 0.5M / 1M / 2M clusters (8 / 17 / 34 MB) 48 / 95 / 198 ms per Seek, linear, no memory. Note (Low, by design): the scan result is not cached, so each Seek on a cue-less or cue-dropped file costs one pass over the cluster headers.
- R1 residual FIXED. 1000 tracks x 1 MiB raw CodecPrivate in 1000 Tracks elements (1.0 GB): main retains 1001 MiB; the branch retains 65 MiB (64 MiB kept, 936 tracks fail with a TrackError wrapping ErrTooLarge and nil CodecPrivate).
- R4 FIXED. Same-named groups in an alternation plus as many `\k<n>`: 10k + 10k (126 KB) compiled in 1.9 s with 3.4 GiB allocated and 744 MiB retained on main; 54 ms, 29 MiB allocated, 2 MiB retained on the branch. At the caps (65,536 groups and 65,536 backreferences, 0.8 to 1.4 MB patterns), ECMAScript and Oniguruma: same-name 0.27 to 0.38 s, 17 MiB retained; 65,536 distinct names each referenced once 0.23 to 0.36 s, 15 MiB retained; one group or one backreference over fails with a SyntaxError wrapping ErrTooLarge in 0.03 to 0.24 s. Alternation shapes are linear (2000-deep nest then 65k same-name alternatives 0.16 s; 4000 alternatives each 500 deep, 7.8 MB, 1.5 s; 256 x 255 names reused across alternatives 0.45 s). `\g<name>` in Oniguruma mode: doubling call chains, recursion with 65,536 calls, mutual recursion, calls copying 4000 same-named groups all stop at the existing 50,000-node expansion limit in 4 to 53 ms. Match time: the scan over a name's groups is charged to the work budgets (30 to 64 ns per budget step against 9 to 270 ns for patterns without named references), so named references are no longer an outlier; on main the same loop-of-references shape with only 2000 names took 20.6 s on 100 KB of input, the branch with 65,536 names 3.6 s.

New, all text/regex, all present on main as well and not caused by the branches (untrusted patterns only):

- R5 (Medium): memory is capture groups x matches. `a|(b){65536 times}` (192 KB) on 500 bytes of input: FindAllStringSubmatchIndex(s, -1) retains 503 MiB (1 MiB per match); 100 KB of input would need about 100 GiB. Each ExecUTF16 call on such a pattern allocates about 1 MiB (0.43 ms). The group cap of 65,536 bounds a single match only. Fix: bound the total result size of the FindAll helpers (stop like a limit), or lower the cap, and document that callers pass n.
- R6 (Medium): default budgets grow by up to 1024 steps per input code unit for large programs, and a step can cost 270 ns: `(?:(b)|...65,535 times...|(a))(?:a?{60 times})*c` (256 KB) on 100 KB / 400 KB of `a` runs 28.6 s / 112 s in one ExecUTF16 before ErrBacktrackLimit, against the documented 0.5 to 1 s. Fix: an absolute ceiling on the default budgets, or charge steps by their real cost for programs with many groups; until then callers with untrusted patterns must set SearchLimit themselves.
- R7 (Low): compile is quadratic in nesting depth: right-nested `a|(?:a|(?:...` 1900 deep (11 KB) takes 1.5 s and allocates 733 MiB (not retained); bounded by the 2000 nesting limit.

## Addendum 18 (2026-12-10): re-check of R5, R6 and R7 on main; new R8

Security auditor (Fable), linux/amd64 (4 cores), go1.24.7, on main 9939d26, which holds the merge of fix/regex-r5-r7 (87aaaef; `git log` shows it as an ancestor of main). Harness was a local test file in text/regex, not committed. Overall risk of text/regex for untrusted patterns: Medium (R6 residual and R8); for trusted patterns: Low. `go vet ./text/regex` and `go test -race ./text/regex` pass on main.

- R5 FIXED. `a|(b){65,536 times}` on 500 bytes: FindAllStringSubmatchIndex(s, -1) returns 32 matches and retains 34 MiB (was 503 MiB), same in Oniguruma mode; on 100 KB it returns 231 matches, 234 MiB, in 0.4 s (was about 100 GiB needed). A positive n does not raise the limit. Accepted residual (Low; DECISIONS.md 2026-12-10, project lead): the default limit is 32 MiB plus 2 KiB per code unit of input for any pattern with 127 or more groups, so the result is still up to about 2,000 times the input: 127 to 8,000 empty groups on 100 KB retain 203 to 238 MiB, 127 on 256 KB 518 MiB, so 1 MB gives about 2 GiB. Callers that take both pattern and large input from untrusted sources set ResultLimit.
- R6 PARTIAL. The reported input is fixed: the Addendum 17 pattern on 100 KB / 400 KB of `a` stops with ErrBacktrackLimit after 7.9 s / 32.5 s (was 28.6 s / 112 s), 73 to 77 ns a step, about 1.3 times the documented "1 s plus 60 s per MB". Other shapes with 65,535 groups (loop clearing its groups, lookahead and negative lookahead snapshots, attempt reset of two far groups, a named back reference over 60,000 groups) cost 20 to 55 ns a step. But a step is still not bounded in time, so the claim that the documented bound holds for any pattern is false: a repeat of one character class is charged one step per 8 characters whatever the class test costs, and for input outside ASCII a class under the i flag costs about 100 to 190 ns a character (`equivalents` allocates and does a map lookup for every character tested). `(?=[^x]*)[^x]q` with flag i (14 bytes) on 100 KB / 400 KB of `é` runs 18.6 s / 32.5 s before ErrBacktrackLimit (600 to 800 ns a step; documented bound 1.4 s / 2.6 s; the same on ASCII input 45 ns a step, 2 s). With 2.3 KB of unreached alternatives added, to get the 1024 steps per code unit allowance, 25 KB of input runs 32 s and ends with no error, and 100 KB runs 184 s (1,509 ns a step; documented bound about 7 s), six times the original R6. Smaller excesses on non-ASCII input: a class of 20,000 ranges without i 260 ns a step, a v-mode class of 3,000 strings with i 332, 100 `\B` in a loop in Oniguruma mode 184, plain `[^x]*q` with i 212. Present before the fix as well (16.9 s for the 14-byte case at 33da8b4), so not a regression. Fix: make the class tests cheap (build the folded set once at compile time for inverted and non-Unicode i classes too, as is done for u classes, so matching never calls `equivalents`), or charge a test that leaves the ASCII table as a full step; then re-measure the strings class and Oniguruma `\b`. Until then callers with untrusted patterns set SearchLimit. Issue #21 reopened.
- R7 FIXED. Right-nested `a|(?:a|(?:...` 1900 deep: 20 ms, 5 MiB allocated (was 1.5 s, 733 MiB). Variations at depth 1900, all at most 85 ms and 49 MiB allocated: flags i, iu and Oniguruma mode, a distinct character at every level (alternative or optional), capturing groups, lookaheads with and without groups, negative lookbehinds, nested loops, alternating `(?i:` and `(?-i:`, atomic groups, nested v-mode classes.
- R8 (Medium, new, untrusted patterns only, issue filed): compile is quadratic in the number of distinct first characters across a wide alternation or a run of optional items, because firstOfNode (prefilter.go, nSeq and nAlt) and `then` (possess.go) clone the growing first set once per item. Non-adjacent characters, u flag: 25,000 / 50,000 / 100,000 alternatives `X|Y|...` (115 / 240 / 490 KB) compile in 1.1 / 4.5 / 11.5 s with 2.5 / 9.8 / 38.7 GiB allocated; the same counts of `X?Y?...` in 4.2 / 16.3 / 70.4 s with 5 / 19.5 / 77 GiB allocated (not retained, but heavy garbage collector load). Nothing caps it but the pattern size the caller allows. Present before fix/regex-r5-r7 as well (4.6 s for 25,000 optional items at 33da8b4). Fix: accumulate into one set and normalise once (no clone per item), and compute suffix follow sets in possessify without copying; a growth test like TestNestedAlternationCompileScales for width.

govulncheck on main: with go1.26.12 (`GOTOOLCHAIN=go1.26.12 go run golang.org/x/vuln/cmd/govulncheck@latest ./...`, v1.10.0) no vulnerabilities found, unchanged. govulncheck@latest now needs go 1.26 and switches toolchain by itself, so the go1.24.7 run used `GOTOOLCHAIN=local go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...`: 60 standard library findings (43 reached, 6 in imported packages, 11 in required modules), the same total as the earlier run; no module dependency findings.

## Addendum 19 (2026-12-10): pre-v0.5.1 gate on main; R6 and R8 fixed

Security auditor (Fable), linux/amd64 (4 cores), go1.24.7, on main 4016289. `git log --merges` on main shows the merges of fix/matroska-cues-budget (b00015d), fix/regex-named-groups (44feb10), fix/regex-r5-r7 (87aaaef), fix/regex-class-cost (f18d3c6, #21), fix/regex-compile-width (71971e1, #57), fix/anim-pixel-defaults (6c10eba, #30), fix/outlinetext-scale-panic (5904a71, #13), fix/pdf-contents-maxstream (0aaf3f4, #16) and fix/pdf-text-all-pages (a9d612b), and commit 5310431 (#31). Harnesses were local test files, not committed.

Verdict for v0.5.1: TAG WITH KNOWN ISSUES. Overall risk: Low. No open Medium or higher finding; nothing new found at Medium or higher; no issue is open on the v0.5.1 milestone.

- R6 FIXED (#21 stays closed). At default limits, one ExecUTF16: `(?=[^x]*)[^x]q` with i on 100 KB / 400 KB of `é` stops with ErrBacktrackLimit after 1.0 s / 1.9 s (was 18.6 s / 32.5 s; documented bound 1.4 s / 2.6 s). With 400 unreached alternatives (2,410 instructions) 25 KB / 100 KB / 400 KB take 1.8 s / 5.4 s / 19.1 s, each with ErrBacktrackLimit (was 32 s with no error and 184 s; bound 2.5 s / 7 s / 25 s). The Addendum 17 pattern with 65,535 groups on 100 KB / 400 KB of `a`: 5.9 s / 22.5 s (bound 7 s / 25 s). Step cost at a fixed limit of 2^22 steps, 62 shapes that reach the limit: 12 to 72 ns a step against 14 for the ASCII reference; the Addendum 18 shapes are now 19 to 67 (lookahead `[^x]` with i 32, 20,000 ranges 67 and 48 with i, 3,000 v-mode strings with i 24, 100 `\B` in Oniguruma mode 36). Variants tried, all outside ASCII unless noted: inverted and astral classes of 20,000 ranges with i, iu and u; astral input with and without u; lazy and nested loops; properties and v-mode set operations; back references with i (numbered, named, Kelvin sign against k); long and alternated literals with i; lookbehinds over classes and literals; 100 `\B` with iu; `\w` with iu on U+212A; v-mode classes of strings with 300 lengths or a shared prefix; 400 guarded alternatives; chains of 60 optional items; Oniguruma `\X`, `\R`, `\h`, POSIX brackets, `\p{Han}`, calls and lookbehind. The seven slowest, padded to 1024 instructions or more and run at default limits on 100 KB / 400 KB, took 0.45 to 0.98 times the documented "1 s plus 60 s per MB"; one, `(?=\w*)\wq` with iu on U+212A, took 1.05 times (26.2 s against 25 s, 62 ns a step), within the noise of this machine. The bound remains a measurement, as DECISIONS.md now says.
- R8 FIXED (#57 stays closed). Non-adjacent characters, u flag: 25,000 / 50,000 / 100,000 / 200,000 alternatives `X|Y|...` compile in 30 / 53 / 154 / 236 ms with 21 / 41 / 81 / 159 MiB allocated (100,000 was 11.5 s and 38.7 GiB); the same counts of `X?Y?...` in 61 / 128 / 295 / 705 ms with 23 / 48 / 97 / 194 MiB (100,000 was 70.4 s and 77 GiB). Without u and with i, and with astral characters, 200,000 items take at most 1.6 s and 409 MiB. 42 width shapes at two sizes (4 times apart) under seven flag sets (u, none, i, iu, v, Oniguruma, Oniguruma with i) all grow linearly: starred, lazy and counted items, `(?:X?)*`, empty alternatives, classes, lookaheads and lookbehinds, capture groups, common prefixes, loops in front of a follow set, alternating `(?i:` and `(?-i:`, a back reference, runs held just under the 4,096-range bound of a first set, and 1,900-deep nests of wide items. Residual (Low): compile is linear but the constant can be large, because a first or follow set of up to 4,096 ranges may be copied once per item: `\p{Lu}a|` repeated 50,000 times (390 KB) takes 4.4 s and allocates 976 MiB (11 ms per KB), `(?:X?)*` in blocks of 4,000 before `q` 5.5 ms per KB and about 2 GiB allocated per MB of pattern. This is below the 60 to 70 ms per KB of the class shapes in Addendum 16, and the same advice holds: cap the pattern size for untrusted patterns.
- #30 confirmed at defaults (Decoder{}). image/webp: 16 or 9 frames of 4096 x 4096 (780 / 458 bytes), 3 of 8192 x 8192, 33 of 2048 x 2048, and a canvas or still one row over 8192 x 8192 fail with ErrTooLarge with nothing allocated. image/gifanim: 40 or 32 frames of 2048 x 2048, 8 of 4096 x 4096 and 2 of 8192 x 8192 fail the same way. image/apng: 160 or 33 frames of 2048 x 2048 return the default image only (20 MiB, 0.1 s; the silent fallback is #58). Exactly at the budget the decoders keep 512 MiB: webp 8 x 4096^2 (412 bytes) 5.0 s, peak 704 MiB; webp 2 x 8192^2 (136 bytes) 5.0 s, peak 1,024 MiB; apng 32 x 2048^2 2.6 s, peak 536 MiB; gifanim 31 x 2048^2 3.0 s, peak 512 MiB. Many small frames stay in budget: 130,000 frames of 32 x 32 (6 to 9 MB files) keep 503 to 513 MiB with peaks of 743 (webp), 984 (apng) and 875 MiB (gifanim) in 4.4 to 6.7 s; 100,000 to 200,000 frames of 1 x 1 keep 2 to 10 MiB. Accepted residual (Low; the defaults are the lead's decision recorded in DECISIONS.md): a file of 136 bytes can still cost 5 s and a 1 GiB peak at defaults, so callers with untrusted input and tight memory set MaxPixels or MaxTotalBytes.
- #31 confirmed. EncodeDCZ with a dictionary of 128 MiB plus one byte, plus 1 MiB, or 1 GiB fails with ErrDictTooLarge in about 1 microsecond with nothing allocated; at exactly 128 MiB it encodes in 1.2 s with 448 MiB allocated and DecodeDCZ gives the input back. DecodeDCZ has no cap (#61, the caller supplies the dictionary).
- `go vet ./...` passes. `go test -race` passes for text/regex (385 s), image/webp, image/apng, image/gifanim, compress/zstd, media/matroska, font/outlinetext and doc/pdf. Note (not security): when the eight packages ran together under the race detector, text/regex hit a 9-minute test timeout and doc/pdf TestCIDWidthWork failed its fixed 1 s wall-clock check (1.09 s; 67 ms alone, 0.36 s alone with race); both pass when run alone. That test still judges wall-clock time instead of growth.
- govulncheck: no change. go1.26.12 with govulncheck@latest: no vulnerabilities found. go1.24.7 with govulncheck@v1.1.4: 60 standard library findings (43 reached, 6 in imported packages, 11 in required modules); no module dependency findings (go.mod has no requirements).

Known issues for the v0.5.1 release notes (all Low or accepted, none blocks the tag):

1. text/regex with untrusted patterns: cap the pattern size (compile is linear, but up to about 11 ms per KB for first-set shapes and 60 to 70 ms per KB for large folded classes), and set SearchLimit when the default "about 1 s plus 4 to 60 s per MB of input" for one search is too much. The bound is measured, not proven.
2. text/regex ResultLimit (accepted, DECISIONS.md 2026-12-10): FindAllStringSubmatchIndex may return up to 32 MiB plus 2 KiB per code unit of input for a pattern with 127 or more groups; callers that take both pattern and large input from untrusted sources set ResultLimit.
3. image/webp, image/apng, image/gifanim: the defaults allow 512 MiB of decoded frames (about 1 GiB peak, about 5 s) from a file under 1 KB; set MaxPixels or MaxTotalBytes for untrusted input. The DefaultMaxPixels change to 2^26 is an API-visible change (api-breaks.txt).
4. image/apng DecodeAll returns only the default image, with no error, when the frames exceed the total budget (#58, v1.0.0).
5. compress/zstd DecodeDCZ accepts a dictionary of any size (#61, v1.0.0); font/outlinetext: a very large Options.MaxGapEm adds very many spaces (#60, v1.0.0). Both need a hostile caller option, not a hostile file.
6. media/matroska (by design, Addendum 17): Seek on a file without usable cues scans every cluster header on each call.
7. Toolchain (#27): built with go1.24.7 the standard library has 60 known vulnerabilities, 43 of them reachable from this module; build with Go 1.26.12 or newer.

## Addendum 20 (2026-12-12): v1.0.0 release range, `v0.5.1..main` (#143)

Security auditor (Fable 5.2), linux/amd64 (4 cores, shared with other jobs, so timings are upper bounds), go1.26.12, on main 20e8908. Range: `git diff v0.5.1..main`, 261 commits, 694 files, +25707/-2801. Nothing was fixed; harnesses were local test files, not committed.

### Verdict

Overall risk: **Medium**. Nothing found is High or Critical, and nothing that the range itself added is worse than Low: the #108 negative-limit convention, the #97 limit sweep, #114 (jose PBES2 budget) and #109 (dbus) read correctly and their fuzz targets ran clean. The two Medium findings are both in code older than v0.5.1:

- **V1** is a default-settings CPU denial of service in the `encoding/cbor` stream `Decoder` on every platform.
- **V2** is a class of 32-bit integer wraps that crash the process (six confirmed sites). 32-bit became a required target on 2026-12-11 (DECISIONS.md), so these now block the "32-bit must pass for 1.0" gate even though `GOARCH=386 go test -short ./...` is green: the tests do not feed lengths near 2^31.

Recommendation: fix V1 and V2 (or record them as accepted in DECISIONS.md and the release notes) before tagging v1.0.0.

### Findings

#### V1 (Medium): encoding/cbor stream Decoder rescans the whole buffer on every 4 KiB read

- Where: `encoding/cbor/decode.go:995-1026` (`Decoder.next`): each loop reads at most 4096 bytes and then calls `wellFormed(dec.buf, 0, ...)` from offset 0. In v0.5.1 too (e0b54e2).
- What happens: an item made of many small elements that never completes (an indefinite-length array of one-byte integers) is re-validated from the start after every read, so the work is quadratic in the bytes sent. The default `MaxItemSize` is 64 MiB. The new doc comment mentions the rescanning only for a negative (no-limit) value; it applies at the default too.
- Measured (amd64, this machine under load): 1 / 2 / 4 / 8 MiB of input take 0.77 / 2.8 / 9.2 / 35 s of CPU before `Decode` returns. At that growth the default 64 MiB limit is about 64 times the 8 MiB figure: roughly 35 to 40 minutes of one core for 64 MiB sent by one peer. `Unmarshal` on a byte slice is not affected.
- Repro (package `cbor`):

```go
func TestStreamQuadratic(t *testing.T) {
	for _, mib := range []int{1, 2, 4, 8} {
		b := append([]byte{0x9f}, make([]byte, mib<<20)...) // indefinite array of zeros, never closed
		dec := NewDecoder(bytes.NewReader(b))
		var v any
		t0 := time.Now()
		err := dec.Decode(&v)
		t.Logf("%d MiB: %v err=%v", mib, time.Since(t0), err)
	}
}
```

- Confidence: high (measured).
- Suggested fix: do not rescan on every read. Either rescan only when the buffer has doubled since the last attempt (amortised linear), or keep the scan position and nesting state between reads. A linear-growth test with `testutil.CheckGrowth` should accompany it.

#### V2 (Medium on 32-bit targets, none on 64-bit): lengths read from input wrap `int` and panic

A 32-bit length or offset from the input is converted to `int` and added to something before it is compared with `len`. On 386 the sum wraps negative, the check passes, and the slice expression or `make` that follows panics. All six sites are older than v0.5.1. Each test below fails with a panic under `GOARCH=386 go test` and passes on amd64.

| # | Where | Reached by | Panic on 386 |
|---|---|---|---|
| a | `net/ntlm/ntlm.go:65` (`secBuf`: `o+l > len(msg)`) | `ParseChallenge` on a 48-byte type-2 message from the server or a proxy | `slice bounds out of range [:-2147483640]` |
| b | `media/ogg/reader.go:385` and `:394` (`4+vl+4`, `4+l`) | `Comments`, and `parseOpusTags` while a `Reader` reads the comment header | `slice bounds out of range [2147483644:12]` |
| c | `image/meta/rewrite.go:302` (`p+12+n > len(b)`) | `Strip` and `Rewrite` on a 20-byte PNG | `slice bounds out of range [:-2147483648]` |
| d | `media/mp4/reader.go:507-511`, `:545-549`, `:556-560` (stz2, stco, co64 counts: no `< 0` check before `make`) | `NewReader` | `makeslice: len out of range` |
| e | `media/matroska/reader.go:916-933` (`unlace`, Xiph lacing: a size of 255 x 8,421,505 is over 2^31) | a laced block of about 8.4 MB or more (the block limit is 256 MiB) | `slice bounds out of range [:-2147483521]` |
| f | `font/sfnt/subset.go:562` (`privateRegion`: `off+size > len(d)`) | `Font.Subset` / `SubsetRenumbered` on a CFF font whose Private DICT operands are near 2^31 (shown by calling `privateRegion` directly; no whole font was built) | `slice bounds out of range [:-2]` |

Repros (each in its own package, as an internal test):

```go
// net/ntlm
func TestChallenge32(t *testing.T) {
	msg := make([]byte, 48)
	copy(msg, signature)
	binary.LittleEndian.PutUint32(msg[8:], 2)
	binary.LittleEndian.PutUint16(msg[12:], 16)         // target name length
	binary.LittleEndian.PutUint32(msg[16:], 0x7FFFFFF8) // target name offset
	ParseChallenge(msg)
}

// media/ogg
func TestVorbisComments32(t *testing.T) {
	p := append([]byte("OpusTags"), 0xF8, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0, 0, 0, 0, 0)
	Comments(media.Track{Codec: media.CodecOpus}, p)
}

// image/meta
func TestPNG32(t *testing.T) {
	var out bytes.Buffer
	Strip(&out, bytes.NewReader([]byte("\x89PNG\r\n\x1a\n\x7f\xff\xff\xf0IHDR0000")))
}

// media/mp4: set the stco entry count of testdata/small.mp4 to 2^31
func TestStco32(t *testing.T) {
	b, _ := os.ReadFile("testdata/small.mp4")
	i := bytes.Index(b, []byte("stco"))
	binary.BigEndian.PutUint32(b[i+8:], 0x80000000)
	NewReader(bytes.NewReader(b))
}

// media/matroska
func TestUnlace32(t *testing.T) {
	p := append([]byte{1}, bytes.Repeat([]byte{0xFF}, 8421505)...)
	unlace(append(p, 0, 'x'), 1)
}

// font/sfnt
func TestPrivateRegion32(t *testing.T) {
	privateRegion(make([]byte, 64), math.MaxInt32, math.MaxInt32, false)
}
```

- Impact: a hostile file, or for (a) a hostile HTTP server or proxy, stops a 32-bit process that does not recover panics. No memory is read or written out of bounds (Go checks the slice), so this is denial of service only. (a) is the most exposed: it needs no file, only a 48-byte reply during NTLM authentication.
- Confidence: high for a to e (run on 386 under the test binary), medium for f (the check is wrong; the path from a font file was read, not run).
- Suggested fix: compare without adding, as `sys/dbus`, `text/ocr`, `font/woff` and `cad/dwg` already do: `n < 0 || n > len(b)-p-12`, or compare as `uint64` before converting. Add a `count < 0` check for the three mp4 counts and bound each Xiph size by what is left of the block as it is summed.
- This is a class, not a list. The sites were found by searching for `int(...Uint32(...))` and for `a+b > len(...)` checks; conversions hidden behind helper types, and sums of more than two values, were only sampled. Two follow-ups are worth more than fixing the six: a sweep of every parser for arithmetic on input lengths before the bounds check, and a 386 fuzz step (Go runs fuzz targets on 386 without coverage guidance; seeds with lengths of 0x7FFFFFF0 to 0xFFFFFFFF in each corpus would have caught all six).

#### V3 (Low): an explicit limit of math.MaxInt64 reads nothing in doc/rtf, doc/odf and doc/epub

- Where: `doc/rtf/rtf.go:62`, `doc/odf/pkg.go:123`, `doc/epub/read.go:241` (`io.LimitReader(r, max+1)`).
- The negative-means-no-limit change maps a negative value to `math.MaxInt64-1`, which is right, but a caller who writes `MaxSize: math.MaxInt64` gets `max+1` wrapped to a negative count, so the reader returns no bytes and the document is reported as empty or malformed. It fails closed. `web/html` (`readAll`) and `auth/jose` handle this value; these three do not.
- By reading, not by test. Suggested fix: treat `math.MaxInt64` like a negative value, as `web/html/api.go:61` does.

#### V4 (Informational): sys/dbus header-field edge cases

- `sys/dbus/dbus.go:660-665` (`readFields`): a message that carries header field 9 (UNIX_FDS) twice takes descriptors from the queue twice and keeps only the second set, and a field that fails to decode after field 9 returns the error without closing the descriptors already taken. The `*os.File` finalizers close them at a later garbage collection, and `Read` documents such errors as the end of the connection, so nothing leaks for long. A bus daemon rejects such messages; a peer-to-peer connection does not. By reading.
- With `Conn.MaxMessage` negative, `Read` allocates the size the 16-byte header claims (up to 128 MiB) before the bytes arrive (`dbus.go:597`). The field is documented as for trusted peers.

#### V5 (Informational): default limits are sized for 64-bit

On 386 a process has 2 to 3 GiB of address space, and running out of memory is fatal, not a recoverable error. Several defaults allow one hostile input to ask for a large part of that: `doc/pdf` 512 MiB per stream, `video/av1` 2^28 pixels (16-bit planes), `web/html` 256 MiB input, `archive/sevenzip` 256 MiB PPMd model, `cad/dwg` 256 MiB file, the animation decoders' 512 MiB of frames. Not measured on 386. Either note in the 1.0 release notes that callers on 32-bit targets should lower the limits for untrusted input, or lower the defaults when `bits.UintSize == 32` (as `compress/ppmd` already refuses models over 1 GiB there).

### Checked and found sound

| Area | Result |
|---|---|
| #108 negative limits: auth/jose (`MaxDecompressed`, `MaxPBES2Count`), crypto/pkcs12 (`MaxIterations`, `MaxTotalIterations`, `MaxBags`), encoding/cbor (`MaxDepth` negative is 10,000, `MaxItemSize`), net/httpcache, net/cookiejar, net/altsvc, net/websocket, net/sse, media/ogg, app/update, doc/pdf, doc/internal/opc, cad/dxf, cad/dwg, font/woff, video/av1, image/apng, image/avif | Zero is the default and negative is no limit everywhere read; the no-limit values (`math.MaxInt`, `math.MaxInt64-1`, `noLimit*`) do not wrap in the checks that use them, on 32-bit or 64-bit, apart from V3. |
| #114 auth/jose PBES2 budget and `MaxRecipients` (`jwe.go:1035-1153`, `:1218-1232`) | The recipient count is refused before any key work; each derivation is charged before it runs, per candidate key; the total defaults to twice the per-derivation cap and cannot wrap; `p2c` is checked against the cap before the budget. `FuzzParseJWE` 20 s clean. |
| crypto/pkcs12 (`Decode` now refuses extra certificates; `DecodeChain`) | Budget charged for the MAC and every bag before the derivations run; MAC still required by default. `FuzzDecode` 20 s clean. |
| auth/jwt, auth/webauthn, crypto/blake2b, crypto/minisign | Error sentinels and constructor signatures only; challenge comparison is still constant time; unkeyed blake2b constructors cannot fail. |
| #109 sys/dbus `MaxMessage`, `TooLargeError`, `DialContext` | Lengths are held as int64 and checked against the 128 MiB protocol limit before use; a skipped message closes its descriptors; an oversized reply fails only its own call. `FuzzRead` and `FuzzReadSkip` 20 s each clean. |
| #97 sweep: web/html `MaxBytes`, net/sse `MaxEventSize`, net/hpack `DefaultMaxListSize` and `ErrStringTooLarge`, net/qpack, net/punycode `MaxLength`, web/css/cascade `MaxImports`, net/httpcache `ErrNoDir` | Limits are applied before the allocation or the quadratic work they guard; the sse event size counts the joining newlines; an empty `DiskStore.Dir` fails closed in every method. Fuzz (sse, hpack) 20 s each clean. |
| storage/kv | Closed-database checks, the Windows `LockFileEx` lock and the unlock on a failed `Stat`; meta page validation bounds page size, high-water mark and free-list length. |
| archive/sevenzip `MaxPPMdMemory`, compress/ppmd | The model size is checked before `ppmd.NewReaderProps` allocates; ppmd refuses models over 1 GiB on 32-bit. `FuzzHeader` 20 s clean. |
| cad/dwg reader (new, 1,800 lines), cad/dxf OCS | File, object, entity and vertex limits; object framing uses int64 bounds; a work budget stops overlapping objects; text and raw reads are bounded by the bits left. `FuzzRead`, `FuzzReadObject` (dwg) and `FuzzRead` (dxf) 20 s each clean. Read in part, not line by line. |
| doc/pdf | Type 3 glyph procedures now use the cycle guard of forms; decode-budget refusals are reported; `noLimitStream` fits an int on 32-bit. |
| font/woff | The 32-bit offset and length checks added in the range are done in uint64 (`within`); `FuzzDecode` 25 s clean. |
| Secrets | `git log -p v0.5.1..main` searched for private-key headers, AWS, GitHub, GitLab and Slack token shapes, `Authorization:` headers with a value and a literal `RADON_GIT_TOKEN`: none. |
| Dependencies | go.mod has no requirements and there is no go.sum: standard library only. |
| CI | `.forgejo/workflows/ci.yml` gained the `GOARCH=386 go test -short` step; nothing else changed. |

### Commands run

- `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` (govulncheck v1.11.0, go1.26.12): "No vulnerabilities found."
- `go vet ./...`: clean. `GOARCH=386 go vet ./...`: clean.
- `GOARCH=386 go test -short -count=1 ./...`: 196 packages pass; encoding/cbor failed to build in that run only because a local harness file of this audit was removed while it ran, and passes when run again alone (`GOARCH=386 go test -short -count=1 ./encoding/cbor`).
- `CGO_ENABLED=1 go test -race -count=1` on auth/jose, auth/jwt, auth/webauthn, crypto/pkcs12, crypto/blake2b, sys/dbus, storage/kv, net/sse, net/hpack, net/qpack, net/punycode, net/websocket, net/httpcache, web/html, web/css/cascade, encoding/cbor: all pass.
- `go test -run '^$' -fuzz <target> -fuzztime 20s` (25 s for the re-runs), no failures: cad/dwg FuzzRead (44,944 execs) and FuzzReadObject (99,591), cad/dxf FuzzRead (36,432), sys/dbus FuzzRead (620,191) and FuzzReadSkip (661,404), archive/sevenzip FuzzHeader (84,999), crypto/pkcs12 FuzzDecode (730,691), auth/jose FuzzParseJWE (404,881), net/sse FuzzDecoder (353,363), net/hpack FuzzDecode (259,047), text/ocr FuzzLoadNet (648,179), net/websocket FuzzRead (277,979), encoding/cbor FuzzRoundTrip (163,025), font/woff FuzzDecode (16,276), media/ogg FuzzReader (76,207). Two targets ran too few inputs to count as fuzzed: storage/kv FuzzOpen (9 execs in 26 s) and media/mp4 FuzzReader (147).

### Not checked

- Not opened: `internal/sketch` (and its `web` tree), `intl` data tables and formatters beyond intl/message, `script/js`, `cad/cleanup`, `image/vectorize`, `image/docscan`, `font/outlinetext`, `text/ocr` layout (only its model loader was fuzzed), `web/css` other than cascade, `compress` beyond the option and error changes, radui-go.
- V2 was a pattern search, not a proof: other 32-bit wraps may remain (see the two follow-ups under V2). No fuzzing was run on 386.
- Windows and macOS code (storage/kv `lock_windows.go`, sys/assoc darwin) was read, not run. `go test -race` was not run on the whole module.
- Provenance and licensing of new code (cad/dwg `PROVENANCE.md` changed in the range) and whether merges were reviewed before landing were not audited in this pass.
- Memory and time at the default limits on 386 (V5) were not measured.

## Addendum 21 (2026-12-12): delta pass, `20e8908..main` (a10018e)

Security auditor, linux/amd64 (4 cores), go1.26.12. Range: every non-test Go change in `git diff 20e8908..a10018e` (45 files, +5488/-216): the new Experimental packages sys/mpris, encoding/vcard, encoding/urilist, image/xcursor and text/fuzzy (PRs #130, #131, #134, #135, #137); the sys/dbus Export race fix; image/gfx resampling (#139); unicode/norm Compose (#138); and the fixes #164, #165, #167, #168. Tracking issue: #179.

### Verdict

**TAG.** The pass first rated the range Medium (W1) with six Low findings; all seven were fixed and re-verified by reproducer on 2026-12-12 (failing on a10018e, passing on the fixes): W1 in 2407b97; W2-W7 in b90767d (W5), 5d52626 (W2, W4), f65caef (W2, W6), 30104e0 (W2, W3), 4c294b5 (W7); NOTICE fzf entry in e44a63a. Overall risk after fixes: Low. Addendum 20's V1, V2 a-f and V3 are fixed on main (V1 and V2 by re-running their reproducers, V3 by reading the fix and its tests). Accepted residual: encoding/urilist `FilePath` still returns UNC paths on Windows for ordinary hosts (Experimental; documented, accepted by the lead 2026-12-12).

### Findings

- **W1 (Medium, conditional), image/gfx `resample.go`:** the footprint of a device pixel was the source-space bounding box clamped only to the whole source, so a near-singular transform made each pixel of a thin strip read the whole source (1024² ResampleArea 4.9 s vs 3.5 ms bilinear). Fixed: at most 64 taps per axis; footprints up to 64 are bit-identical (SHA-256 over 800 draws matched).
- **W2 (Low):** encoding/vcard, encoding/urilist and text/fuzzy treated a negative limit as the default, not "no limit" (DECISIONS.md 2026-12-09); vcard computed `MaxLineLength+2`, which wraps at `math.MaxInt`. Fixed.
- **W3 (Low), encoding/vcard:** no cap on parameters per property; a 16 MiB card of `A;x;x;…:` lines allocated about 1.5 GiB. Fixed with `Options.MaxParams` (per card, default 10000).
- **W4 (Low, 32-bit), text/fuzzy `algo.go`:** `n*m` wrapped on 386 with a raised `MaxCandidateBytes` and panicked. Fixed (int64 compare).
- **W5 (Low), image/xcursor:** with `MaxSide` and `MaxPixels` both negative, `n*4` wrapped and `image.NewRGBA` panicked. Fixed.
- **W6 (Low, Windows), encoding/urilist:** any file URI host became a UNC path, including device paths (`\\.\pipe\…`); `ParseClipboard`'s doc promised other hosts were skipped. Fixed: device and odd hosts refused, `ParseClipboard` skips non-local hosts; `FilePath` keeps UNC for ordinary hosts with a security note in its doc.
- **W7 (Low), encoding/vcard:** binary values were written with raw CR/LF, allowing property injection for readers that end lines at CR. Fixed: stripped on write in all versions.
- **Informational:** xcursor accepts a hotspot equal to the width or height, as libXcursor does (now documented); compress/xz still reads a really large index whole (#174); sys/mpris `OpenUri`, `Raise` and `Quit` run for any session-bus peer, by design; NOTICE now credits fzf (MIT) for text/fuzzy.

### Method

`go vet` (amd64, 386), `go test -race`, `GOARCH=386 go test` on the 22 delta packages; `go test -fuzz` with 2 workers on vcard, urilist, xcursor, a local gfx resampler target, cbor, xz, fuzzy and mpris (30-120 s each, 0.3M-6.9M execs, no failures); govulncheck clean; secret-pattern scan of the range's history: 0 hits.

### Not checked

Windows and macOS behaviour (W6 tested through the unexported mapper on Linux); sys/mpris against a live bus under fuzzing; 386 runs of sys/dbus, image/gfx, doc/* and app/update; test-only files in the range. Follow-up nits (urilist non-ASCII and userinfo hosts, resampler sample placement comment) go to v1.1.
