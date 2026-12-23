# 2.1 feature review: frev-A (radlib-go, M-rated features)

Reviewer: engineer-reviewer on Fable 5.2, medium effort. Date: Dec 19 2026.
Base: origin/v2.1 at 7282d403. Detached worktree /root/wt-frev-A (removed). No code pushed.
Platform: Linux amd64 (Ubuntu 24.04), plus GOARCH=386 tests and `go vet` with GOOS=windows and GOOS=darwin. Nothing ran on real Windows or macOS.

Overall: **Approve with nits.** One MEDIUM issue filed (#551, sys/mimeinfo). No HIGH findings.

## Checks run on all 14 packages
- `go test -short`: all pass.
- `go vet` with GOOS=windows, GOOS=darwin and GOARCH=386: clean.
- GOARCH=386 `go test -short` on argon2, bcrypt, msgpack, mimeinfo, volume, settings, diff, fontconfig: pass.
- `-race -short` on app/settings, storage/lru, sys/volume, sys/mimeinfo: pass.
- Each package's own fuzzers for 25 s each (msgpack x3, jsonc x3, diff x3, fontconfig FuzzParse, mimeinfo FuzzParseMagic and FuzzParseGlobs, settings FuzzOpen): no crashers. Not fuzzed: fontconfig FuzzDesktopValues and FuzzGlob, mimeinfo FuzzParseComments and FuzzPairs, volume FuzzVolumeMountinfo.

## #341 crypto/argon2, crypto/bcrypt: OK
- Differential against golang.org/x/crypto v0.62.0 in a separate temp module: 300 random parameter sets for `IDKey` and `Key` (time 1-4, memory 0-600 KiB, threads 1-9, key length 1-200) give identical bytes; 120 bcrypt hashes verify both ways (ours by x/crypto, theirs by ours), including password lengths 0, 1, 55, 56, 71, 72; a flipped password bit is rejected.
- Constant-time compare: `subtle.ConstantTimeCompare` at crypto/argon2/phc.go (VerifyWith) and crypto/bcrypt/bcrypt.go (CompareHashAndPasswordWith). Both check cost limits before doing any work.
- Hostile encodings: argon2 caps encoded length (1024), m, t, p and m×t before allocating, with a 386 address-space check; bcrypt refuses cost above 16 by default.
- LOW: `bcrypt.CompareOptions.MaxCost` negative (bcrypt.go, `min(opt.MaxCost, MaxCost)`) refuses every hash; the doc only defines 0 and values above 31. Fix: treat negative as the default or document it.
- Not covered: the argon2 CLI and PHP testdata were not regenerated; timing was not measured.

## #343 text/semver, storage/lru, text/glob: OK
- semver: differential against node-semver 7.7.4 (the copy bundled with npm): 6000 random ranges x {includePrerelease on, off} x 1050 versions. Error/no error, `Range.String` and every `Contains` answer agree: 0 mismatches in 12000 cases.
- lru: randomized invariant probe, 3 policies x 300 seeds x 2000 operations (Add, AddTTL, Get, Remove, Resize, Purge, clock steps, cost bound): Len <= Cap, Keys matches Len, OnEvict accounting matches a shadow map, ghost entries bounded, cost bound holds. No failures. `GetOrLoad` read for cancel and panic paths; the OnEvict-panic-on-load-goroutine crash is documented.
- glob: `Ignore` differential against git 2.43.0 `check-ignore --no-index` on 60 random repositories with nested .gitignore files: 0 mismatches. `Pattern.Match` equals "some `Expand` result matches with NoBraces" on 40000 random patterns x 3 option sets; agrees with `path.Match` on the documented subset; `CouldMatchUnder` never prunes a matching path.
- Not covered: ARC and S3-FIFO hit-rate quality; `Ignore.WalkDir` on real symlink trees; Windows path handling in glob (it is slash-only by design).

## #344 text/diff, encoding/jsonc, encoding/msgpack: OK
- diff: 700 random text pairs (CR, missing final newline, lines that look like patch syntax): `Apply(a, Unified(a,b)) == b`, the reverse patch gives a, `Parse(String())` round-trips, GNU `patch` applies our output to the same result, and GNU `diff -U n` output parsed and applied by us gives b. 0 failures. Worst case: 500k random lines per side took 1.9 s (non-minimal script, as documented); a hostile 2000-hunk patch on repetitive text stops at MaxWork in 0.6 s.
- jsonc: 37 hand cases (trailing commas, comment placement, BOM, duplicate keys through escapes, empty documents, depth and size limits, stream decoding, error line and column) all behave as documented.
- msgpack: 28 known encodings match byte for byte (smallest integer forms, float32/64, the three timestamp forms, sorted map keys); 3000 random struct round-trips; hostile length headers (array32/map32/str32/bin32/ext32 claiming 2 to 4 GiB with no payload) are rejected without allocating. Allocation charging (`charge`/`chargeN`) read at every allocation site in unmarshal.go.
- NIT: #344 asked for a jsonc decoder that keeps comments for round-trip editing; it is not built, and doc.go says so ("not supported yet"). Needs its own issue if still wanted.
- LOW (msgpack): boxed integers and floats inside `[]any` are charged as 16 bytes for the interface word but not for the boxed value, so MaxAlloc undercounts by at most 8 bytes per element (unmarshal.go, `any`, kArray case). Bounded by MaxArrayElements; no fix needed before 2.1.
- Not covered: msgpack `ExtTypes` with user types, the encoder options (`SortStructFields`, `CompactFloats`, `OldSpec`) beyond defaults, diff `Words`/`Graphemes` splitting rules, diff `IgnoreBlanks` and fuzz-factor placement against GNU patch.

## #347 font/sysfont, font/fontconfig: OK
- fontconfig: `Load(nil)` on this machine's real configuration (41 files, fontconfig 2.15.0), then `Substitute` against `fc-pattern -c` for 15 patterns (generic families, named families, lang=ja/ko/ar/zh-cn, weight and slant, two families, upper-case generic, system-ui): identical family order after removing fc-pattern's duplicates.
- sysfont: diff against v2.0.0 read. API is additive (`Preferred` new; `Dirs`, `SansSerif`, `Monospace` keep their signatures). The package stays Stable and exposes no fontconfig type.
- LOW: font/sysfont example tests and sysfont_test.go:95 call `SansSerif()`/`Monospace()` without the stub that settings_test.go uses, so they read the machine's real fontconfig files (read-only). The session bus is cut off by IsolatedMain. Fix: stub `loadConfig` in those tests too, or accept.
- Behaviour change to note for release notes: the first `SansSerif`/`Monospace`/`Preferred` call on Linux can now wait up to 2 s for the settings portal. Documented.
- Not covered: KDE kdeglobals path, the real GNOME settings portal, BSDs, hostile-config limits beyond the package's own limits_test.go.

## #469 app/settings: OK
- Probes: zero values (empty string, 0, false, empty slice, nil slice) written and read back correctly over a non-zero default; two stores on one file merge each other's keys; a hand-edited file with a type error is left alone and the change stays pending, as documented; environment values apply and are not written to the file.
- Lock order, Close, timer and watcher goroutine exits read; `-race` clean.
- LOW: `settings.toml.lock` stays in the config folder for good (settings.go, `lockFile`). The doc names the lock file but not that it is never removed. Fix: one doc sentence.
- LOW: a user file over 1 MiB, or one with a single wrong-typed key, is renamed to `.corrupt` on Open and every other setting in it is dropped. Documented; consider keeping the keys that do decode. Design question, not a bug.
- Not covered: Windows (LockFileEx, atomic replace while watched) and macOS; `Migrate` chains; crash between lock and write.

## #470 sys/mimeinfo: findings
- Filed **#551 (MEDIUM, size S)**: text that is not valid UTF-8 is `application/octet-stream`, where GIO says `text/plain`; it also flips the multi-glob tie-break (X.SDP, x.pcf, x.gbr, x.spx). `looksText`, mimeinfo.go:190-213.
- Evidence for the rest: differential of 4497 generated files (every simple glob in /usr/share/mime/globs2, with upper-case and double-extension variants, x 15 contents) against `gio info` (GLib 2.80, shared-mime-info 2.4): 7 mismatches, all explained by #551.
- LOW (Windows, not run): UTF-16 text with a BOM, common on Windows, contains NUL bytes and falls to `application/octet-stream` in `fallback` when the registry has no Content Type. Fix: treat a UTF-16 BOM as text in the Windows fallback.
- Not covered: `Comment` translations and `IconNames` against GIO beyond the package tests; the macOS UTType code; the reload-after-CheckInterval path.

## #475 sys/volume: OK
- Read: mountinfo parser (size, line and count caps), epoll watcher fd lifecycle, Watch loop, UDisks2 mount/unmount/eject, Windows and macOS lists. `-race` and 386 pass.
- LOW (Windows, not run, from the API contract): `SpaceOf` doc says "path may be any file or folder", but sys/volume/windows.go `spaceOf` passes the path straight to `GetDiskFreeSpaceExW`, which takes a directory and fails with ERROR_DIRECTORY for a file. Fix: on that error retry with `filepath.Dir(path)`. Needs a Windows run to confirm; not filed.
- LOW (Windows, not run): `driveVolume` calls `GetVolumeInformationW` on removable drives without `SetErrorMode(SEM_FAILCRITICALERRORS)`; an empty card reader can raise a "no disk" dialog on older Windows. Check on a real machine.
- LOW: `Watch` closes its channel without ctx ending if the epoll wait fails (linux.go `run` returns, volume.go `watchLoop` sees the trigger closed). Doc says "until ctx ends". Fix: fall back to `tick`, or document.
- Not covered: real UDisks2, real removable media, macOS getfsstat, Flatpak sandbox.

## Issues filed
- radlib-go #551, MEDIUM, size S, milestone v2.1.0: sys/mimeinfo non-UTF-8 text typed as octet-stream.
