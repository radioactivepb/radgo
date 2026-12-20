# Bug hunt 4: radlib-go (main 99260141), summary

29 confirmed bugs filed as issues #299-#327 on milestone v1.2.1, titles "B4 <ID> ...": 2 high, 10 medium, 17 low; 14 security-labelled; none needs-josh.
Every repro test was re-run by the supervisor in a clean worktree at 99260141 and fails as described (NET-1's repro needs an external quic-go module; confirmed by reading net/http3/http3.go:449).

Gates at 99260141: CGO_ENABLED=0 go build ./..., go vet ./..., CGO_ENABLED=1 go test -race -short ./... all pass.

Hunt 3 fix check: all fixes for #229-#296 hold. Stale old repro tests (not bugs): #235 test hangs (never sends WINDOW_ADJUST), #236 test now gets the fix's own error, #281 odf test counts len of a deliberately shared slice, #250 is doc-only by design (#297 idea open). #285 fix covered the reader only: filed as DOC-4 (#313). text/spell hunt 3 repro never matched a test name, so that fix is unchecked.

Areas with no confirmed finds: font, intl/video/media.

| # | ID | Sev | Labels | Title |
|---|---|---|---|---|
| #299 | COMPRESS-1 | high | bug | compress/zstd: levels 13-22 write corrupt frames when a match is cut short by a block end (binary tree grafted out of order) |
| #300 | IMAGE-1 | high | bug | image/meta: Rewrite/Strip corrupt the VP8X canvas size of WebP files (operator precedence in width/height decode) |
| #301 | CRYPTO-1 | medium | bug,security | auth/jose: RSA JWKs have no maximum modulus size, so one Verify with an attacker-supplied "jwk" costs seconds of CPU |
| #302 | CRYPTO-2 | medium | bug,security | auth/webauthn: an attestation certificate with a huge RSA key costs seconds per registration (cose.VerifyWith has no RSA size cap) |
| #303 | CRYPTO-3 | medium | bug,security | crypto/ocsp: ParseResponseForCert runs each embedded responder certificate's signature check before checking the issuer signed it (CPU DoS) |
| #304 | DOC-1 | medium | bug,security | doc/xlsx: Cell.String / Sheet.ReadAll / FormatNumber panic on a number near MaxFloat64 (index out of range in sci) |
| #305 | DOC-2 | medium | bug | doc/xlsx: TimeSerial (and so the Writer) gives a wrong serial for any date after 2192-04-09 |
| #306 | IMAGE-2 | medium | bug,security | image/meta: PNG reader inflates every compressed text chunk (64 MiB each) regardless of keyword: 6 MB file = 20 s and 15 GB allocated |
| #307 | INTERNAL-1 | medium | bug | internal/apicompat: an exported interface gaining an unexported method is not reported as a break |
| #308 | NET-1 | medium | bug,security | net/http3: RoundTrip keeps every 1xx interim response with no limit, so a server can grow client memory without bound |
| #309 | NET-2 | medium | bug,security | net/ice: Binding requests are read with attributes that follow MESSAGE-INTEGRITY, so unauthenticated ICE-CONTROLLING / USE-CANDIDATE are obeyed |
| #310 | WEB-1 | medium | bug | web/css/cascade: var() substitution memo keys on value addresses it does not keep alive, so a restyle can return another element's stale value |
| #311 | CRYPTO-4 | low | bug | encoding/plist: Marshal(XML) silently replaces control characters and invalid UTF-8 in strings and keys with U+FFFD |
| #312 | DOC-3 | low | bug | doc/xlsx: Writer stores a carriage return raw, so it reads back as a line feed |
| #313 | DOC-4 | low | bug | doc/xlsx: fix for #285 only caps the reader; exported FormatNumber is still quadratic in the decimals of a code (1 MiB code takes minutes) |
| #314 | DOC-5 | low | bug | cad/cleanup: Piece.Flatten gives 4 chords for a full circle when tol/radius is below about 1e-16 (a tighter tolerance gives fewer points) |
| #315 | IMAGE-3 | low | bug | image/meta: Summary accepts XMP GPSLatitude beyond +-90 degrees (xmpCoord uses one 180 limit for both axes) |
| #316 | NET-3 | low | bug,security | net/turn: authenticated requests accept success responses with no MESSAGE-INTEGRITY, or with only MESSAGE-INTEGRITY-SHA256 (never checked) |
| #317 | NET-4 | low | bug,security | net/ssh: LoadKnownHosts ignores the scanner error, so a line over 1 MiB silently drops the rest of the file (including @revoked entries) |
| #318 | SYSAPP-1 | low | bug,security | app/build: Publish and the AppImage runtime download follow https to http redirects (token sent in the clear) |
| #319 | SYSAPP-2 | low | bug | sys/idle: Watch reports another session's logind Lock/Unlock as this session's |
| #320 | SYSAPP-3 | low | bug | sys/memfd: a second File.Close closes an unrelated descriptor |
| #321 | TEXT-1 | low | bug,security | text/highlight: a grammar whose patterns include themselves ($self at the root, or a #a/#b cycle) overflows the stack in Tokenize (fatal) |
| #322 | TEXT-2 | low | bug,security | text/highlight: a capture whose patterns include $self re-tokenizes its own text without end (fatal stack overflow) |
| #323 | WEB-2 | low | bug | web/css/property: font shorthand drops its width keyword (font: condensed 12px serif resets font-width) |
| #324 | WEB-3 | low | bug | web/css: calc() that evaluates to NaN in a color channel becomes "none" (missing) instead of 0 |
| #325 | WEB-4 | low | bug | web/css: Color.SRGB/RGBA return NaN components for colors with huge or infinite channels (gamut mapping treats NaN as in gamut) |
| #326 | WEB-5 | low | bug | web/html: Prescan misses the charset in a meta content attribute when a non-UTF-8 byte comes before it |
| #327 | WEB-6 | low | bug | web/css/cascade, web/css/media: Unicode case folding where HTML/CSS require ASCII case-insensitivity (rel="ſtylesheet", type="text/cſſ", darK) |

Worker reports: 01-net.md 02-sysapp.md 03-web.md 04-crypto.md 05-compress.md 06-text.md 07-image.md 08-internal.md 09-font.md 10-doc.md 11-intlmedia.md (each has suspected items not filed). Repro tests: repro-tests/<pkg path>/zz_b4_*_test.go. Findings JSON: findings/.
