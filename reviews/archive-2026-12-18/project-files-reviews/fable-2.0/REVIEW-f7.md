# Review: radlib-go fix/f7-radlib (81ad0b6c) against origin/v2 (d1eb9e4f), fixes #426-#438

- **Status:** Done.
- **Role and task:** engineer-reviewer, Fable 5.2 (claude-fable-5-2; same model as the author, not a stronger one). Review the 13 pass-7 fixes.
- **Verdict: Approve with nits.** No blocker. One Should fix (desktopentry, a one-character change), two nits, and one bug found on the way that is not from this branch.
- **Evidence:** fresh worktrees of head and base (both removed, reference clone clean); full diff read (36 files, +1556/-69); linux/amd64 real runs, GOARCH=386 binaries run on the same box. Nothing pushed. Windows and macOS not run (no platform code in the diff).

## Findings

### Should fix: encoding/desktopentry/desktopentry.go:201, a key whose locale holds "]" is now dropped on Parse then Bytes
`writableKey` refuses a locale containing `]`. Parse does produce such a locale: `K[a]b]=v` reads as key `K`, locale `a]b` (first `[`, last `]`), and writing it back gave the same line that reads back the same. At head the line is silently left out; base kept it. This contradicts the WriteTo doc and the DECISIONS line ("Nothing Parse returns is affected, except a name with a carriage return").
Evidence: Parse then Bytes over 234,006 parseable random inputs, base against head: 154 inputs without any CR differ, all of this shape (for example `"[G]\nK[]K]=;\\n;[x=["` gives `"[G]\n"` at head). The other 5,315 differences all have a CR inside a name, which is the documented exception.
Fix: take `]` out of the locale set (`"\r\n="`); a `]` in a locale cannot add a line or a key. Add the case to issue430_test.go and correct the doc sentence.

### Nit: package READMEs not regenerated
lzma, xz, desktopentry, brotli and pdf doc comments changed; README.md (gomarkdoc) of those packages has no MaxDictSize text. DECISIONS says so. Regenerate before the tag.

### Nit: sevenzip and zipx residual memory (lead decision, bound is real)
archive/sevenzip/reader.go:544 and :562-565, archive/zipx/zipx.go:117-121 pass no limit. I checked the bound: the window is min(declared dictionary, declared unpack size, bytes produced), never more. It is real but only as strong as the declared size: an archive that declares a 2 GiB entry and dictionary still makes the reader hold 2 GiB while the entry is streamed (the P7FMT-7 shape). The release notes say this honestly. A 7z unpack size of 2^63 or more reaches lzma as a negative size (treated as unknown), which changes nothing here since the declared size is already unbounded. No action for 2.0; the open question for a `sevenzip` option is in DECISIONS.

### Not from this branch (new, low): text/regex back reference in u/v mode matches half of a surrogate pair
`/(.)\1/u` on units D801 D801 DC28 gives [0,2] at base and head; node 22 gives null (in u mode the input is code points, so a lone D801 does not equal U+10428). 100 of 38,920 random cases, identical at base and head, flags u, ui, uis, vi. The #436 loop at text/regex/vm.go:1198 slices the compared region first, so it does not see the pair either. Suggest a separate issue: in unicode mode, fail a back reference whose compared region ends between the halves of a pair.

## Per fix

| Issue | Repro (zz_p7_*) at head | Checked | Result |
|---|---|---|---|
| #426 yaml tabs | pass, 0.01 s | 252,846 inputs (yaml-test-suite files with 3 tab variants each, 250,000 random tab/blank/indicator strings): Unmarshal, Parse, struct decode identical to base | ok |
| #427 ini | pass, 0.2 s | 300,000 random inputs plus testdata into 5 target shapes (maps, slices, struct, pointers): identical to base | ok |
| #428 toml, yaml | pass | only int into float32 that is not exact changed (16777217, 33554434, 2^64-1); yaml also refuses uint64 not exact in float64, as the doc says | ok |
| #429 vcard | pass | one replacer entry, read | ok |
| #430 desktopentry | pass | see Should fix | ok with one regression |
| #431 lzma 386 | pass on GOARCH=386 | compare is in int64; getByte and copyMatch are only reached after valid | ok |
| #432 lzma/xz MaxDictSize | old repro now gets ErrDictTooLarge (expected; it asserted the old behaviour) | checkDict runs before the Reader and window exist; xz checks in blockHeader before NewReader2Options; window minimum 4096 kept. Round trips: our xz and lzma writers levels 1-9 on 5 MiB mixed data, read back here and by system xz; system `xz -0..-9`, with `-e`, with `-T2 --block-size=1MiB`, and `--format=lzma`, all read with the default. `--lzma2=dict=256MiB` refused with no output by default (stream and seekable reader), read with MaxDictSize 256 MiB; 128 MiB accepted; 256 MiB with -T2 (size in block header) accepted. API diff by `go doc`: only the additions the lead approved. API.md limits, DECISIONS and release notes have it | ok |
| #433 brotli | pass, 20 s (470 MB synthetic stream), "unexpected EOF", no panic | recover is deferred around run and flush and closes the pipe; a panicking source also becomes an error. Zero-output commands cost at least one distance extra bit each, so the loop stays linear in the input | ok |
| #434 xz empty Read | pass | read | ok |
| #435 pdf | pass, also on 386 | bits.Mul64 check before make | ok |
| #436 regex backref | pass | 38,920 random back-reference cases against node 22: 181 fixed, 0 new mismatches | ok |
| #437, #438 Oniguruma | pass | 179,787 random pattern/input pairs base against head: all 4,013 differences are on inputs with CR, U+2028/9 or a supplementary character; sampled ones are correct at head | ok |

## Gates (head, touched packages plus sevenzip, zipx, extract, app/update, text/highlight)
- `gofmt -l`: clean. `go vet` amd64 and GOARCH=386: clean.
- `go test -count=1 -short`: 15 packages ok.
- `GOARCH=386 go test -count=1 -short`: 15 ok.
- `go test -count=1 -short -race`: 15 ok.
- No cgo, no new dependency.

## Not done or not verified
- No real Oniguruma here; #437/#438 judged by documented semantics.
- sevenzip and zipx were not tested with a crafted hostile archive; the bound was checked by reading the code.
- Non-short lzma test (96 MiB) ran only through the author's TestIssue432 names in -short skips; the full `./...` gate was not run.

## Next
engineer-senior: fix the locale `]` (desktopentry.go:201) and regenerate READMEs; then engineer-lead can merge. Lead: file the back-reference surrogate bug.
