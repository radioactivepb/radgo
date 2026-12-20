# Review: radlib-go F3 fix branches

Reviewer: engineer-reviewer, Fable 5.2 (claude-fable-5-2), 2026-12-17. Authors ran on Opus 5.5.
Base origin/v2 7d95605. Branches: origin/fix/f3-net 76385dc (#359-#370), origin/fix/f3-fmt-sys 5b4491d (#352-#358, #371-#374, #376-#379).
Only blocking findings are listed in full; two non-blocking notes are at the end.

## Verdict

| Branch | Verdict |
|---|---|
| fix/f3-net | **Changes required** (1 blocker, small) |
| fix/f3-fmt-sys | **Changes required** (1 blocker, small) |

Everything else in both branches is approved as it stands.

## Blockers

### B1 (f3-net, #361) net/dtls: the RSA cap does not cover the certificate chain
`net/dtls/auth.go:160-198` (`verifyChain`), cap added only at `auth.go:114` (`verify`).

The cap is checked where the handshake signature is verified with the leaf key. When chain verification is on (client without `InsecureSkipVerify`; server with `VerifyClientCertIfGiven` or `RequireAndVerifyClientCert`), `certs[0].Verify` runs first and checks the leaf's signature against every intermediate the peer sent. The peer picks that intermediate's key, so the same CPU cost is reached one step earlier.

Measured on the branch (temporary in-package test, removed): leaf plus one intermediate with a random 400,000-bit RSA key and a leaf signature of the same length is 100,553 bytes (under `maxHandshakeMessage` 131,072). `verifyChain` took 5.0 s before returning bad_certificate; 131,072 bits took 0.56 s; 16,384 bits took 8 ms.

Fix: in the parse loop of `verifyChain`, refuse any certificate whose key is `*rsa.PublicKey` with `N.BitLen() > maxRSABits` (bad_certificate), before `Verify`. crypto/tls does the same for every certificate in the chain. Add a test with an oversized intermediate. The DECISIONS line for #361 then holds as written.

### B2 (f3-fmt-sys, #372) sys/fswatch: Remove of a symlink recursive root leaves its subdirectories watched
`sys/fswatch/fswatch.go:258` (`Remove`: `filepath.WalkDir(path, ...)`).

`AddRecursive` now follows a symlink given as the root (walks `path + separator`). `Remove` still walks the bare link, which WalkDir does not follow, so only the root watch is dropped. Before this branch nothing was watched, so this is new incorrect behaviour.

Measured on the branch (temporary test, removed), Linux, native and poll backends: `AddRecursive(link)`, `Remove(link)`, then creating `link/sub/x` still delivers `CREATE .../link/sub/x`. The same sequence on the real directory delivers nothing. The watches (inotify descriptors, kqueue file descriptors) stay until Close.

Fix: use the same root in `Remove` as in `AddRecursive` (trailing separator when Lstat says symlink, map the root back to `path`), and add the Remove case to `issue372_test.go`.

## Checked and found correct

- **#354 deflate64 (high):** one-line condition is right. Both new tests fail on base code and pass on the branch; `TestReferenceFiles` passes. My own differential run (all 12 reference streams, source chunk sizes 1 to 1 MiB, random read sizes, plus `WriteTo`) matches one-shot `Decode` in every case.
- **#355 av1 (high):** `idLen = additional + delta` matches the AV1 spec (minus_1 + minus_2 + 3 with both fields already stored in full). New libaom stream test fails on base, passes on branch; golden and reference tests pass.
- **#356, #373, #374** tests fail on base and pass on branch. #357, #358 (same rules as archive/zip CreateHeader; only one `CreateRaw` call in zipx), #352, #353, #379 read and tested.
- **#359-#368, #370:** read in full. Caps (16384-bit RSA, 256 TWCC gap, 100 remotes, 32 early records, 8 MiB NAL) are sane. `go test` with GOARCH=386 passes for net/punycode.
- **#369: I agree it is not a bug.** I fetched whatwg/url main `url.bs` and WPT master `urltestdata.json` myself: the spec says an ASCII domain is returned lowercased "regardless of Unicode ToASCII's outcome, due to web compatibility" (url.bs lines 957-958), and WPT expects `http://a.b.c.xn--pokxncvks` to parse ("Domain is ASCII, but a label is invalid IDNA"). The DECISIONS line is accurate.
- **macOS/BSD/Windows, traced only (not run):** #371 kqueue (reopen on identity change keeps the roots set, vanished root drops descriptors, no fd confusion inside one event batch), #376 tags, #377 send under `m.mu`, #378 `fileURLPath`. `go vet` passes for darwin/arm64, freebsd/amd64, windows/amd64, linux/386.
- **Behaviour changes documented:** #372 and #378 in doc comments, package READMEs and DECISIONS.
- **API:** `go run ./internal/apicompat -old 7d95605 -new <branch>`: 0 failing for both.
- **Merged together:** one conflict, `DECISIONS.md` (both branches append at the end; keep both blocks). With that resolved: `go build ./...` and `go vet` clean, all 23 touched packages pass, `-race` passes for quic, ssh, ice, dtls, http3, rtcp, fswatch, kv, hotkey. New tests are fast (slowest 0.1 s).

## Non-blocking notes

- #356 `media/mp4/reader.go:780-787`: a `traf` skipped for a missing `tfhd` or unknown track id does not update `prevEnd`, so the next `traf` takes its base from an older one. Only for files that are already odd.
- DECISIONS lines for #371, #376/#377 and #378 have no "Source:" file reference.

## Not verified

Nothing was run on macOS, BSD or Windows. `go test ./...` for the whole module was not run; only the touched packages and net/idna.
