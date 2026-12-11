# Documentation gate audit (issue #55)

Date: 2026-12-11. Branch: docs/55-doc-gate. Audited: every non-internal Go package directory in the module (193 non-main packages).

## Gate definition used

Written in PLAN.md "Documentation gate" (2026-12-08) and API.md "Documentation". Checked mechanically:

1. Package doc comment present (item 1).
2. Every exported identifier has a doc comment that starts with its name ("A"/"An"/"The" allowed) (item 2). A grouped const, var or type declaration passes when a comment in the group names the identifier (range comments such as "BorderSolid through BorderOutset" count) or the group has a doc.
3. At least one `Example` function in `_test.go` files (item 3). "Real size" is not defined in the gate; this audit treats 20 or more exported identifiers as real size.
4. The package is listed in README.md (item 7 and API.md).
5. Status wording: PLAN.md and API.md do not require a "Status" line (PLAN says the stable list starts empty), so this is reported as information, not a failure.

Checker: `.docgate/main.go` in the clone (untracked, uses go/parser and go/doc; run `cd .docgate && go build -o docgate . && ./docgate ..`). It reads the AST only, so it checks presence and naming, not accuracy (PLAN's audit also asks that docs match behaviour; that needs a human or senior pass).

## Result

| Check | Before | After this branch |
|---|---|---|
| Packages without a package doc | 0 | 0 |
| Packages not in README | 0 | 0 |
| Packages with a flagged doc gap | 16 | 4 (all false positives, listed below) |
| Flagged identifiers (missing or misnamed) | 196 | 33 (all false positives) |
| Packages of real size with no Example | 14 | 14 (needs judgement) |

## Mechanical gaps fixed (docs only, no code change)

| Package | Fixed |
|---|---|
| compress/ppmd | none needed (shared comment covers MaxOrder, MaxMemSize) |
| image/bmp | HeaderInvalid |
| image/incremental | FormatUnknown |
| image/svg | Element.ParentElement (comment began "Parent") |
| image/vectorize | Kind.String |
| intl/number | RoundingMode constants (8) |
| intl/plural | Category constants (6) |
| media/matroska | TrackError.Error |
| script/js/ast | 104 identifiers: node types, token, scope, binding, member and property kinds, Span.Start/End; UnaryExpr and UpdateExpr comments renamed |
| web/css/selector | QueryAll (comment began "Parse") |
| web/html | NodeType and QuirksMode constants (10) |

Checker false positives, left as they are: image/gfx/displaylist ID types, sys/objc Point/Size/Rect and sys/win32 handle types (grouped declarations with a group comment or per-line comments), web/layout (Border*, ContentCloseQuote and similar, Box.LastChild and Box.NextSibling are covered by range or pair comments), net/cookiejar SameSiteLax and SameSiteStrict (documented by a shared comment).

## Gaps that need judgement

| # | Gap | Packages | Why not mechanical |
|---|---|---|---|
| A | No runnable Example, package of real size (exported identifiers) | math/geom (207), web/dom (490), web/csp (263), script/js/ast (215), web/fetch (167), image/bmp (47), image/incremental (46), intl/number (34), intl/collate (22), image/ico (23), intl/plural (20), net/idna (8), intl/list (7), intl/reltime (6) | An Example needs a meaningful use and a verified `// Output:`; several packages are sketches (image/incremental, script/js/ast) whose API may change |
| B | No Status or Experimental wording in the package doc (62 packages have it, 131 do not) | all packages not listed as Experimental; the full list is in the table below | PLAN.md has no stable list yet and API.md does not require a Status line; deciding which packages are stable is a lead decision. Also decide whether API.md should require a Status line |
| C | Docs accuracy not verified | all | The gate asks that docs match behaviour, units and errors; this audit checks presence only |

Packages with no Status wording in the package doc:

`app/instance` `app/pack` `app/update` `archive/extract` `archive/sevenzip` `archive/squashfs` `archive/zipx` `auth/jose` `auth/jwt` `auth/webauthn` `compress/bcj` `compress/brotli` `compress/bsdiff` `compress/bzip2` `compress/deflate64` `compress/lz4` `compress/lzma` `compress/ppmd` `compress/snappy` `compress/xz` `compress/zstd` `crypto/blake2b` `crypto/chacha20poly1305` `crypto/cose` `crypto/md4` `crypto/minisign` `crypto/ocsp` `crypto/pkcs12` `crypto/pkcs8` `crypto/scrypt` `doc/docx` `doc/epub` `doc/markdown` `doc/odf` `doc/pdf` `doc/rtf` `doc/xlsx` `encoding/cbor` `encoding/desktopentry` `encoding/ini` `encoding/plist` `encoding/sqlite` `encoding/toml` `encoding/yaml` `font/color` `font/sfnt` `font/shape` `font/sysfont` `font/woff` `hash/xxhash` `image/anim` `image/apng` `image/avif` `image/colorspace` `image/exif` `image/gfx` `image/gifanim` `image/icc` `image/iptc` `image/jpegmeta` `image/meta` `image/qr` `image/sixel` `image/webp` `image/xmp` `intl/collate` `intl/datetime` `intl/displaynames` `intl/duration` `intl/list` `intl/locale` `intl/message` `intl/number` `intl/plural` `intl/reltime` `media` `media/matroska` `media/mp4` `media/ogg` `net/altsvc` `net/bloburl` `net/cookiejar` `net/dataurl` `net/dnsmsg` `net/doh` `net/hpack` `net/http3` `net/httpcache` `net/idna` `net/mimesniff` `net/ntlm` `net/psl` `net/punycode` `net/qpack` `net/quic` `net/sftp` `net/sse` `net/ssh` `net/url` `net/websocket` `storage/kv` `sys/assoc` `sys/autostart` `sys/dbus` `sys/dirs` `sys/fswatch` `sys/keyring` `sys/memfd` `text/buffer` `text/fts` `text/highlight` `text/highlight/grammars` `text/highlight/themes` `text/hyphen` `text/hyphen/patterns` `text/regex` `text/spell` `text/textenc` `unicode/bidi` `unicode/linebreak` `unicode/norm` `unicode/segment` `unicode/width` `video/av1` `web/css` `web/css/cascade` `web/css/media` `web/css/property` `web/css/selector` `web/html` `web/sri` 

## Per-package table

The Missing and Misnamed columns are the checker's output after the fixes; the remaining non-zero rows are the false positives above.

| Package | Exported | Pkg doc | Status wording | Missing docs | Misnamed docs | Examples | README |
|---|---|---|---|---|---|---|---|
| app/build | 78 | yes | yes | 0 | 0 | 6 | yes |
| app/instance | 13 | yes | no | 0 | 0 | 2 | yes |
| app/pack | 13 | yes | no | 0 | 0 | 2 | yes |
| app/update | 25 | yes | no | 0 | 0 | 2 | yes |
| archive/extract | 20 | yes | no | 0 | 0 | 1 | yes |
| archive/sevenzip | 44 | yes | no | 0 | 0 | 2 | yes |
| archive/squashfs | 7 | yes | no | 0 | 0 | 1 | yes |
| archive/zipx | 16 | yes | no | 0 | 0 | 1 | yes |
| auth/jose | 94 | yes | no | 0 | 0 | 4 | yes |
| auth/jwt | 26 | yes | no | 0 | 0 | 1 | yes |
| auth/oauth2 | 50 | yes | yes | 0 | 0 | 2 | yes |
| auth/oidc | 22 | yes | yes | 0 | 0 | 1 | yes |
| auth/webauthn | 49 | yes | no | 0 | 0 | 1 | yes |
| cad/cleanup | 28 | yes | yes | 0 | 0 | 5 | yes |
| cad/drawing | 65 | yes | yes | 0 | 0 | 14 | yes |
| cad/dwg | 18 | yes | yes | 0 | 0 | 4 | yes |
| cad/dxf | 23 | yes | yes | 0 | 0 | 2 | yes |
| compress/bcj | 20 | yes | no | 0 | 0 | 1 | yes |
| compress/brotli | 14 | yes | no | 0 | 0 | 1 | yes |
| compress/bsdiff | 5 | yes | no | 0 | 0 | 1 | yes |
| compress/bzip2 | 7 | yes | no | 0 | 0 | 1 | yes |
| compress/deflate64 | 10 | yes | no | 0 | 0 | 1 | yes |
| compress/lz4 | 22 | yes | no | 0 | 0 | 2 | yes |
| compress/lzma | 20 | yes | no | 0 | 0 | 1 | yes |
| compress/ppmd | 33 | yes | no | 0 | 0 | 1 | yes |
| compress/snappy | 19 | yes | no | 0 | 0 | 2 | yes |
| compress/xz | 26 | yes | no | 0 | 0 | 2 | yes |
| compress/zstd | 51 | yes | no | 0 | 0 | 4 | yes |
| container/btree | 66 | yes | yes | 0 | 0 | 7 | yes |
| crypto/blake2b | 10 | yes | no | 0 | 0 | 3 | yes |
| crypto/chacha20poly1305 | 6 | yes | no | 0 | 0 | 1 | yes |
| crypto/cose | 41 | yes | no | 0 | 0 | 1 | yes |
| crypto/md4 | 4 | yes | no | 0 | 0 | 1 | yes |
| crypto/minisign | 22 | yes | no | 0 | 0 | 1 | yes |
| crypto/ocsp | 9 | yes | no | 0 | 0 | 1 | yes |
| crypto/pkcs12 | 12 | yes | no | 0 | 0 | 3 | yes |
| crypto/pkcs8 | 4 | yes | no | 0 | 0 | 1 | yes |
| crypto/scrypt | 1 | yes | no | 0 | 0 | 1 | yes |
| doc/docx | 32 | yes | no | 0 | 0 | 5 | yes |
| doc/epub | 26 | yes | no | 0 | 0 | 2 | yes |
| doc/markdown | 47 | yes | no | 0 | 0 | 6 | yes |
| doc/odf | 16 | yes | no | 0 | 0 | 2 | yes |
| doc/pdf | 169 | yes | no | 0 | 0 | 11 | yes |
| doc/rtf | 5 | yes | no | 0 | 0 | 2 | yes |
| doc/xlsx | 72 | yes | no | 0 | 0 | 3 | yes |
| encoding/cbor | 32 | yes | no | 0 | 0 | 2 | yes |
| encoding/desktopentry | 33 | yes | no | 0 | 0 | 3 | yes |
| encoding/ini | 18 | yes | no | 0 | 0 | 2 | yes |
| encoding/jsonc | 27 | yes | yes | 0 | 0 | 6 | yes |
| encoding/jsonpatch | 43 | yes | yes | 0 | 0 | 8 | yes |
| encoding/jsonpointer | 43 | yes | yes | 0 | 0 | 5 | yes |
| encoding/msgpack | 123 | yes | yes | 0 | 0 | 8 | yes |
| encoding/plist | 9 | yes | no | 0 | 0 | 2 | yes |
| encoding/sqlite | 28 | yes | no | 0 | 0 | 1 | yes |
| encoding/toml | 36 | yes | no | 0 | 0 | 2 | yes |
| encoding/yaml | 37 | yes | no | 0 | 0 | 2 | yes |
| font/color | 63 | yes | no | 0 | 0 | 1 | yes |
| font/fontconfig | 12 | yes | yes | 0 | 0 | 1 | yes |
| font/fontset | 217 | yes | yes | 0 | 0 | 4 | yes |
| font/outlinetext | 15 | yes | yes | 0 | 0 | 2 | yes |
| font/sfnt | 52 | yes | no | 0 | 0 | 1 | yes |
| font/shape | 26 | yes | no | 0 | 0 | 2 | yes |
| font/sysfont | 7 | yes | no | 0 | 0 | 1 | yes |
| font/woff | 8 | yes | no | 0 | 0 | 1 | yes |
| hash/xxhash | 38 | yes | no | 0 | 0 | 1 | yes |
| image/anim | 16 | yes | no | 0 | 0 | 1 | yes |
| image/apng | 9 | yes | no | 0 | 0 | 1 | yes |
| image/avif | 10 | yes | no | 0 | 0 | 1 | yes |
| image/bmp | 47 | yes | yes | 0 | 0 | 0 | yes |
| image/colorspace | 43 | yes | no | 0 | 0 | 2 | yes |
| image/docscan | 11 | yes | yes | 0 | 0 | 1 | yes |
| image/exif | 23 | yes | no | 0 | 0 | 1 | yes |
| image/gfx | 172 | yes | no | 0 | 0 | 2 | yes |
| image/gfx/displaylist | 152 | yes | yes | 0 | 8 | 1 | yes |
| image/gifanim | 11 | yes | no | 0 | 0 | 1 | yes |
| image/icc | 41 | yes | no | 0 | 0 | 1 | yes |
| image/ico | 23 | yes | yes | 0 | 0 | 0 | yes |
| image/incremental | 46 | yes | yes | 0 | 0 | 0 | yes |
| image/iptc | 43 | yes | no | 0 | 0 | 1 | yes |
| image/jpegmeta | 7 | yes | no | 0 | 0 | 1 | yes |
| image/meta | 21 | yes | no | 0 | 0 | 3 | yes |
| image/qr | 21 | yes | no | 0 | 0 | 5 | yes |
| image/sixel | 2 | yes | no | 0 | 0 | 1 | yes |
| image/svg | 59 | yes | yes | 0 | 0 | 2 | yes |
| image/vectorize | 15 | yes | yes | 0 | 0 | 1 | yes |
| image/webp | 11 | yes | no | 0 | 0 | 1 | yes |
| image/xmp | 43 | yes | no | 0 | 0 | 2 | yes |
| intl/collate | 22 | yes | no | 0 | 0 | 0 | yes |
| intl/datetime | 20 | yes | no | 0 | 0 | 2 | yes |
| intl/displaynames | 8 | yes | no | 0 | 0 | 3 | yes |
| intl/duration | 14 | yes | no | 0 | 0 | 5 | yes |
| intl/list | 7 | yes | no | 0 | 0 | 0 | yes |
| intl/locale | 19 | yes | no | 0 | 0 | 2 | yes |
| intl/message | 30 | yes | no | 0 | 0 | 2 | yes |
| intl/number | 34 | yes | no | 0 | 0 | 0 | yes |
| intl/plural | 20 | yes | no | 0 | 0 | 0 | yes |
| intl/reltime | 6 | yes | no | 0 | 0 | 0 | yes |
| math/geom | 207 | yes | yes | 0 | 0 | 0 | yes |
| media | 31 | yes | no | 0 | 0 | 1 | yes |
| media/matroska | 39 | yes | no | 0 | 0 | 3 | yes |
| media/mp4 | 13 | yes | no | 0 | 0 | 2 | yes |
| media/ogg | 32 | yes | no | 0 | 0 | 2 | yes |
| net/altsvc | 11 | yes | no | 0 | 0 | 1 | yes |
| net/bloburl | 15 | yes | no | 0 | 0 | 1 | yes |
| net/cookiejar | 27 | yes | no | 0 | 0 | 1 | yes |
| net/dataurl | 6 | yes | no | 0 | 0 | 1 | yes |
| net/dnsmsg | 28 | yes | no | 0 | 0 | 1 | yes |
| net/doh | 11 | yes | no | 0 | 0 | 1 | yes |
| net/dtls | 34 | yes | yes | 0 | 0 | 1 | yes |
| net/hpack | 22 | yes | no | 0 | 0 | 1 | yes |
| net/http3 | 40 | yes | no | 0 | 0 | 4 | yes |
| net/httpcache | 30 | yes | no | 0 | 0 | 2 | yes |
| net/httpencoding | 39 | yes | yes | 0 | 0 | 5 | yes |
| net/ice | 62 | yes | yes | 0 | 0 | 1 | yes |
| net/idna | 8 | yes | no | 0 | 0 | 0 | yes |
| net/mdns | 10 | yes | yes | 0 | 0 | 1 | yes |
| net/mimesniff | 28 | yes | no | 0 | 0 | 1 | yes |
| net/ntlm | 16 | yes | no | 0 | 0 | 1 | yes |
| net/psl | 4 | yes | no | 0 | 0 | 1 | yes |
| net/punycode | 4 | yes | no | 0 | 0 | 1 | yes |
| net/qpack | 5 | yes | no | 0 | 0 | 1 | yes |
| net/quic | 53 | yes | no | 0 | 0 | 2 | yes |
| net/rtcp | 85 | yes | yes | 0 | 0 | 1 | yes |
| net/rtp | 64 | yes | yes | 0 | 0 | 1 | yes |
| net/sftp | 48 | yes | no | 0 | 0 | 1 | yes |
| net/srtp | 26 | yes | yes | 0 | 0 | 1 | yes |
| net/sse | 20 | yes | no | 0 | 0 | 2 | yes |
| net/ssh | 56 | yes | no | 0 | 0 | 2 | yes |
| net/stun | 132 | yes | yes | 0 | 0 | 2 | yes |
| net/turn | 16 | yes | yes | 0 | 0 | 1 | yes |
| net/url | 64 | yes | no | 0 | 0 | 1 | yes |
| net/websocket | 44 | yes | no | 0 | 0 | 1 | yes |
| script/js | 336 | yes | yes | 0 | 0 | 3 | yes |
| script/js/ast | 215 | yes | yes | 0 | 0 | 0 | yes |
| script/js/parser | 22 | yes | yes | 0 | 0 | 1 | yes |
| storage/kv | 41 | yes | no | 0 | 0 | 1 | yes |
| storage/lru | 44 | yes | yes | 0 | 0 | 6 | yes |
| sys/assoc | 16 | yes | no | 0 | 0 | 1 | yes |
| sys/autostart | 5 | yes | no | 0 | 0 | 1 | yes |
| sys/dbus | 96 | yes | no | 0 | 0 | 3 | yes |
| sys/dirs | 43 | yes | no | 0 | 0 | 1 | yes |
| sys/ffi | 34 | yes | yes | 0 | 0 | 1 | yes |
| sys/ffi/dynlink | 1 | yes | yes | 0 | 0 | 1 | yes |
| sys/fswatch | 19 | yes | no | 0 | 0 | 1 | yes |
| sys/hotkey | 13 | yes | yes | 0 | 0 | 1 | yes |
| sys/idle | 5 | yes | yes | 0 | 0 | 1 | yes |
| sys/keyring | 22 | yes | no | 0 | 0 | 1 | yes |
| sys/memfd | 7 | yes | no | 0 | 0 | 1 | yes |
| sys/netmon | 15 | yes | yes | 0 | 0 | 1 | yes |
| sys/notify | 29 | yes | yes | 0 | 0 | 2 | yes |
| sys/objc | 42 | yes | yes | 0 | 2 | 1 | yes |
| sys/portal | 55 | yes | yes | 0 | 0 | 1 | yes |
| sys/power | 21 | yes | yes | 0 | 0 | 3 | yes |
| sys/serial | 39 | yes | yes | 0 | 0 | 3 | yes |
| sys/tray | 22 | yes | yes | 0 | 0 | 1 | yes |
| sys/win32 | 532 | yes | yes | 0 | 12 | 2 | yes |
| text/atom | 10 | yes | yes | 0 | 0 | 1 | yes |
| text/buffer | 102 | yes | no | 0 | 0 | 9 | yes |
| text/diff | 95 | yes | yes | 0 | 0 | 7 | yes |
| text/fts | 28 | yes | no | 0 | 0 | 6 | yes |
| text/fuzzy | 50 | yes | yes | 0 | 0 | 5 | yes |
| text/glob | 40 | yes | yes | 0 | 0 | 9 | yes |
| text/highlight | 41 | yes | no | 0 | 0 | 5 | yes |
| text/highlight/grammars | 12 | yes | no | 0 | 0 | 4 | yes |
| text/highlight/themes | 8 | yes | no | 0 | 0 | 1 | yes |
| text/hyphen | 21 | yes | no | 0 | 0 | 5 | yes |
| text/hyphen/patterns | 3 | yes | no | 0 | 0 | 2 | yes |
| text/ocr | 24 | yes | yes | 0 | 0 | 3 | yes |
| text/regex | 40 | yes | no | 0 | 0 | 2 | yes |
| text/semver | 77 | yes | yes | 0 | 0 | 9 | yes |
| text/spell | 22 | yes | no | 0 | 0 | 4 | yes |
| text/textenc | 30 | yes | no | 0 | 0 | 2 | yes |
| unicode/bidi | 45 | yes | no | 0 | 0 | 5 | yes |
| unicode/linebreak | 9 | yes | no | 0 | 0 | 4 | yes |
| unicode/norm | 14 | yes | no | 0 | 0 | 5 | yes |
| unicode/segment | 11 | yes | no | 0 | 0 | 5 | yes |
| unicode/width | 11 | yes | no | 0 | 0 | 3 | yes |
| video/av1 | 5 | yes | no | 0 | 0 | 1 | yes |
| web/csp | 263 | yes | yes | 0 | 0 | 0 | yes |
| web/css | 143 | yes | no | 0 | 0 | 8 | yes |
| web/css/cascade | 49 | yes | no | 0 | 0 | 6 | yes |
| web/css/media | 46 | yes | no | 0 | 0 | 2 | yes |
| web/css/property | 27 | yes | no | 0 | 0 | 4 | yes |
| web/css/selector | 67 | yes | no | 0 | 0 | 5 | yes |
| web/dom | 490 | yes | yes | 0 | 0 | 0 | yes |
| web/eventloop | 159 | yes | yes | 0 | 0 | 3 | yes |
| web/fetch | 167 | yes | yes | 0 | 0 | 0 | yes |
| web/html | 67 | yes | no | 0 | 0 | 4 | yes |
| web/layout | 403 | yes | yes | 11 | 0 | 1 | yes |
| web/origin | 71 | yes | yes | 0 | 0 | 6 | yes |
| web/sri | 15 | yes | no | 0 | 0 | 1 | yes |
| web/wpt | 121 | yes | yes | 0 | 0 | 3 | yes |
| web/wpt/server | 11 | yes | yes | 0 | 0 | 2 | yes |
