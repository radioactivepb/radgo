# RadLib (radgo)

Versions: RadLib and RadUI have radgo's version. How the old repos' versions map to it: ../MIGRATING.md.

**RadLib** is a Go library that extends the standard library in directions that favor building all sorts of applications: formats, networking, crypto, system integration, text and media. [RadUI](../radui/README.md) is a Go UI toolkit built on RadLib and shares its ideas.

**Promises**

- **Pure Go, no CGO.** `go build` is all you need. Native OS features are reached through Go-only bindings, never a C toolchain.
- **Stable APIs.** Semantic versioning, strictly kept: nothing breaks within a major version, and breaks are rare, batched and documented. The exceptions are packages and names marked Experimental, which say so in their documentation and may change in a minor release ([API.md](../API.md)).
- **Feels like the standard library.** Same naming, error handling and `io` interfaces, so it sits beside stdlib code without friction.
- **Cross-platform desktop.** Linux (Wayland; X11 is best effort), macOS and Windows, on amd64 and arm64, and on 32-bit x86 where FFI allows. [SUPPORT.md](../SUPPORT.md) says what is tested.
- **Documented and tested.** Every package has docs, most have runnable examples, and tests run in CI on Linux, macOS and Windows.
- **No dependencies.** Every package uses only the Go standard library and other RadLib packages; `go.mod` has no `require` lines. Builds stay small, auditable and reproducible.
- **MIT licensed.**

**Design: primitives, not a framework**

RadLib and RadUI aim to be the solid ground an app is built on, not the app's architecture. They cover what most applications reach for, plus plenty of nice-to-haves, but stop short of the kitchen sink: a feature gets in when it's broadly useful *and* composes with the rest. When something is a matter of taste, they give you the pieces and let you decide. Interfaces stay small so you can supply your own parts, defaults are sensible, and where it costs nothing the APIs leave room for directions they don't take yet.

```
go get git.radon.win/radon/radgo
```

The repository is private. Set `GOPRIVATE=git.radon.win` and give git
credentials for the host (for example a `~/.netrc` entry) before `go get`.

API conventions for radgo (RadLib and RadUI) are in [API.md](../API.md). Decisions made and why are in [.agent/DECISIONS.md](../.agent/DECISIONS.md).

## Requirements

The module's minimum is Go 1.24 (the `go` line in go.mod), but build and
release with Go 1.26.12 or newer: older standard libraries have known
vulnerabilities that govulncheck reports in code this module calls (crypto/x509,
net/http, encoding/xml and others).
go.mod sets `toolchain go1.26.12`, so with the default `GOTOOLCHAIN=auto` an
older Go downloads and uses 1.26.12 for builds in this repository; CI runs
the same version. That line has no effect on modules that import this one,
so apps should set `toolchain go1.26.12` (or newer) in their own go.mod.

## Rules

These hold for every package and are checked before each push.

- **No cgo.** Everything builds with `CGO_ENABLED=0`.
- **No external dependencies.** `go.mod` has no `require` lines.
- **General purpose only.** Code specific to one program lives in that
  program. [RadUI](../radui/README.md) (the UI toolkit)
  and niton (the browser engines) import this module; nothing here knows
  about them.
- **Hostile input is expected.** Parsers and decoders return errors on
  malformed input and never panic. Work and stack use are bounded where an
  input could otherwise make them explode (see [Limits](#limits)).
- **Conformance over cleverness.** Where a standard publishes a test suite,
  the package passes all of it, and the suite is in the package's tests.

## Packages

To find something by task, see the [cookbook](../docs/cookbook.md); for one
line per package, [docs/PACKAGES.md](docs/PACKAGES.md).

Packages are grouped by domain. Nothing lives at the top level.

**Experimental packages.** A package marked **Experimental** below (and
`Experimental:` in its package doc) is outside the compatibility
promise. Experimental: may change in any release; packages graduate one at
a time in a minor release (see [API.md](../API.md), "Stability and
experimental packages"). Every other package is **Stable**: inside the
compatibility promise, so from 1.0.0 it changes only in compatible ways
until the next breaking release. Each package doc says which in its
`# Status` section.

**API sketches** (designs with no working implementation) are not public
packages. They live under `internal/sketch/`, at the path they will take
when built (`internal/sketch/web/dom` becomes `web/dom`), with their
DESIGN.md files: `container/btree`,
`encoding/jsonpatch`, `encoding/jsonpointer`,
`font/fontset`, `image/gfx/displaylist`,
`image/incremental`, `net/httpencoding`,
`script/js`, `script/js/parser`, `web/csp`, `web/dom`,
`web/eventloop`, `web/layout`, `web/wpt` (with `web/wpt/server` and `web/wpt/cmd/wptimport`).
Since 0.7 `script/js/ast` (the JavaScript syntax tree), `web/fetch` and
`web/origin` are there too: they have working code, but no parser or loader
uses it yet.

### compress

| Package | What it does |
|---|---|
The standard library already has DEFLATE, zlib, gzip, LZW, bzip2 decoding,
ZIP (with ZIP64) and tar; use those. These packages cover what it lacks.

| Package | What it does |
|---|---|
| `compress/brotli` | Brotli (RFC 7932), both ways. Encoder qualities 1-11: context modelling and the static dictionary from 5, a zopfli-style optimal parse with block splitting and clustered context maps at 10-11. `Flush` for streaming responses. |
| `compress/zstd` | Zstandard (RFC 8878), both ways. Encoder levels 1-22 (libzstd's fast to btopt strategies, price-based optimal parse from 16), dictionaries (formatted and raw, `BuildDict` trains one from samples), dictionary-compressed HTTP (`dcz`, RFC 9842) helpers, a decoder window limit (`ReaderOptions.MaxWindow`, inclusive; `HTTPMaxWindow` for RFC 9659's 8 MiB), and the seekable format (`NewSeekableWriter`, `NewSeekableReader`). |
| `compress/lz4` | LZ4 block and frame formats, both ways. Fast and LZ4HC-style (levels 2-12) encoders; frames with linked or independent blocks, checksums, skippable and legacy frames. |
| `compress/snappy` | Snappy block format (Parquet, LevelDB) and the `sNaPpY` framing format, both ways. |
| `compress/lzma` | LZMA and LZMA2, both ways: raw streams (7z, ZIP), the legacy `.lzma` file format and LZMA2 chunk streams. Price-based optimal parsing at levels 4-9, like xz's normal mode: level 6 is within 0.2% of xz -6's size. |
| `compress/xz` | The `.xz` format, both ways: CRC32/CRC64/SHA-256 checks, multiple blocks and streams, BCJ and Delta filters. `NewSeekableReader` gives random access through the index (fast for multi-block files from `xz -T`, `--block-size` or `WriterOptions.BlockSize`). |
| `compress/ppmd` | PPMd variant H with 7-Zip's range coder (7z method 030401) and variant I rev. 1 with the carry-less range coder (ZIP method 98, restart and cut-off restore), both ways. Byte-identical to 7-Zip's output. |
| `compress/bzip2` | bzip2 encoder (decode with the standard library's `compress/bzip2`). SA-IS block sorting, parallel blocks, same size as `bzip2 -9`. |
| `compress/bsdiff` | Binary patches in bsdiff 4's BSDIFF40 format, both ways (`Diff`, `Patch`); interchangeable with bsdiff(1)/bspatch(1). |
| `compress/bcj` | The branch converters of xz and 7z (x86, ARM, ARM-Thumb, ARM64, RISC-V, PowerPC, SPARC, IA-64) and the Delta filter. |
| `compress/deflate64` | Deflate64 decoder (ZIP method 9, written by 7-Zip and Windows for big files). |

### archive

| Package | What it does |
|---|---|
| `archive/zipx` | Extends the standard library's `archive/zip`: Deflate64, bzip2, LZMA, Zstandard, xz and PPMd entries; ZipCrypto and WinZip AES decryption; bzip2/LZMA/Zstandard/xz/PPMd compressors and AES-256 encrypted entries for writing. |
| `archive/sevenzip` | 7z, both ways. Reader: solid archives, encrypted files and headers (7zAES), LZMA, LZMA2, PPMd, Deflate, Deflate64, BZip2, Copy, BCJ, BCJ2, ARM, ARM-Thumb, ARM64, RISC-V, PowerPC, SPARC, IA-64 and Delta. Writer: solid, block-solid or non-solid archives with LZMA2, LZMA, PPMd, BZip2, Deflate or Copy, a branch-converter (BCJ, ARM64, RISC-V and the rest) or Delta filter, AES-256 for contents and names, Unix modes, symlinks and mtimes; `AddFS` adds a directory tree. |
| `archive/squashfs` | Writes SquashFS 4.0 images (zstd or zlib, symlinks, any `fs.FS` or a directory, reproducible with a fixed time), checked with unsquashfs. AppImages are built on it. |
| `archive/extract` | Safe extraction of ZIP, 7z, tar, and tar or single files under gzip, bzip2, xz, Zstandard or LZ4, detected from the content. Path and symlink checks through `os.Root`, size and file-count limits. |

### hash

| Package | What it does |
|---|---|
| `hash/xxhash` | XXH32, XXH64, XXH3 (64-bit) and XXH128, one-shot and as streaming `hash.Hash` digests. XXH3 runs at about 8 GB/s. |

### crypto

| Package | What it does |
|---|---|
| `crypto/argon2` | Argon2id, Argon2i and Argon2d (RFC 9106): `IDKey` and `Key` as in `x/crypto/argon2`, and PHC-string password hashes (`Hash`, `Verify`, `NeedsRehash`) interchangeable with libargon2, libsodium and PHP. `Verify` bounds the memory, passes and lanes a stored hash may ask for. |
| `crypto/bcrypt` | bcrypt password hashes as in `x/crypto/bcrypt`: writes `$2b$`, reads `$2a$`/`$2b$`/`$2y$`; passwords over 72 bytes are an error, not cut; a stored hash's cost is capped at 16 unless raised. |
| `crypto/blake2b` | BLAKE2b (RFC 7693), keyed or not, digest sizes 1 to 64, as `hash.Hash`; matches libsodium and `hashlib.blake2b`. |
| `crypto/cose` | COSE (RFC 9052/9053): COSE_Key public keys (EC2, OKP, RSA) and COSE_Sign1 signing and verification with ES256/384/512, EdDSA, PS256/384/512 and RS256/384/512; raw or DER ECDSA signatures. |
| `crypto/chacha20poly1305` | ChaCha20 and the ChaCha20-Poly1305 AEAD (RFC 8439) as a `cipher.AEAD`, plus raw `XORKeyStream` and `Poly1305` for protocols such as SSH that use them separately. |
| `crypto/minisign` | minisign signatures and keys (Ed25519): prehashed and legacy signatures with trusted comments, streaming verify, secret keys plain or password-encrypted. Interchangeable with the `minisign` CLI. |
| `crypto/md4` | MD4 (RFC 1320). Broken; here only because NTLM needs it. |
| `crypto/ocsp` | Parses and verifies OCSP responses (RFC 6960), such as stapled ones. |
| `crypto/pkcs8` | Decrypts password-protected private keys: PKCS#8 PBES2 (PBKDF2 with AES-CBC or 3DES-CBC) and legacy OpenSSL PEM encryption. scrypt and PBES1 are rejected with a clear error. |
| `crypto/scrypt` | scrypt (RFC 7914), same output as `x/crypto/scrypt`, OpenSSL and libsodium. |
| `crypto/pkcs12` | Reads `.p12`/`.pfx` files: key, certificate and CA chain, in both the OpenSSL 3 layout and the legacy 3DES/RC2 one. |
| `crypto/age` | The age v1 file encryption format, as the `age` and `rage` tools read and write it: X25519 recipients or a passphrase, binary or armored, streamed in constant memory. |

### auth

Sign-in and token handling for apps and services. TLS, HTTP and the key
types come from the standard library; these packages add the protocols.

| Package | What it does |
|---|---|
| `auth/homekit` | **Experimental.** The controller's side of pairing with HomeKit accessories and AirPlay 2 receivers: Pair-Setup with a PIN, AirPlay's transient pairing, Pair-Verify, and the encrypted connection after them, over whatever transport the caller has. |
| `auth/jose` | JSON Web Keys and Key Sets (thumbprints, x5c checks), JSON Web Signature (compact, JSON, detached, unencoded payloads) and JSON Web Encryption (RSA-OAEP, AES key wrap, AES-GCM key wrap, ECDH-ES on P-256/384/521 and X25519, PBES2, dir; AES-CBC-HMAC and AES-GCM content, DEFLATE). Verifiers must name the accepted algorithms; keys only work with algorithms of their type. |
| `auth/jwt` | JSON Web Tokens (RFC 7519) with the RFC 8725 practices: struct claims with an embedded `jwt.Claims`, a `Parser` that checks issuer, audience, subject, `typ`, expiry, not-before and age with a leeway, and nested signed-then-encrypted tokens. |
| `auth/oauth2` | OAuth 2.0 client: authorization code with PKCE, refresh (thread-safe, with rotation callback), client credentials, the device grant for TVs and CLIs, a loopback redirect listener and one-call `AuthorizeLoopback` for desktop apps, revocation, introspection, server metadata. `Client` returns an `*http.Client` that adds and refreshes tokens. |
| `auth/oidc` | OpenID Connect relying party: discovery, a JWKS cache that follows key rotation (and rate-limits refetches), ID token checks (nonce, at_hash/c_hash, azp, max_age), UserInfo and logout URLs. |
| `auth/sasl` | Client side of the SASL mechanisms (RFC 4422) mail and chat servers offer: PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and OAUTHBEARER, as a `Client` (Start/Next) the protocol code drives, plus `Choose` to pick one from the server's list. Contributed from gurl. |
| `auth/webauthn` | WebAuthn Level 3 relying party for passkeys and security keys: options and responses in the browser's JSON form, attestation formats none, packed, fido-u2f, apple, android-key and tpm, optional attestation roots, sign-count clone detection, backup flags. |

### net

HTTP/1.1, HTTP/2 and TLS come from the standard library (`net/http`,
`crypto/tls`); the packages here add what it lacks and plug into it.

| Package | What it does |
|---|---|
| `net/url` | The WHATWG URL Standard: the parser, serializer and setters browsers use, and `application/x-www-form-urlencoded`. Not the same as the standard library's RFC 3986 `net/url`. |
| `net/idna` | UTS #46 internationalized domain names, with `Lookup` and `WHATWG` profiles. |
| `net/punycode` | Punycode (RFC 3492). |
| `net/psl` | Public Suffix List: public suffix and registrable domain (eTLD+1). The list is embedded. |
| `net/mimesniff` | The WHATWG MIME Sniffing Standard: MIME type parsing and content sniffing. |
| `net/dnsmsg` | Builds DNS queries (with EDNS padding) and parses answers, including HTTPS/SVCB and TXT records and the SOA used for negative caching. |
| `net/doh` | DNS-over-HTTPS resolver (RFC 8484) with a TTL cache, A/AAAA and HTTPS-record lookups (ALPN, port, address hints, ECH keys), and a `*net.Resolver` adapter so `net/http` resolves over HTTPS. |
| `net/hpack` | HPACK header compression for HTTP/2 (RFC 7541), and the integer and Huffman primitives QPACK shares. |
| `net/qpack` | QPACK field sections for HTTP/3 (RFC 9204), static table only. |
| `net/quic` | QUIC version 1 client (RFC 9000, 9001, 9002) on the standard library's `crypto/tls` QUIC support. |
| `net/http3` | HTTP/3 client (RFC 9114) over `net/quic`. Header order is preserved both ways. `Transport` is an `http.RoundTripper`, and `AltSvcTransport` upgrades origins to HTTP/3 when they advertise it and falls back when UDP is blocked. |
| `net/airplay` | **Experimental.** Plays sound on AirPlay 2 speakers, one or several in step: finds them, pairs, and sends 44.1 kHz stereo as a realtime or a buffered stream, with PTP or NTP timing, pause, jump and a volume for each. Sending only. |
| `net/dlna` | **Experimental.** Finds UPnP and DLNA media servers and renderers on the local network, browses and searches a server (titles, covers, lengths, subtitles, addresses that `media/player/remote` plays), and plays on a TV: load, play, pause, seek, volume. Answers are bounded and addresses stay on the device that gave them. IPv4; no events. |
| `net/altsvc` | Alt-Svc (RFC 7838) parsing and a per-origin cache with browser-style backoff for broken alternatives. |
| `net/lsp` | **Experimental.** Language Server Protocol 3.17 client for code editors: starts and stops a server (gopls, clangd) in its own process group, keeps open documents in sync from `text/buffer` edits with UTF-16 positions, and asks for diagnostics, completion, hover, signature help, definitions, references, rename, formatting, code actions and semantic tokens, and for symbols, inlay hints, folding ranges, code lenses, pulled diagnostics and completion snippets. `ServerConfig` finds and starts a server from a table the program supplies. Over `net/jsonrpc`. |
| `net/websocket` | WebSocket client and server (RFC 6455) with permessage-deflate (RFC 7692). `Dialer` handshakes over any `net/http` transport; `Upgrader` upgrades requests in any `net/http` handler (origin check, subprotocol choice, compression with or without context takeover). |
| `net/socks` | SOCKS4, SOCKS4a, SOCKS5 and SOCKS5h client dialer (RFC 1928, username/password RFC 1929) from a `socks5h://user:pass@host:port` style proxy URL; `Dialer.DialContext` plugs into `net/http.Transport` and other dialers. A SOCKS5 `Server` (no authentication) for dynamic forwards. CONNECT only. Contributed from gurl. |
| `net/sse` | Server-Sent Events: the `text/event-stream` parser exactly as the HTML Standard specifies, an EventSource-style `Client` that reconnects with `Last-Event-ID` and the server's retry delay, and a `Writer` for handlers. |
| `net/cookiejar` | RFC 6265bis cookie jar: SameSite, `__Secure-`/`__Host-` prefixes, partitioned cookies (CHIPS), eviction limits, save and load. Implements `http.CookieJar`. |
| `net/httpcache` | Private HTTP cache (RFC 9111) as an `http.RoundTripper`: validation, Vary, stale-while-revalidate and stale-if-error, Fetch cache modes, optional partitioning by top-level site (`WithPartition`, as browsers key their caches), memory and disk stores. Its package doc has the HTTP client recipe for applications (with `net/cookiejar`). |
| `net/dataurl` | The Fetch Standard's `data:` URL processor and forgiving-base64. |
| `net/bloburl` | A blob URL store (File API): mint, resolve and revoke `blob:` URLs. |
| `net/ssh` | SSH-2 client with the algorithms current OpenSSH servers use, `known_hosts`, the agent, and every common private key format; local and remote port forwarding, jump hosts and `~/.ssh/config`. |
| `net/sftp` | SFTP version 3 client over any byte stream, such as an SSH `sftp` subsystem channel. |
| `net/ftp` | FTP and FTPS client (RFC 959, 4217 explicit and implicit TLS, 2428 EPSV/EPRT, 3659 SIZE/MDTM/REST): `Dial` logs in, `Conn` retrieves (with resume), stores, appends, lists, renames, deletes and makes directories, passive or active, through any dialer (such as `net/socks`). Contributed from gurl. |
| `net/mailmsg` | Builds mail messages (RFC 5322, MIME): text, HTML or both, inline images (`cid:`), attachments, RFC 2047 names and subjects, RFC 2231 file names, IDNA domains, folded 7-bit-safe output; `Envelope` gives the SMTP envelope with Bcc. Writes only (read with `net/mail`). |
| `net/mailsubmit` | **Experimental.** SMTP submission client (RFC 6409) on ports 587 (required STARTTLS) and 465 (implicit TLS): AUTH through `auth/sasl` (PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and OAUTHBEARER with an `auth/oauth2` token source), PIPELINING, SIZE, 8BITMIME, SMTPUTF8, enhanced status codes; all-or-nothing sends, bounded replies, logging hooks with secrets masked, any dialer. |
| `net/webdav` | WebDAV client (RFC 4918 class 1 and 2): `Stat`, `List`, `PropFind`, `PropPatch`, `Mkdir`, `Get` and range reads, `Put` with ETag preconditions, `Copy`, `Move`, `Delete`, `Report`, `Sync` (RFC 6578), locks, quota, `DiscoverService` (RFC 6764; **experimental**) and a read-only `fs.FS` view with Range reads, following redirects itself and sending Basic credentials only to the endpoint's origin and https hosts under its registrable domain. Responses are bounded by size, count and depth limits. |
| `net/webdav/caldav` | **Experimental.** CalDAV client (RFC 4791) on `net/webdav` and `encoding/ics`: home set and calendar discovery, `MKCALENDAR`, get, put (checked as one calendar object resource) and delete, `calendar-query` with the full filter grammar, `calendar-multiget` in batches, and `Sync` through sync-collection. |
| `net/webdav/carddav` | **Experimental.** CardDAV client (RFC 6352) on `net/webdav` and `encoding/vcard`: home set and address book discovery, extended `MKCOL`, get, put (UID required) and delete, `addressbook-query` with any/all tests, match types and limits, `addressbook-multiget` in batches, and `Sync` through sync-collection. |
| `net/ntlm` | NTLM authentication messages (NTLMv2, and NTLMv1 where the server asks for it). |
| `net/netrc` | Finds login credentials in `.netrc` files (`$NETRC`, `~/.netrc`, `~/_netrc`) read as curl reads them: the first machine or default entry that applies and gives a login or password; quoted tokens; macro definitions skipped. Contributed from gurl. |
| `net/jsonrpc` | JSON-RPC 2.0 over a byte stream with `Content-Length` framing, as language servers speak it: calls, notifications, requests from the other side, cancellation and message size limits. |
| `net/retry` | Exponential backoff with full jitter (`Do`, `Backoff`), Retry-After and transient HTTP status handling (`ResponseError`), and a token-bucket `Limiter` with `io.Reader`/`io.Writer` wrappers for bandwidth caps. |
| `net/download` | Downloads a URL into a file over `net/http`: resumes an interrupted download, verifies it (Subresource Integrity or any hash), publishes only the whole file, retries, limits bandwidth and reports progress. `NewReader` reads a remote file at any offset with Range requests, a block cache and optional read-ahead, so `media/demux` and `archive/zip` work on a URL. |
| `net/sysproxy` | **Experimental.** Picks the HTTP proxy from the desktop's own settings (the XDG portal, KDE, GNOME, Windows, macOS), for `http.Transport.Proxy`. |

### net: WebRTC building blocks (experimental)

These were parked before the stack was finished: there is no SCTP or
peer connection yet, so they are **experimental** and their APIs may
change.

| Package | What it does | Checked against |
|---|---|---|
| `net/stun` | STUN messages and client (RFC 8489). | RFC 5769 vectors |
| `net/turn` | TURN client (RFC 8656). | A Pion TURN server |
| `net/ice` | ICE agent (RFC 8445). | A Pion ICE agent |
| `net/dtls` | DTLS 1.2 for WebRTC. | Pion DTLS and OpenSSL; close review |
| `net/srtp` | SRTP and SRTCP (RFC 3711, AEAD modes). | RFC 3711 vectors, Pion SRTP; close review |
| `net/rtcp` | RTCP packets, NACK/RTX helpers, TWCC feedback, bandwidth estimation. | Pion RTCP |
| `net/rtp` | RTP packets, payload formats, sample builder, jitter buffer. | Not yet checked against another implementation |
| `net/mdns` | Multicast DNS and DNS-SD: a responder, `Resolve`, and service register, browse and resolve. | Finds AirPlay speakers in RadMusic |

### web

Parsers and helpers for the web platform's own formats, for browsers,
crawlers, sanitizers and tools that read web pages.

| Package | What it does |
|---|---|
| `web/html` | The WHATWG HTML parser: encoding sniffing (BOM, `<meta>` prescan, re-parse on a late `<meta>`), the tokenizer, tree construction with every insertion mode, SVG/MathML foreign content, templates, fragment parsing (innerHTML), and serialization. Tracks the late-2026 living standard, including processing instructions and the new `<select>` content model. |
| `web/css` | The CSS Syntax 3 tokenizer and parser (December 2026 Editor's Draft, with CSS Nesting: mixed declarations and nested rules, nested-declarations rules), stylesheet byte decoding (BOM, protocol label, `@charset`), An+B, and a serializer whose output always parses back. Generic rules and declarations over component values; selectors and the cascade build on it. Values: math functions (calc(), min/max/clamp, round/mod/rem, trigonometry, exponentials) with typed arithmetic; CSS Color 4/5 colors in every space with `none`, color-mix(), relative colors, light-dark(), system colors, conversions and CSS gamut mapping. |
| `web/css/selector` | Selectors Level 4 with CSS Nesting and Namespaces: parse to a plain AST (CSSOM serialization), match against any tree through a small `Element` interface, specificity for the cascade. `:is()`, `:where()`, `:not()`, `:has()`, `:nth-child(An+B of S)`, `:lang()`, `:dir()`, `&`, attribute flags. `QueryAll`/`Query` for web/html documents, with the HTML rules for case, quirks mode and form state (`:checked`, `:disabled`, `:placeholder-shown`, ...); a `Context` hook supplies `:hover`, `:focus` and custom pseudo-classes. |
| `web/css/media` | Media Queries 4/5: parse (invalid queries become `not all`, as in browsers), serialize like CSSOM `mediaText`, and evaluate against an `Env` (viewport, device, user preferences such as `prefers-color-scheme`) with range syntax, calc() and relative units, and three-valued logic. `Env.Custom` answers features of your own. |
| `web/css/property` | The CSS property table (about 770 properties: grammar, initial value, inheritance, shorthand longhands) generated from W3C webref, and a matcher for CSS value definition syntax that validates declarations (`Registry.Valid`) and expands shorthands into longhands (`Registry.Expand`). Registries layer, so applications can add properties and value types of their own. |
| `web/css/cascade` | The CSS cascade: applies style sheets to any `selector.Element` tree. Origins and `!important`, cascade layers, specificity, inline styles and presentational hints, `initial`/`inherit`/`unset`/`revert`/`revert-layer` and `all`, inheritance, custom properties with `var()` (cycles, fallbacks, `@property` and `RegisterProperty`), shorthand expansion, logical properties by writing mode, `@media`/`@supports`/`@import`/`@namespace`, nesting and pseudo-elements. A `ComputeFunc` hook turns specified values into computed ones; `Style.Declarations` says where each value came from. `UserAgentSheets` gives the HTML Standard's default styles (generated from its Rendering section); `DocumentSheets` and `StyleDocument` handle HTML documents. |
| `web/sri` | Subresource Integrity: parse `integrity` metadata, check bytes (or a stream, with `Verifier`) against the strongest algorithm listed, and compute values with `Sum`. Accepts base64 and base64url digests with or without padding, as Chrome does. |
| `web/html/sanitize` | Reduces untrusted HTML to an allow-list of elements, attributes, URL schemes and CSS properties, on the `web/html` parser. |
| `web/pagemeta` | Reads the metadata of a web page for link previews, bookmarks and feed readers: title, description, Open Graph and Twitter Card images, oEmbed links, icons and feeds. |

### intl

ECMA-402 (`Intl`) formatting over CLDR 48.2 data, the version ICU 78 ships,
so output matches what browsers and Node print. All 766 CLDR "full" locales
are embedded (about 3 MB compressed across the packages).

| Package | What it does |
|---|---|
| `intl/locale` | BCP 47 / Unicode locale identifiers: parse, canonicalize (aliases, likely subtags, `-u-` keywords), maximize and minimize, parent chains, ECMA-402 lookup matching against available locales, week conventions (first day, weekend, minimal days; `WeekInfo`, as `Intl.Locale` getWeekInfo), text direction (`IsRightToLeft`), and the user's locale from LANG and LC_* (`FromEnv`, `FromPOSIX`). |
| `intl/plural` | CLDR plural rules: cardinal and ordinal categories, and plural ranges. |
| `intl/number` | `Intl.NumberFormat`: decimal, percent, currency, unit, scientific, engineering and compact notation, every rounding and sign mode, numbering systems, `formatToParts`, `formatRange` and `formatRangeToParts` (ICU's collapsing and approximately rules, with V8's part sources), and exact formatting of big integers and decimal strings. |
| `intl/list` | `Intl.ListFormat`: conjunction, disjunction and unit lists in every width. |
| `intl/displaynames` | `Intl.DisplayNames`: language names with dialect handling ("Canadian French", "Chinese (Traditional, Hong Kong SAR China)"), regions, scripts, currencies, calendars and date-time fields, in long, short and narrow styles, with `fallback: none` and ICU's deprecated-code replacement. |
| `intl/duration` | `Intl.DurationFormat`: durations as "1 hr, 2 min and 3 sec" or digital "1:02:03.456" in long, short, narrow and digital styles, per-unit style and display options, fractional digits, built on `intl/number` and `intl/list`. |
| `intl/reltime` | `Intl.RelativeTimeFormat`: "in 3 days", "yesterday", with `numeric: auto`. |
| `intl/datetime` | `Intl.DateTimeFormat` for the Gregorian calendar: components and date/time styles, ICU's skeleton matcher, hour cycles, day periods, every time zone name style, `-u-hc`, `-u-nu`, `-u-rg`, `formatToParts`, and `formatRange`/`formatRangeToParts` (a port of ICU's DateIntervalFormat with V8's part sources). Zone rules come from Go's tz database. |
| `intl/collate` | `Intl.Collator`: a port of ICU 78.3 collation (root table, rule parser, tailoring builder, CLDR locale tailorings and `-u-co` types such as `phonebk`, `pinyin`, `stroke`, `trad`), with every option (`usage`, `sensitivity`, `ignorePunctuation`, `numeric`, `caseFirst`, `collation`) and V8's `resolvedOptions`. `NewRules` builds a collator from ICU tailoring rule syntax. |
| `intl/message` | ICU MessageFormat (v1, apostrophe mode DOUBLE_OPTIONAL): `{arg}`, number, date and time arguments (styles, `::` skeletons for numbers and dates, simple DecimalFormat patterns), plural with offset and `=N`, selectordinal, select, nested messages, `#`. `Formatter` per locale over `intl/plural`, `intl/number` and `intl/datetime`; `Catalog` and `Printer` for translated messages with locale fallback, JSON loading (embed.FS friendly) and a list of untranslated keys. Not supported: choice, spellout, ordinal, duration, MessageFormat 2. |
| `intl/po` | GNU gettext PO and MO files, read and written as gettext's tools do, and loaded into `intl/message` catalogs. |

### doc

Document formats. Each package reads files from untrusted sources without
panicking and is checked against the reference implementation named in
[Testing](#testing).

| Package | What it does |
|---|---|
| `doc/pdf` | PDF reader: objects, cross-reference tables and streams, object streams, incremental updates, repair of broken files, the standard security handler (RC4, AES-128, AES-256; user and owner passwords), stream filters, the page tree, annotation appearances and fonts (standard, built-in and custom encodings, the Adobe Glyph List, ToUnicode and embedded CMaps, CJK CMaps). `Page.Chars` gives positioned characters; `Page.Text` gives reading-order text with columns, paragraphs, right-to-left lines, ligatures and hyphenated words handled. `Reader.DecodeImage` turns an embedded image into an `image.Image`, with its colour space, Decode array and masks, also from JPEG, JPEG 2000 and JBIG2 data. PDF writer: pages drawn on a top-left canvas (paths, colours with alpha, transforms, clipping), standard fonts and embedded TrueType/OpenType subsets with ToUnicode (searchable, copyable text; shaped glyphs from `font/shape`), images (lossless with alpha, or JPEG as is), links, outlines and metadata. |
| `doc/markdown` | CommonMark 0.31.2 and GitHub Flavored Markdown (tables, strikethrough, extended autolinks, task lists, footnotes, tag filter) to a syntax tree and HTML. Every node carries its source byte range and line, so editors and previews can map between text and output; the tree can be walked, edited and rendered by your own renderer. Options for smart punctuation, hard breaks and a safe mode for untrusted input. |
| `doc/xlsx` | Excel workbooks. Reader: sheets, shared and inline strings, numbers, booleans, errors, formulas (shared formulas expanded with moved references), merged cells, the 1904 date system; rows streamed or read whole; `Cell.String` shows values as Excel does through their number formats (`FormatNumber`: placeholders, separators, percentages, fractions, scientific, sections and conditions, dates, times, elapsed times). Writer: sheets of Go values (text, numbers, bools, times, formulas, links) with styles (fonts, colours, fills, borders, alignment, number formats), merged cells, frozen panes, filters and column widths, conditional formats (icon sets included), data validation, pictures (over cells and, for Excel 365, in them), notes and threaded comments. |
| `doc/docx` | Word documents. Reader: paragraphs and tables with formatting resolved through styles, headings, lists (level, kind, start number), hyperlinks and HYPERLINK fields, images, merged cells, footnotes and endnotes, drop caps, symbol fonts, tracked changes, document properties. Writer: headings with bookmarks, lists, character formatting, links, images, tables, notes, comments with replies, text boxes, headers and footers, columns, page borders, page breaks, page size. `Document.Text`, `Document.Markdown` and `FromMarkdown` convert to and from text and Markdown. |
| `doc/epub` | E-books, EPUB 2 and 3. Reader: metadata (title, authors with roles, language, identifier, dates, subjects, cover), manifest, spine with reading direction, table of contents from the navigation document or NCX, text extraction from XHTML chapters, obfuscated fonts. Writer: EPUB 3 with an NCX for EPUB 2 readers, chapters from XHTML or Markdown, nested table of contents, cover, images and other files. |
| `doc/odf` | OpenDocument text and spreadsheets (.odt, .ods, templates, flat .fodt/.fods). Text documents are read into `doc/docx`'s model (headings, formatting through styles, nested and numbered lists, links, tables with merged cells, images, footnotes and endnotes, sections, headers, footers and comments, properties), so they convert to text, Markdown or DOCX. Spreadsheets give each cell's displayed text, typed value (numbers, dates, durations, booleans, currency) and formula, merged ranges, hidden sheets and the cells' looks, with a cell budget against repeat-count bombs. |
| `doc/rtf` | Rich Text Format reader into `doc/docx`'s model (so RTF converts to text, Markdown or DOCX): character formatting, headings from styles and outline levels, Word 97+ and Word 95/WordPad lists, tables with merged cells, hyperlinks, PNG/JPEG/EMF/WMF pictures, footnotes and endnotes, document info, and text in every Windows, DOS and East Asian code page RTF uses plus `\u` escapes. Tracked deletions and hidden text are left out. |

### encoding

Data formats the standard library's `encoding/` lacks, with the same
`Marshal`/`Unmarshal` shape and struct tags as `encoding/json`.

| Package | What it does |
|---|---|
| `encoding/yaml` | YAML 1.2: a port of libyaml's scanner and parser with 1.2's rules, `Node` trees with anchors, aliases, tags and positions, `Unmarshal` into structs and maps (merge keys, multi-document streams, UTF-16/32 input), `Marshal` in block style. Bounded against deep nesting, alias bombs and recursive aliases. |
| `doc/pdf` | Page counts agree with MuPDF and PDFium on all 858 files of pdf.js's test corpus where those two agree (`TestCorpusPages`, `PDF_CORPUS`/`PDF_CORPUS_REF`). Text compared word by word with poppler's `pdftotext` on 77 real files (LibreOffice, pdfTeX, Google Docs, ReportLab, pdfkit): bag-of-words agreement 0.89, most differences being pdftotext's own reading-order choices. Encryption fixtures for every revision made with pikepdf (qpdf). Images compared with poppler: 92 made cases (`testdata/images`) against `pdftoppm`, and about 1,450 images of pdf.js's test corpus against `pdfimages`; the differences left are ICC profiles, chroma upsampling and the conversion of CMYK. Fuzzed: whole files, content streams, CMaps, images. Writer output read back by this reader and checked with poppler (`pdftotext`, `pdffonts`: embedded subsets with ToUnicode, `pdftoppm`), MuPDF, PDFium and pikepdf, with no warnings; image pixels round-trip exactly; fuzzed text drawing. |
| `doc/markdown` | All 655 CommonMark 0.31.2 spec examples; the GFM spec (661 of 672: task-list HTML follows cmark-gfm, and a few nested-emphasis examples predate CommonMark 0.31's rules); cmark-gfm's extensions and regression tests. Differential run of 250,000 random inputs against commonmark.js 0.31.2: the only differences are commonmark.js quirks (it trims U+00A0, rejects tabs around link destinations, adds a newline after HTML blocks). cmark's pathological inputs each parse in under 0.4 s. Fuzzed with source-range and tree-link checks. |
| `doc/xlsx` | Formatted cells compared with LibreOffice 24.2's CSV export "as shown": a grid of 41 number formats over 21 values, and all 4,299 value cells of 14 Apache POI test workbooks (`TestCorpusLibreOffice`, `XLSX_CORPUS`), agreeing on all but Chinese-numeral formats, with the documented Excel/LibreOffice differences (Excel's 1900 leap day, hashes for out-of-range dates, rounded seconds). Written workbooks read back here, load in openpyxl, and open in LibreOffice with formulas calculated. Fuzzed: whole files and format codes. |
| `doc/docx` | Reader compared with pandoc 3.1 on 50 documents (pandoc's test suite and Apache POI's): every word agrees except image alt texts, which pandoc leaves out (`TestCorpusPandoc`, `DOCX_CORPUS`); Markdown goldens for four POI files match pandoc's lists, numbering restarts and notes. Written files read back here and load in python-docx, pandoc and LibreOffice (rendered to PDF and looked at). Markdown → DOCX → Markdown is stable. Fuzzed: whole files and Markdown input. |
| `doc/epub` | Text compared with pandoc 3.1's on 16 IDPF EPUB 3 samples and pandoc-made EPUB 2/3 books: all of pandoc's words in 15 of the 18; the other three differ where pandoc keeps ruby readings, renders MathML as TeX or turns note references into footnotes. Written books read back here, in pandoc and in EbookLib, and every XML part passes xmllint. Fuzzed. |
| `doc/odf` | Text agrees with `pandoc -f odt` on every word of 50 documents (the doc/docx corpus converted by LibreOffice 24.2; our reader also keeps tables of contents, which pandoc drops). Cells agree with LibreOffice's CSV export on all 58,038 cells of 13 spreadsheets (Apache POI files converted to ODS). A Markdown → DOCX → ODT/FODT round trip gives the same Markdown back. Fuzzed, plus repeat-count bomb tests. |
| `doc/rtf` | Words compared with LibreOffice 24.2's text export: 10,029 of 10,137 on 50 RTF files (the doc/docx corpus converted by LibreOffice) and 1,579 of 1,582 on 21 Word-made Apache Tika test files. The rest are list labels and note numbers LibreOffice prints, deleted tracked changes it shows, soft hyphens, and nested-table text it drops. pandoc 3.1 agrees less (it mis-decodes code pages and drops field results). Markdown goldens, fuzzed, deep-nesting and many-run tests. |
| `encoding/cbor` | CBOR (RFC 8949): deterministic encoding, `cbor` struct tags with `keyasint` and `toarray`, tags, bignums, times, `RawMessage`, indefinite-length input, a streaming `Decoder` and diagnostic notation. Strict by default: duplicate keys, invalid UTF-8 and deep nesting are rejected. |
| `encoding/msgpack` | MessagePack: `Marshal`/`Unmarshal` with `msgpack` struct tags (falling back to `json`; `omitempty`, `omitzero`, `keyasint`, `toarray`), the timestamp extension as `time.Time`, application extension types, `RawMessage`, old-spec raw strings, and a streaming `Encoder`/`Decoder`. Deterministic output; strict, bounded decoding (depth, lengths, allocation budget, duplicate keys, UTF-8). |
| `encoding/jsonc` | JSON with comments and trailing commas (VS Code's `settings.json`, `tsconfig.json`): `Standardize` blanks them out keeping every byte offset, so errors point into the original text; `Unmarshal`, `Valid` and a streaming `Decoder` on top of encoding/json, with depth, size and duplicate-key checks. |
| `encoding/toml` | TOML 1.1 and 1.0: `Parse` to maps, `Unmarshal` into structs (`toml` tags, embedded structs, `TextUnmarshaler`, `time.Duration`), `Marshal` back. Local dates and times have their own types. |
| `encoding/ini` | INI files with Python `configparser` semantics: `[sections]`, `key = value` or `key: value`, continuation lines by indentation, comments, optional inline comments, quoted values, strict mode, bare keys. `Parse` to a `File` that keeps order and line numbers, `Unmarshal` into structs and maps (`ini` tags, repeated keys into slices), `Marshal` back. |
| `encoding/sqlite` | Read-only SQLite file reader, no SQLite: database header, table and index B-trees, overflow pages, records, the schema (columns, rowid aliases, WITHOUT ROWID, STRICT, generated columns, ADD COLUMN defaults), UTF-8 and UTF-16 text, and write-ahead logs. `Table.Scan`, `Table.Rows`, `Table.Get(rowid)` and `Index.Scan`; about 2 million rows a second. Not a SQL engine. |
| `encoding/plist` | Apple property lists, XML and binary (bplist00): `Marshal`/`Unmarshal` with `plist` struct tags, every value type including dates, data and NSKeyedArchiver UIDs. Bounded against reference cycles, deep nesting and object-count blow-ups. |
| `encoding/desktopentry` | freedesktop.org desktop entry files (.desktop, mimeapps.list): lossless editing that keeps comments and order, localised keys with the specification's locale matching, list values, the typed `Entry` view with actions, and the Exec key's quoting (`SplitExec`, `QuoteExec`, `QuoteArgs` for literal arguments) and field codes (`Expand`). |
| `encoding/urilist` | text/uri-list (RFC 2483) for drag and drop and the clipboard, file URIs to and from local paths (RFC 8089, with Windows drive and UNC paths), and the file manager clipboard formats for cut and copy (`x-special/gnome-copied-files`, `application/x-kde-cutselection`) through `Files` and `ParseClipboard`. URI count bounded. |
| `encoding/vcard` | vCard 2.1, 3.0 and 4.0 contacts (RFC 2426, RFC 6350, and the 2.1 that phones send over Bluetooth PBAP): a streaming `Decoder` that skips a malformed card and carries on, `Parse`, and `Card.WriteTo`. Keeps property order, groups and parameters; undoes folding, quoted-printable and any WHATWG `CHARSET`; `Text`, `Components`, `Values`, `Types` (with 2.1 bare types) and `Data` for base64 and `data:` photos. Line, card, property, parameter, card-count and nesting limits (zero is the default, negative is no limit). |
| `encoding/ics` | (**experimental**) iCalendar (RFC 5545): a streaming `Decoder` and `Parse` into a generic tree of `Component`s (VCALENDAR, VEVENT, VTODO, VTIMEZONE, VALARM, X- extensions kept) with `Property` and `Params`, and `Component.WriteTo`. Undoes folding (also inside a UTF-8 sequence) and RFC 6868 escapes; writes folded at 75 octets with parameter quoting; `Text`/`Values`/`EscapeText`, `Time` (DATE, UTC, floating and TZID through a resolver), `Duration`, and `TimeProperty`/`DurationProperty`. Size, line, property, parameter, component, depth and calendar limits. `Occurrences` expands RRULE, RDATE (periods too), EXDATE and RECURRENCE-ID overrides, RANGE=THISANDFUTURE included, over a window (bounded work), with TZIDs from the calendar's VTIMEZONEs (`TimeZone`, `ZoneResolver`) or IANA; typed `Rule` (parse and format) and `Recurrence`. |
| `encoding/terminfo` | Compiled terminfo entries (term(5)) in both of ncurses' formats, classic 16-bit and the 32-bit one of ncurses 6.1+, with the extended (`tic -x`) section: `Parse` (strict, size-bounded, fuzzed; checked against ncurses 6.4 infocmp), and `Install` to put a terminal emulator's own entry where ncurses looks for it (atomic, stays inside the target directory). Not yet: capability names for the standard table, `$TERMINFO` lookup, compiling from source, tparm. Contributed from RadTerm. |
| `encoding/uuid` | UUIDs (RFC 9562): random version 4, time-ordered version 7 and name-based version 5. |
| `encoding/feed` | Reads RSS 0.9x, 1.0 and 2.0, Atom and JSON Feed into one model, with podcast and Media RSS extensions; reads and writes OPML subscription lists. |

### text

| Package | What it does |
|---|---|
| `text/textenc` | The WHATWG Encoding Standard: all 40 encodings, looked up by label, with streaming decoders and encoders; detection of an unknown text's encoding, line endings and binary data (new in 0.3). |
| `text/regex` | ECMAScript regular expressions: ECMA-262 syntax and semantics including Annex B, named groups, lookbehind, modifiers, the `u` and `v` flags, Unicode 18 properties and set operations. `CompileOniguruma` takes Oniguruma syntax (TextMate grammars, Ruby): atomic groups, possessive quantifiers, `\G`, `\g<name>` subexpression calls, POSIX brackets, nested classes. |
| `text/intern` | String interning: names become small integers that compare with `==`. |
| `text/buffer` | Editor text buffer: a persistent piece tree with O(log n) edits, undo/redo with groups and typing merge, multi-cursor `Apply`, marks that follow edits, change watchers with line deltas, O(1) snapshots for background readers, positions as line and column in bytes, UTF-16 units or characters (grapheme clusters), grapheme and word cursor movement. |
| `text/fuzzy` | Fuzzy matching and ranking for pickers, command palettes, file finders and address bars: fzf v0.76.0's scoring (its v2 table algorithm, the greedy fallback, the three schemes and its tie-breaks) and, with `Options.Extended`, its search syntax (words, `^start`, `end$`, `'exact`, `!not`, `|`), smart case and smart accent folding, top-K `Rank`/`RankFunc`, byte-offset positions and grapheme-aligned highlight spans, `Pattern.Refines` for search as you type. |
| `text/ansi` | Width, strip, truncate and wrap for text that holds terminal escape sequences (SGR colour, OSC 8 links): the sequences take no cells. Two width models, per code point (what most terminals count) and per grapheme cluster (mode 2027). New in 0.3. |
| `text/columns` | Aligned columns for command-line output, the job of text/tabwriter for text with colour codes and wide characters: write tab-separated cells, then `Flush`. Right-aligned columns, a least column width, wrapping or cutting the last cell to the terminal's width, and plain output without escape sequences. New in 0.4. |
| `text/vt`, `text/vt/keys` | Terminal emulator core: an escape sequence parser and screen model covering what shells and TUI programs use (xterm modes and queries, scrollback with reflow, selection, search, OSC 8 links, OSC 133 shell integration, kitty graphics and sixel images, grapheme clusters through `unicode/segment` and `unicode/width`); `keys` encodes key presses and mouse reports, including the kitty keyboard protocol. `NewScreen(cols, rows, *Options)`; hostile output is bounded (parameters, strings, image bytes and counts; see the package doc's Security section) and reading images from files is off by default. The calls that follow a shell's redraw, and a few other names, are **experimental**. Contributed from RadTerm. |
| `text/fts` | Full-text search index for application search (notes, mail, documents): named fields, add/replace/remove by ID, a forgiving search-box query syntax (phrases, OR, exclusion, prefixes, typo-tolerant words, field filters), search-as-you-type, BM25 ranking with field weights, highlights and snippets, save/load with a checksum. Case, accent and width insensitive; CJK indexed per character; pluggable tokenizer. |
| `text/highlight` | Syntax highlighting with TextMate grammars (`.tmLanguage.json`, `.tmLanguage`) and VS Code or `.tmTheme` colour themes, a port of vscode-textmate with VS Code's theme matching: embedded languages, injections, grammar lookup by file name or first line, `Theme.Spans`, `WriteHTML`, and a `Highlighter` that keeps a `text/buffer` highlighted incrementally as it is edited. |
| `text/highlight/grammars`, `text/highlight/themes` | Bundled TextMate grammars (Markdown with fenced code, Go, JSON, JavaScript, JSX, TypeScript, TSX, Python, Rust, shell, YAML, TOML, HTML, CSS, C, diff; from VS Code and TextMate bundles, licenses included) with lookup by name, alias, file name, `#!` line and Markdown fence info string; bundled Dark+, Light+, GitHub and Solarized themes. |
| `text/spell` | Spell checking with Hunspell dictionaries (`.aff`/`.dic`, as installed under `/usr/share/hunspell`), a port of Hunspell 1.7: affixes with continuation classes, compounding rules, BREAK, ICONV/OCONV, sharp s, Turkic i, complex prefixes, UTF-8 and 8-bit encodings. `Check`, `Suggest` (REP/MAP tables, keyboard and edit generators, word splits, n-gram and PHONE scoring, in Hunspell's order), `Misspellings` and `Words` for running text with byte offsets, `Add`/`AddWithAffix`/`Remove` for personal words, `Find`/`OpenLang`/`Languages` over the standard dictionary folders. UTF-8 in and out. No morphological analysis. The ported files are MPL-2.0 (see `NOTICE`). |
| `text/hyphen` | Hyphenation with Liang patterns, a port of libhyphen 2.8 (the hyphenator of LibreOffice and Firefox): LibreOffice `hyph_*.dic` dictionaries with 8-bit encodings, compound levels and non-standard breaks ("Schiff-fahrt"), and TeX patterns plus exceptions (`ParseTeX`, `ParsePatterns`). `Hyphenate` gives byte offsets and replacements, `Hyphenated` inserts a hyphen or soft hyphens, `WithMin` sets letter minimums; `Find`/`OpenLang`/`Languages` over `/usr/share/hyphen` and LibreOffice installs (also on macOS). `text/hyphen/patterns` bundles 77 languages of TeX Live's hyph-utf8 patterns (permissive licences only, about 1.3 MB) with BCP 47 lookup. The files ported from libhyphen are MPL-2.0 (see `NOTICE`). |
| `text/semver` | Semantic Versioning 2.0.0: `Parse` (strict, or the NPM, NPMLoose and GoModule dialects), `Compare`, `CompareBuild`, `Sort`, `Inc` as npm does it, and npm ranges (`ParseRange`, `Contains`, `MaxSatisfying`) with node-semver 7.7's grammar and prerelease rule. Input length, identifier count and range size are bounded. |
| `text/glob` | Glob patterns for paths: `*`, `?`, brackets with POSIX classes, `**`, braces, matched by an automaton that never backtracks; `Glob` and `WalkDir` over an `fs.FS` that skip directories that cannot match; `Expand` as bash; and `Ignore`, which decides what `.gitignore` files ignore as git does (`Check` names the deciding rule). Pattern, brace and ignore-file limits. |
| `text/diff` | Line, word, grapheme, rune and byte diffs (Myers, linear space, with work limits) with git-style hunk alignment; unified diff output with git headers; a lenient patch parser and `Apply` with GNU patch's offset and fuzz rules and `.rej` output; hunks with old and new line numbers for unified and side-by-side views (`Hunk.Numbered`, `Hunk.SideBySide`). |
| `text/linkify` | Finds URLs, e-mail addresses and, if asked, bare domain names in plain text, as byte ranges with the URL each links to; a GitHub Flavored Markdown mode. |
| `text/editorconfig` | Finds the `.editorconfig` files that apply to a file and returns its settings. |
| `text/ocr` | **Experimental.** EXPERIMENTAL, WORK IN PROGRESS. Reads printed text from images through an `Engine` interface. `NewWindows` uses Windows.Media.Ocr through WinRT without cgo; on a Windows PC it has only read drawn test lines. There is no pure-Go engine in the API, because no character model has been trained. `FindText` finds horizontal and vertical text blocks and lines for any engine, bounded by `Options.MaxWork` (tested on synthetic drawings only). |

### unicode

All tables are Unicode 18.0.0. Every function takes a `string` or a `[]byte`.

| Package | What it does |
|---|---|
| `unicode/norm` | Normalization forms NFC, NFD, NFKC, NFKD (UAX #15). |
| `unicode/segment` | Grapheme cluster, word and sentence boundaries (UAX #29), and real words in Thai, Lao, Khmer and Myanmar with a dictionary. |
| `unicode/linebreak` | Line break opportunities (UAX #14). |
| `unicode/linebreak/dict` | Word boundaries in Thai, Lao, Khmer and Myanmar for line breaking and `unicode/segment`: ICU's word lists (about 540 KB) and dictionary break engines, as a `linebreak.Dictionary`. |
| `unicode/bidi` | The Bidirectional Algorithm (UAX #9): levels and visual reordering. |
| `unicode/width` | Terminal cell width of characters, grapheme clusters and strings. |
| `unicode/emoji` | Emoji data: every fully-qualified emoji with its groups, skin tones, shortcodes, names and search. |
| `unicode/emoji/annotations` | Emoji names and search keywords in other languages, from CLDR. |

### font

| Package | What it does |
|---|---|
| `font/sfnt` | TrueType and OpenType parser: `glyf`, CFF and CFF2 outlines (variable TrueType and CFF2 fonts at any instance), cmap, metrics, GPOS and `kern` kerning, names, collections. `Subset` writes a font with only the glyphs a document uses (TrueType and CFF, including CID-keyed), keeping glyph IDs; `SubsetRenumbered` renumbers them and inlines CFF subroutines for much smaller files (a CJK font: 5 MB to 2 KB for a line of text), for embedding in PDF. |
| `font/shape` | OpenType text shaping, a port of HarfBuzz's OpenType shaper: GSUB and GPOS (every lookup type), script and language selection, normalization, Arabic, Syriac and N'Ko joining, Hebrew, Thai, Lao, Hangul, Indic, Khmer, Myanmar and Universal (USE) shapers, mark fallback positioning, `kern` tables, vertical text. Turns runes into positioned glyph IDs with clusters. |
| `font/color` | Colour glyphs, a port of HarfBuzz's OpenType colour support and paint API: COLR version 0 and 1 (every paint format, clip boxes, composite modes), CPAL palettes with flags and names, CBDT/CBLC and `sbix` PNG bitmaps. Paints a glyph through a `Painter` interface with transforms, clips, solid fills, linear, radial and sweep gradients, groups and images, and computes painted extents. |
| `font/woff` | Unwraps WOFF 1.0 and WOFF 2.0 (including collections and the glyf/loca/hmtx transforms) into sfnt bytes for `font/sfnt`. |
| `font/sysfont` | Finds installed fonts and matches them by family, weight and slant (a variable font has every weight of its axis), and says which are monospaced, coloured or variable; `Preferred`, `SansSerif` and `Monospace` follow the user's Linux font settings (desktop UI and monospace font, fontconfig aliases and per-language order), `Dirs` and `Scan` add configured directories and drop rejected files; `Index` finds the installed fonts that contain a character (fallback without `fc-match`). |
| `font/fontconfig` | **Experimental.** Reads fontconfig configuration without cgo or `fc-match`: `fonts.conf` with includes, conf.d and the user's `~/.config/fontconfig`, `<dir>`, aliases, `<match>` rules on family, language, weight, slant and rendering properties, `<selectfont>` globs. `Substitute` gives the family list for a name and language, `Rendering` the antialias, hinting, subpixel, LCD filter and dpi settings, `Rejected` the rejected files. `ReadDesktop` reads the desktop's fonts and rendering choice (GNOME through the settings portal, KDE `kdeglobals`). Files, bytes, include depth and rule work are bounded. |
| `font/outlinetext` | (**experimental**) Reads text drawn as filled glyph outlines (PDF plots of CAD drawings) back into characters with position, size and angle, matching against the text's font, the installed Arial, or bundled Liberation Sans, and bundled DejaVu Sans Condensed where a program put that in its place (both under licences in NOTICE). Lettering set wide or narrow is read at its width; lettering in another typeface, and words with a sign or letter it does not know, are left as drawn. `RecognizeContext` takes a deadline for untrusted pages; solid blobs (squares, dots, hatching) are rejected before templates are rasterised, and a template is tried only on shapes with its number of counters and a similar solidity (`Options.ShapeTol`, `MaxPairSolidity`, `NoHoleMatch`). |

### cad (experimental)

From RadTrace's PDF-to-CAD converter. They are **experimental**: checked
against one plotted drawing and its AutoCAD original, generated PDFs and
ezdxf, but not yet by AutoCAD itself in an automated test.

| Package | What it does | Checked against |
|---|---|---|
| `cad/drawing` | Neutral 2D drawing model: lines, polylines with bulges, arcs, circles, ellipses, splines, text and solid hatches with layers (colour, lineweight, linetype, off, frozen, locked, not plotted), linetypes, text styles, AutoCAD colour indexes and lineweights. | ACI palette spot values from AutoCAD's table |
| `cad/dxf` | **Experimental.** ASCII DXF writer (R2000 to R2018) and reader for the same entities and tables, bounded for untrusted input. On request (`ReadOptions.Expand`) it also takes inserts, dimensions, multiline text and more, as those entities, and it reports what it left out. | ezdxf auditor (`DXF_EZDXF=1`), round trips through Read, fuzzed reader |
| `cad/dwg` | **Experimental.** DWG writer (R2000; on request R2004 with true colours, and R2007, R2010, R2013 and R2018 with Unicode strings too) for the same entities and tables, and a reader (`Read`) for those entities in files of AutoCAD 2000 to 2018 (AC1015 to AC1032), in the form cad/dxf's reader gives, bounded for untrusted input; other entities are an error, or left out and counted (`SkipUnsupported`), or, on request (`Expand`), inserts, dimensions, tables, multiline text and more come as those entities. Clean-room from the ODA spec and drawings saved by AutoCAD. | The spec's worked examples and R14 dumps; a strict form of the reader from the same spec and author (every CRC, section and handle); fuzzed round trips and fuzzed reading; DWG and DXF of one drawing read equal; written R2000 and R2004 opened in AutoCAD 2004; written R2007 to R2018 checked against values taken from drawings that AutoCAD saved, and one of each opened in AutoCAD Web; four R2004 drawings that AutoCAD 2004 saved read as their DXF, and so do 58 public ones of AutoCAD 2007 to 2018 |
| `cad/cleanup` | Turns raw vector paths into clean geometry: arcs and circles from flattened curves and Béziers, collinear and overlap merging, joining into chains, union of tiled fills, circle and ellipse fits. | One plotter PDF against its AutoCAD drawing (circles 101/101, lines 95%) |
| `cad/render` | **Experimental.** Draws a drawing, or one of its sheets, on an `image/gfx` canvas: preview in a window, PNG, SVG, or PDF through `radui/gfx/pdfcanvas`. It follows layers, colours, lineweights and dashes; text is drawn in installed fonts or its own stroke font for SHX styles. Hatch patterns, pictures and a file's own linetype scale are not drawn. Read the file with `ReadOptions.Expand`, or blocks and dimensions are missing. Has a view to pan and zoom; bounded for untrusted drawings. | ezdxf's pictures of 163 drawings, by eye where they differ; PNG, SVG and PDF of each against each other; fuzzed |

### math (experimental)

| Package | What it does |
|---|---|
| `math/geom` | **Experimental.** 2D geometry in float64: `Point`, `Affine` (the PDF and canvas convention, converts to and from image/gfx and doc/pdf), `Rect`, `Segment` and `Line` with exact intersection kinds, `Polyline`, `Ring`, `Polygon` with holes, quadratic and cubic Béziers (tight bounds, flattening within a tolerance, length, nearest point, line intersection), elliptical arcs with SVG and DXF bulge conversion, exact `Orient2D` and `InCircle` predicates (Shewchuk filter, math/big fallback), point-in-polygon under four fill rules, convex hull, Douglas–Peucker and Visvalingam–Whyatt simplification with limits, exact triangulation of polygons with holes (`Polygon.Triangulate`), and a generic `RTree` (R*-tree splits, STR bulk loading, overlap and nearest-first queries) for hit testing and viewport culling. |

### image

| Package | What it does |
|---|---|
| `image/avif` | AVIF decoder: still images, grids, alpha (including premultiplied and per-tile alpha), the clean aperture, rotation and mirror transforms, image sequences (animated AVIF with an alpha track, durations and loop count), ICC/EXIF/XMP. YUV to RGB is a port of libavif's built-in converter, so output matches libavif bit for bit. 10- and 12-bit images decode to `image.NRGBA64`. Registers with `image.Decode`. Gain maps and sample transforms are ignored (the base image is decoded). |
| `image/jxl` | **Experimental.** JPEG XL (ISO/IEC 18181) decoder: lossy and lossless still pictures and animations, up to 16 bits for each color, with ICC, EXIF and XMP, also those packed with Brotli; `Decoder.JPEG` gives back the original of a packed JPEG, byte for byte. Wide gamut and HDR (PQ, HLG) colors keep their encoding. Registers with `image.Decode`. Pixel limits for pictures and for all frames together. No encoder; CMYK is turned into RGB without its profile. |
| `image/bmp` | BMP files and headerless DIBs (ICO entries, the Windows clipboard's CF_DIB/CF_DIBV5) as Chromium and Firefox show them: every header size, 1-32 bpp, RLE4/RLE8/RLE24, bit fields, top-down rows, V4/V5 colour spaces (`Info.Profile` for `image/icc`), progressive `DecodePrefix`; `Encode`/`EncodeDIB` write 24-bit or 32-bit V5 with alpha. Registers with `image.Decode`. Pixel and read limits. |
| `image/ico` | Windows ICO and CUR files: BMP and PNG entries, cursor hot spots, `Largest` and Chromium's favicon `Select` for a size and device pixel ratio; `Encode`/`EncodeCursor` write multi-size files (PNG for 256 px, BMP below). Registers with `image.Decode`. Entry and pixel limits. |
| `image/jbig2` | JBIG2 (ITU-T T.88) decoder for the black and white scans in PDFs: generic regions (arithmetic and MMR), refinement, symbol dictionaries and text (arithmetic and Huffman), halftones; shared segments (`Options.Globals`), pages in stripes. A damaged page is returned as far as it was read, with an error. Pixel, memory and time limits. Embedded pages only, no `.jb2` files; no encoder. |
| `image/jpx` | **Experimental.** JPEG 2000 (ITU-T T.800) decoder for JP2 files and bare codestreams, such as the scans in PDFs: all of part 1, with packed packet headers, regions of interest and subsampled components; palettes, opacity, grey, sRGB, sYCC and CMYK. `Decode` gives the samples at their own depth (up to 16 bits), `Picture.Image` an `image.Image`. A damaged picture is returned as far as it was read, with an error. Pixel, memory and time limits; `Options.MaxShrink` gives a picture that is too large for the memory at half its size. No high-throughput blocks, no encoder. |
| `image/tiff` | TIFF 6.0 read and write: every page, strips and tiles, none/PackBits/LZW/Deflate/JPEG/CCITT fax compression, the predictor, 1, 2, 4, 8 and 16-bit grey, palette, RGB, CMYK, associated and unassociated alpha, planar layouts; ICC and XMP per page. `Encode` writes uncompressed, LZW or Deflate. Registers with `image.Decode`. Pixel, page, strip and decompression limits. |
| `image/anim` | Animation model shared by the animated decoders (frames, disposal, blending) and a compositor that renders full canvases the way browsers do. |
| `image/apng` | Animated PNG: frames, disposal, blending and colour chunks, decoded through the standard library's `image/png`. Falls back to the default image when the animation chunks are broken, as browsers do. |
| `image/exif` | Reads EXIF tags (IFD0, Exif, GPS, Interop, thumbnail IFD) and rotates or mirrors an image for its Orientation tag. |
| `image/gifanim` | Animated GIF into the `image/anim` model. Pixels come from the standard library's `image/gif`; this package adds the leniency Firefox shows (truncated files, frames past the screen, missing or short palettes, disposal 4). |
| `image/gfx` | CPU 2D rasterizer (moved here from radui-go, which aliases it): a premultiplied BGRA `Surface` that is also a `draw.Image`; filled, stroked and dashed paths with analytic anti-aliasing; linear, radial, conic gradients and image patterns; clips, transforms, layers with group opacity and all W3C blend modes; masks, blurs, shadows and filters. Drawing goes through the `Canvas` interface so other renderers can be plugged in. |
| `image/gfx/colorglyph` | **Experimental.** Draws a font's colour glyphs (emoji) onto a `gfx.Canvas`: COLR versions 0 and 1 with gradients and composite modes, `sbix` and CBDT bitmaps. A glyph has a fixed work and memory budget, and `Options` bounds many together. Used by `image/svg` and RadUI's text. |
| `image/gfx/filtergraph` | **Experimental.** SVG and CSS filter graphs on `gfx.Surface`: a filter region and nodes with inputs, named results, subregions and `color-interpolation-filters` (linearRGB or sRGB), with every Filter Effects 1 primitive. `Options` bound the region's pixels, node count, live buffers and total work (`ErrTooLarge`). Used by `image/svg`. |
| `image/svg` | SVG parser and renderer: CSS styling through `web/css/cascade` (`<style>`, presentation attributes), `use`/`symbol`/nested `svg`, shapes and path data, gradients, patterns, clip paths, masks, markers, `<image>` (PNG, JPEG, GIF, WebP, SVG), group opacity and blend modes, and filters (every Filter Effects 1 primitive and the CSS filter functions, through `image/gfx/filtergraph`). Builds a plain-data render tree you can inspect, edit or draw with any `gfx.Canvas`; `Rasterize` gives an image. Text, horizontal and vertical, with `<tspan>` and `<textPath>`, becomes glyph outlines with fonts from a `FontSource` (`SystemFonts` for the installed fonts; none by default) and the document's `@font-face` rules, shaped with `font/shape`, with bidi, per-character fallback and synthetic bold and oblique; emoji are drawn in colour (`image/gfx/colorglyph`). Checked against the resvg test suite. `Options.ClassColors` draws KDE's one-colour icons in the text colour. The render tree, the element tree and `Options.Load` are still experimental (the names are marked). |
| `image/colorspace` | sRGB to and from HSV, HSL, HWB, OKLab/OKLCH and CIE Lab/LCH; CSS Color 4 parsing (hex, named, `rgb()`, `hsl()`, `hwb()`, `lab()`, `lch()`, `oklab()`, `oklch()`) and formatting; CSS gamut mapping; WCAG luminance and contrast. Parsing matches Bun's lightningcss on 2,800 in-gamut cases. |
| `image/icc` | ICC colour profiles (v2 and v4): matrix/TRC, LUT-based and floating-point (`DToBx`) profiles of any colour space, all four rendering intents, black point compensation. A port of LittleCMS 2, so results agree with it. `ToSRGB` applies an embedded profile to a decoded image. |
| `image/jpegmeta` | What `image/jpeg` does not report: progressive/arithmetic/12-bit frame type, the ICC profile (reassembled from its chunks), EXIF and Orientation, XMP, JFIF density and the Adobe transform. |
| `image/meta` | Metadata of image files in one call: finds EXIF, XMP (with JPEG extended XMP), IPTC and ICC blocks in JPEG, PNG (including ImageMagick raw profiles), WebP, TIFF, HEIF/HEIC/AVIF, JPEG XL and GIF, and merges them into a `Summary` (title, description, keywords, creators, copyright, rating, capture time with zone, GPS, camera, lens, exposure, orientation) by the Metadata Working Group's precedence. `Rewrite` replaces or removes blocks in JPEG, PNG and WebP without touching image data; `Strip` removes identifying metadata but keeps the colour profile and orientation. |
| `image/qr` | QR codes, versions 1-40. `Encode` picks the shortest mix of numeric, alphanumeric and byte segments and the smallest version; `Encoder` sets level, version range, mask and ECI. Codes draw as images, SVG or terminal text. `Decode` finds and reads a code in a photo or screenshot (local thresholding, finder and alignment patterns, perspective correction, any rotation, inverted and mirrored codes, error correction, ECI character sets, Kanji); `DecodeGrid` reads already located modules. |
| `image/docscan` | **Experimental.** EXPERIMENTAL, WORK IN PROGRESS. Cleans up a photo or scan of a paper document: finds the sheet, often also on a light desk or in uneven light, turned by any angle, and removes perspective (estimating its true aspect ratio), flattens uneven lighting, deskews, and separates ink from paper by comparing each pixel with the darkest pixel near it (or one global threshold). `FindSheet` also finds sheets that run out of the photo, and `Options.Unbend` straightens folded and curled paper. Tuned on synthetic photos of line drawings only; not yet checked on real phone photos. Known issues: `Process` takes no ctx, and peak memory is several times the pixel count (about 1 GB at the default limit). |
| `image/vectorize` | **Experimental.** EXPERIMENTAL, WORK IN PROGRESS. Traces black-and-white line drawings into lines, circular arcs, circles and dots, with straightening, joining and corner closing. Tuned on electrical schematics only; dashed lines come out as separate dashes. Known issue: `Trace` takes no ctx; it is bounded by `MaxPixels` and `MaxShapes` (`ErrTooLarge`) and takes about 1.5 s near the default shape limit; joining stops after a comparison budget, leaving the rest unjoined. 1 px-wide arcs turning less than a quarter turn may come out as a line or with the radius a few px off; 1 px strokes are traced only when most of the ink is 1 px (measured stroke width under 1.5 px) and are lost in a drawing of mostly wider strokes; small thick arcs (a quarter turn of r ≤ 9 px, 3 px wide) come out as one line, or nothing at r 5; corners of a rectangle drawn as one closed loop are cut by a short diagonal; `Line` shapes carry `Center` {-0.5, -0.5}. |
| `image/xmp` | XMP packets: RDF/XML parsed into properties with simple, structure, Bag, Seq and language-alternative values (attribute shorthand, `parseType="Resource"`, `rdf:value` qualifiers, `rdf:resource`); `Text`/`Strings`/`LangAlt` for the common shapes; `Set`/`Delete` and `Marshal` to write. Namespace constants for the common schemas. |
| `image/iptc` | IPTC-IIM metadata (titles, captions, keywords, bylines, copyright, locations): data sets with character-set handling (UTF-8 marker, else UTF-8 or Windows-1252 as MWG recommends), editing, and Photoshop image resource blocks (JPEG APP13) in and out. |
| `image/sixel` | Decodes DEC sixel graphics into an `image.RGBA`. |
| `image/xcursor` | XCursor files (the cursor format of X11 and Wayland cursor themes): images at each nominal size, animation frames with delays, hotspots, and the frames nearest a wanted size. `Theme` finds a cursor by name on the XCursor search path, following index.theme `Inherits` and falling back to the `default` theme, like libXcursor. Bounded side, image count, pixel total and file size (`ErrTooLarge`). |
| `image/imghash` | **Experimental.** Image fingerprints: perceptual hashes for near-duplicates, BlurHash placeholders, and dominant and accent colours. |
| `image/webp` | WebP decoder: lossy, lossless, alpha, animation, ICC/EXIF/XMP. Output matches libwebp bit for bit. Registers with `image.Decode`. |

### video

| Package | What it does |
|---|---|
| `video` | **Experimental.** Video frames: planar, NV12 and P010, 4:0:0 to 4:4:4 and RGB, 8 to 12 bits, with their colour space. Draws them without a graphics card, scaled, with HDR (PQ and HLG) brought down to what a screen shows. |
| `video/decode` | **Experimental.** Opens the system's own video decoder for a track: VideoToolbox (macOS), Media Foundation with Direct3D 11 (Windows), Vulkan Video (Linux), for H.264, H.265, VP9 and AV1. Falls back to `video/vp9`, `video/vp8`, `video/av1`, `video/mpeg2`, `video/mpeg4`, `video/theora` and `video/mjpeg`, and for H.264 on Linux to Cisco's OpenH264 where it is installed and the user allows it. |
| `video/av1` | AV1 decoder, a port of the AV1 specification's decoding process: every intra and inter tool (compound modes, warped and global motion, OBMC, intra block copy, palette, film grain), loop filter, CDEF, superres, loop restoration, reference scaling, 8/10/12-bit, 4:2:0/4:2:2/4:4:4 and monochrome, operating point selection. Takes the low-overhead bitstream (as in MP4, Matroska and AVIF) and returns the frames it shows. Output is bit-exact with dav1d. Uses all processors and AVX2 or NEON. Large scale tile is not supported. |
| `video/mpeg2` | MPEG-2 and MPEG-1 video decoder, for DVDs, recordings of television and older files: Main, High and 4:2:2 profiles, 4:4:4 too, with every kind of interlaced coding. Shows the frame before where data is missing. Output is bit-exact with FFmpeg. Uses all processors and AVX2 or NEON. |
| `video/mjpeg` | **Experimental.** Motion JPEG decoder, for cameras, webcams and old captures: 4:2:0, 4:2:2, 4:4:4, 4:4:0, 4:1:1 (as 4:2:2), gray and RGB; images without Huffman tables; interlaced packets of two fields, as in AVI and in QuickTime's formats A and B; going on at the next restart marker after damage. Output is bit-exact with FFmpeg (`-idct simple`). Uses the memory of a frame again, all processors, and AVX2 or NEON. Progressive images go through `image/jpeg`. Not done: arithmetic coding, lossless JPEG, 12 bits, CMYK. |
| `video/mpeg4` | **Experimental.** MPEG-4 Part 2 video decoder, for DivX and Xvid files: Simple and Advanced Simple profiles, with B frames, packed ones too, quarter samples, global motion, both quantizations, interlaced coding, data partitions and resynchronisation. Follows what early versions of DivX, Xvid and FFmpeg did differently. Shows the frame before where data is missing. Output is bit-exact with FFmpeg (`-idct simple`). Uses all processors. Not done: reversible codes, sprites other than global motion, shapes. |
| `video/theora` | **Experimental.** Theora video decoder, for .ogv files and older ones from Wikimedia: the whole format, with 4:2:0, 4:2:2 and 4:4:4. Output is bit-exact with libtheora. Uses all processors, and AVX2 or NEON. |
| `video/vp8` | VP8 decoder, for older WebM files and video calls: all four versions of the format, golden and altref frames, split macroblocks, segments and token partitions. Output is bit-exact with libvpx. Uses all processors and AVX2 or NEON. |
| `video/vp9` | VP9 decoder: all four profiles (8, 10 and 12 bits, 4:2:0, 4:2:2, 4:4:0 and 4:4:4), references of another size, scalable streams (their highest layer), superframes and lossless. Takes the packets of WebM, Matroska and MP4 and returns the frames they show. Output is bit-exact with libvpx. Uses all processors and AVX2 or NEON. |

### media

Containers for audio and video, and audio decoders. Each container's reader implements `media.Demuxer`
(tracks, then packets in file order with timestamps in the track's time
base) and each writer `media.Muxer`, so code that moves packets between
containers or into the codecs works the same for every format.

| Package | What it does |
|---|---|
| `media` | Shared types: `Track`, `Packet`, codec names (Apple Lossless among them), the `Demuxer`/`Muxer`/`Seeker` interfaces, tick and `time.Duration` conversion. |
| `auth/jose`, `auth/jwt` | Every RFC 7520 (JOSE cookbook) example, reproduced byte for byte where the output is deterministic and verified or decrypted otherwise; 216 algorithm and key pairs against jwcrypto 1.6.3 in both directions (`JOSE_PY` runs the reverse check); the RFC 7519 example token. Fuzzed. |
| `auth/oidc`, `auth/oauth2` | The OIDC Core `at_hash`/`c_hash` examples; a fake provider covering discovery, key rotation, forged `kid` rate limiting, PKCE, the device grant, loopback redirects, refresh and revocation; answers recorded from Keycloak 26.8.4 and Dex, both of which ran the flows locally (code with PKCE, device, refresh, client credentials, introspection, key rotation, bad ID tokens). Not run against a hosted provider or the OpenID conformance suite. |
| `auth/webauthn` | Every test vector in WebAuthn Level 3 section 16 (none, packed self and x5c, fido-u2f, apple, android-key, tpm; Ed448 is reported unsupported), plus registration and login through a software authenticator, including clone detection. Fuzzed. |
| `encoding/cbor` | RFC 8949 appendix A (encoding, decoding and diagnostic notation), with RFC 8949 well-formedness rules; round-trip fuzzing. |
| `crypto/cose` | The cose-wg Sign1 examples, including the sign-pass and sign-fail sets. |
| `crypto/argon2`, `crypto/bcrypt` | RFC 9106 test vectors for Argon2d, Argon2i and Argon2id; the reference argon2 CLI's vectors (from `x/crypto/argon2`); 44 hashes from PHP 8.3's `password_hash` (libargon2) and libsodium 1.0.18 with 1-4 lanes. bcrypt: the OpenBSD/Openwall crypt_blowfish vectors, `x/crypto/bcrypt`'s, 60 hashes from PHP's `crypt()` across `$2a$`/`$2b$`/`$2y$`, costs 4-6 and passwords of 0-72 random bytes; Blowfish against Eric Young's ECB vectors. Fuzzed hash parsers. |
| `media/matroska` | Matroska and WebM (RFC 9559) both ways. Reader: SimpleBlocks and BlockGroups, Xiph/EBML/fixed lacing (frame durations from the codec, Apple Lossless among them, when the file has none), header-stripping compression, DiscardPadding, live streams with unknown-size segments and clusters, any TimestampScale, colour and display size, the forced flag of subtitle tracks and the file's chapters (`Chapters`, **experimental**). `Seek` lands on the key frame before the target through the Cues, or by scanning cluster headers. Writer: WebM or Matroska by codec, Cues, SeekHead and duration on seekable output, live streaming (with `Flush`) on any `io.Writer`, Opus end trimming. The EBML element layer is exported. Attached files, such as fonts for subtitles, are listed and read (**experimental**, new in 1.5). |
| `media/mpegts` | **Experimental.** MPEG transport stream reader (.ts, .m2ts, .mts, HLS segments, broadcast recordings): the tracks of one program with their languages, H.264 and H.265 as MP4 has them (lengths, `avcC`/`hvcC`), AAC without ADTS headers, one packet for each MPEG audio, AC-3 and E-AC-3 frame, DVB subtitle (one track for each service) and PGS tracks, teletext tracks listed but not decoded, duration and `Seek` to a picture to begin with, by searching the file (there is no index). Timestamps that start over are followed; other jumps are reported as they are. No writer. |
| `media/mpegps` | **Experimental.** MPEG program stream reader (.mpg, .mpeg, .vob, Video CD and DVD files): MPEG-1 and MPEG-2 video, one packet for each picture with its time even where the file gives none, MPEG audio, AC-3 and DTS frames, the PCM of DVDs (16, 20 and 24 bits) and DVD subtitle pictures for `media/subtitle`, duration and `Seek` to a picture to begin with, by searching the file. A DVD keeps its subtitles' colors in its .IFO files, which are not read. Encrypted discs are refused. No writer. |
| `media/flv` | **Experimental.** FLV reader, with the codecs of enhanced RTMP: H.264 and H.265 as MP4 has them, AV1, VP9, VP8, AAC, MP3, AC-3, E-AC-3, Opus, FLAC and PCM, one video and one sound track, duration and `Seek` by the file's list of key frames or by reading its tags. Flash's own older codecs are listed, not decoded. Encrypted files are refused. No writer. |
| `media/avi` | **Experimental.** AVI reader (RIFF with OpenDML, so files past 2 GB): video and sound tracks with their names and languages, H.264 and H.265 as MP4 has them (lengths, `avcC`/`hvcC`), one packet for each MPEG audio and AC-3 frame, `Seek` by the file's index, or by reading the file through once when it has none, reading from a stream too. A packet's PTS is its DTS: AVI holds no presentation times. No writer. |
| `media/demux` | **Experimental.** `Open` finds what kind of file it has (MP4/MOV, Matroska/WebM, Ogg, MPEG-TS, MPEG program streams, AVI, FLV) from its first bytes and gives packets, seeking, duration, title and chapters, so a player needs one call. Plain sound files (MP3, FLAC, WAV and the like) are read by their decoder packages. Files attached to a Matroska file are listed and read too. |
| `media/hls` | **Experimental.** HTTP Live Streaming (.m3u8): master and media playlists, transport stream, fragmented MP4 and packed audio segments, one variant chosen by size or bit rate, sound in several languages, WebVTT subtitles, live streams, `Seek` to a segment, AES-128 with a plain key. No DRM and no change of variant while playing. |
| `media/dash` | **Experimental.** MPEG-DASH (.mpd): static and live manifests, several periods, segments by template, timeline, list or the index of a file, in fragmented MP4 and WebM; the picture's quality follows the measured speed of the connection, sound in several languages, WebVTT and TTML subtitles, several servers for the same segments, `Seek` to a key frame, in live streams within what the server has; a period may have other codecs than the one before. No DRM, no transport stream segments. |
| `media/mp4` | MP4/ISOBMFF and QuickTime both ways. Reader: progressive files (moov before or after mdat), fragmented MP4 (DASH, CMAF, MSE segments, also streamed from a plain `io.Reader`), edit lists (delayed and trimmed tracks), negative composition offsets, rotation, colour, H.264, H.265, AV1, VP8/VP9, AAC (with SBR rate), MP3, Opus (dOps to OpusHead), FLAC (dfLa), Apple Lossless (alac) and uncompressed sound (QuickTime and ISO 23003-5 entries, described by `Track.PCM`) sample entries, AC-3 and E-AC-3, timed text and WebVTT subtitles; the movie's and the tracks' titles, languages, default and forced tracks, and QuickTime and Nero chapters (`Chapters`, **experimental**); `Seek` to the sync sample before a time. Writer: progressive files with edit lists for encoder delay and B-frames, or fragmented output for streaming; rebuilds decode times for B-frame streams that only carry presentation times (from Matroska). |
| `media/ogg` | Ogg (RFC 3533) both ways: page layer with resync and CRC checks, Opus (RFC 7845), Vorbis, FLAC, Theora and (reading only, new in 1.5) Speex mappings, exact packet timestamps and end trimming (matching ffprobe), duration from the last page, bisection seeking with pre-roll (for Theora to a key frame), chained files. Writer for Opus, Vorbis, FLAC and Theora tracks. |
| `media/subtitle` | **Experimental.** Subtitles as timed cues: SubRip, WebVTT, ASS/SSA and TTML (the text profile of IMSC 1) files, in UTF-8, UTF-16 or a guessed legacy encoding, and the subtitle tracks of video files (Matroska text, ASS and WebVTT, MP4 timed text, WebVTT and TTML). Text with bold, italic, underline, strike-out, colours, font, size, alignment and position; no drawing, which `media/subtitle/ass` does for ASS. Picture subtitles of Blu-ray (PGS, `.sup` too), DVD (VobSub, `.idx`/`.sub` too) and DVB television come as `image.NRGBA` pictures with their places and times. Closed captions (CEA-608 and CEA-708, in MPEG-2, H.264 and H.265 pictures and in MP4 caption tracks) and teletext subtitles of transport streams come as the words on the screen with their places and colors. Teletext's block graphics, and DVB subtitles of character codes are left out. `Find` lists the subtitle files that lie beside a video by their names, and `Load` reads one: a script, or the pictures of a .sup file or an .idx pair at any place. |
| `media/subtitle/ass` | **Experimental.** Draws ASS and SSA subtitles as their authors styled them, a Go version of libass: places, moves, fades, \t, rotations in space, borders, shadows, blurs, karaoke, clips by rectangle and shape, drawings, borders as boxes, collisions, banners and scrolls, bidirectional text, and the fonts of the script, of the Matroska file and of the system. Gives masks with a colour each, for any size, and keeps what it has drawn. Limits on events, text and work per picture for scripts from strangers. Lines are broken at spaces only. The script's "YCbCr Matrix" is not followed. |
| `media/audio` | What audio decoders, filters and playback share: `Format`, channel `Layout`, and the `Source` and `Decoder` interfaces (interleaved float32 samples, integer samples for lossless formats, seeking exact to the sample). The decoders are `media/aac`, `media/ac3`, `media/aiff`, `media/alac`, `media/flac`, `media/mp3`, `media/opus`, `media/speex`, `media/vorbis`, `media/wav` and `media/wavpack`. |
| `media/audio/dsp` | **Experimental.** Filters between a decoder and playback or a file, each an `audio.Source` over an `audio.Source`: `Resampler` (polyphase windowed sinc, any two rates, exact ratio, no delay), `Remix` (channels by speaker layout with ITU-R BS.775 factors, or a matrix of your own), `Gain` (dB, changeable while it plays, look-ahead limiter that never passes full scale and leaves quieter parts bit for bit), `Tempo` (0.5x to 3x at the same pitch, changeable while it plays; peaks up to 1.42 times, so put a `Gain` behind it), and `Mixer` (inputs that come and go, each with its gain). After a seek one `Reset` of the last filter resets the chain. Not there yet: joining sources without a gap, looping, a source over samples in memory, pausing an input, pan. |
| `media/player` | **Experimental.** Plays a video or sound file in a few lines: opens MP4, MOV, Matroska, WebM, MPEG transport streams, AVI, Ogg with Theora and sound files, decodes ahead, plays the sound through `sys/sound` and gives the picture that belongs to the moment. Exact and fast seeking, single steps, 0.5 to 3 times the speed with the pitch kept, volume, choice of tracks, chapters, subtitles as timed cues or pictures, closed captions and teletext, and one file after another without a gap (`SetNext`). Goes back in live streams whose demuxer can, and on through a change of codec. The picture follows the sound; late pictures are dropped. `widget/videoview` of radui shows it. `SubtitleFonts` gives the fonts that a Matroska file brings along for its ASS subtitles. |
| `media/player/remote` | **Experimental.** Opens a web address for `media/player`: a file, read in parts as it plays, or a stream of HTTP Live Streaming (.m3u8) or MPEG-DASH (.mpd), whose quality follows the connection and whose subtitles are added to the player. Live MPEG-DASH can go back; live HLS can't. |
| `media/wav` | WAVE files both ways. Reader: PCM of 8 to 32 bits, floating point of 32 and 64 bits, A-law and mu-law, IMA and Microsoft ADPCM, and the G.722 and G.726 of telephone recordings (all four **experimental**, new in 1.5), extensible headers with channel masks, RF64 and BW64, files with missing or wrong sizes. Writer: PCM and floating point, to files or pipes, over 4 GiB as RF64. `NewTrackReader` (**experimental**, new in 1.3) plays uncompressed sound, A-law, mu-law and ADPCM (also QuickTime's IMA 4:1) from tracks of `media/matroska`, `media/mp4` (MP4 and MOV), `media/avi` and `media/caf` as an `audio.Decoder`. |
| `media/aiff` | **Experimental.** AIFF and AIFF-C files. Reader: PCM of 8 to 32 bits, big-endian and little-endian ("sowt"), floating point of 32 and 64 bits, A-law and mu-law, Apple's IMA ADPCM and one channel of G.722, the channel layout of a CHAN chunk, files with sizes never filled in, pipes when the description comes before the samples. No writer. |
| `media/aac` | **Experimental.** AAC decoder: AAC-LC, HE-AAC (SBR) and HE-AAC v2 (parametric stereo), 7,350 to 96,000 Hz, mono to 7.1 and other layouts up to 16 channels, float32. Cuts the encoder's delay where the container states it, exact seeking, going on after damage. Reads .m4a, .mp4, .caf and .aac files (ADTS, with tags, checksums and frames of several packets), and tracks of `media/mp4`, `media/matroska` and `media/caf`. The build tag `radgo_no_heaac` leaves the code of HE-AAC out (see Patents in its README). No AAC Main, LTP, SSR, low delay, xHE-AAC or LATM. No encoder. |
| `media/ac3` | **Experimental.** AC-3 (Dolby Digital) and E-AC-3 (Dolby Digital Plus) decoder: mono to 5.1, with E-AC-3 also 7.1, 32 to 48 kHz and AC-3 at half and a quarter of these, float32. Volume control of the stream (or `FullRange`), exact seeking, going on after damage and after a change of the channels. Reads .ac3, .eac3, .mp4 and .mov files, and tracks of `media/mp4`, `media/matroska`, `media/mpegts` and `media/avi`. No Atmos objects, no second program, no AC-4. No encoder. |
| `media/alac` | **Experimental.** Apple Lossless (ALAC) decoder: the whole format (16, 20, 24 and 32 bits, 1 to 8 channels, every sample rate), exact seeking, going on after damage. Reads .m4a and .caf files, and tracks of `media/mp4`, `media/matroska` and `media/caf`. No encoder. |
| `media/wavpack` | **Experimental.** WavPack (.wv) decoder for versions 4 and 5: lossless, hybrid (lossy) and hybrid with its correction (a .wvc file, or beside the packets in Matroska), 8 to 32 bit integers and floating point, up to 256 channels, checksums, MD5 on request, exact seeking, going on after damage. Reads files and Matroska tracks. No DSD, no encoder. |
| `media/speex` | **Experimental.** Speex decoder, new in 1.5: narrowband, wideband and ultra-wideband, constant and variable bit rate, intensity stereo, with the perceptual enhancement (which can be off). Gives the samples of libspeex 1.2.1. Exact seeking, silence for lost and damaged packets. Reads .spx files and the Speex tracks of `media/flv`. No encoder, no concealment of losses. |
| `media/caf` | **Experimental.** Core Audio Format (.caf) reader with packets and seeking: linear PCM, AAC with its setup data, Apple Lossless, Opus, MP3, FLAC and other formats by name, the channel layout, priming from the packet table. No writer. |
| `media/flac` | FLAC (RFC 9639) decoder: the whole format (4 to 32 bits, 8 channels, every predictor and residual coding), checksums, MD5 on request, exact seeking with or without a SEEKTABLE, going on after damage. Reads .flac and Ogg files, and tracks of `media/matroska` and `media/mp4`. No encoder. |
| `media/opus` | Opus decoder (RFC 6716 and 8251) in float32 at 48 kHz: speech (SILK), music (CELT) and both together, every bandwidth and frame size, up to 8 channels with a layout and 255 without. Cuts what the encoder added, so files play without gaps; seeks to the exact position; sound made up for lost packets; follows chained files such as radio streams on request; the header's output gain. Reads .opus files, tracks of `media/matroska` and `media/mp4`, and single packets (`Decoder`, **experimental**, for RTP and the like). No in-band FEC, no encoder. New in 0.6. |
| `media/mp3` | MPEG audio decoder: Layers I, II and III (.mp1, .mp2, .mp3) of MPEG-1 and MPEG-2, and Layer III of MPEG-2.5, 8 to 48 kHz, constant and variable bit rates, free format, every stereo coding, at ISO "full accuracy" in float32. Cuts the encoder's delay and padding by the LAME header, so that files play without gaps; exact seeking also with a variable bit rate; goes on after damage; skips tags and refuses files that are not MPEG audio. Reads bare files and tracks of `media/matroska` and `media/mp4`. No encoder. |
| `media/vorbis` | Vorbis decoder in float32: the whole Vorbis I format (1 to 255 channels, every sample rate, both floors, all residues and codebooks). Plays without gaps, seeks to the exact sample, goes on after damage, and follows chained files such as radio streams on request. Memory is bounded whatever the headers claim. Reads .ogg files and tracks of `media/ogg` and `media/matroska` (WebM). No encoder. New in 0.6. |
| `media/tags` | **Experimental.** Audio file metadata: title, artist, album, track and disc numbers, date, genre, ReplayGain, duration and cover art in one `Tags` value, with every raw field kept. Reads MP3 (ID3v1, ID3v2.2 to 2.4, APEv2), FLAC, Ogg Vorbis, Opus and FLAC, MP4/M4A, Matroska and WebM; writes all of them but Matroska, WebM and fragmented MP4, in place where the new tags fit, and never changes the audio. Tag bytes, fields and pictures are bounded. New in 0.3. |

### sys

| Package | Platform | What it does |
|---|---|---|
| `sys/memfd` | Linux | Anonymous memory files (`memfd_create`) mapped into the process, for sharing pages with another process such as a Wayland compositor. |
| `sys/pty` | Linux, macOS, Windows | Pseudo-terminals: `Open` a pty pair, `Start` an `exec.Cmd` on one as a session leader with the pty as its controlling terminal (or not: `Options.NoCtty`). Both return a `*Pty`: `Read` (ends with `io.EOF` on every system), `Write`, `Close`, `SetSize`, `Size`, `ForegroundPgrp`, `Canonical`, and `File` (**experimental**) on Linux and macOS. syscall only. Tested on Linux, on a Mac and on a Windows 11 PC. On Windows 10 1809 and later, built with Go 1.25 or later, `Start`, `SetSize` and `Size` use a pseudo console (ConPTY). Other systems return `ErrUnsupported`. Contributed from RadTerm. |
| `sys/term/lineedit` | Linux, macOS, Windows | **Experimental.** A line editor for terminals, as GNU readline: emacs keys, moves by grapheme cluster, words by UAX 29, kill and yank, undo, history (`History`, a file several programs may share) with Ctrl+R and Ctrl+S search, Tab completion with descriptions, multiline input (`NeedMore` for REPLs), bracketed paste, output above the prompt from other goroutines (`Writer`), cancel by context or `Close`, Ctrl+Z on Unix, and plain lines when the input is not a terminal. Asks the terminal for mode 2027 to pick the width model. New in 0.3; the Windows console has not been checked since the resize fix. |
| `sys/term/progress` | Linux, macOS, Windows | **Experimental.** Progress bars and spinners: redrawn in place at the bottom of a terminal with counts, bytes, rate and ETA, finished bars left as lines, output above the bars from other goroutines (`Writer`), resize, ASCII for the Linux console; a few plain lines when the output is a pipe or file. New in 0.3; the Windows console has not been checked since the resize fix. |
| `sys/dbus` | Unix | D-Bus for the session and system buses. `Client` runs a reader goroutine: concurrent `Call`s, `Subscribe` to signals (following a well-known sender to its current owner), `Export` objects with methods, properties (`Get`/`GetAll`/`Set`, `PropertiesChanged`) and generated introspection, `RequestName`. File descriptors (type `h`) pass as `*os.File`. Values of any type map to a fixed table of Go types (no reflection); `Conn`, `Msg` and `Decoder` are the lower layer. |
| `sys/portal` | Unix | **Experimental** (run against KDE, GNOME and GTK portals; global shortcuts not yet delivered on a real desktop). XDG desktop portal client: native file open/save/folder dialogs, appearance settings (dark mode, accent colour, contrast) with change notifications, OpenURI (URIs and local files by descriptor), GlobalShortcuts sessions, Background (run in background, autostart), Inhibit, Print, Screenshot and PickColor (eyedropper), NetworkMonitor and PowerProfileMonitor. `Bus` gives the connection for anything else. |
| `sys/dirs` | All | Standard directories: the whole XDG Base Directory specification (config, data, state, cache, runtime, the XDG_*_DIRS search lists, rules for invalid values), user folders from `user-dirs.dirs` (Desktop, Documents, Downloads, ...), macOS and Windows equivalents, and per-application helpers that add the name and search the lists (`FindConfig`). Only what the standard library lacks; `os.UserConfigDir` and `os.UserCacheDir` agree with it. `Compare` tells whether two paths name one folder or one lies inside the other, links followed and letter case judged by the disk, also for paths that do not exist yet. |
| `sys/fswatch` | Unix, Windows, others by polling | Watches files and directories for create, write, remove, rename and chmod. inotify on Linux (exact events, rename pairs, overflow reported); on macOS and the BSDs kqueue wakes a listing comparison, which also runs on a timer as the polling backend anywhere; on Windows ReadDirectoryChangesW does so (removable and optical drives are polled). Recursive watches. The kqueue backend is tested on macOS; on the BSDs it only compiles; the Windows backend's tests pass on GitHub runners and have passed on a real Windows 11 x64 PC (0.3). |
| `sys/keyring` | Unix, macOS, Windows | Secret Service client (GNOME Keyring, KWallet, KeePassXC): store, find and delete secrets by attributes, with `SetPassword`/`GetPassword` compatible with go-keyring and Python keyring. Secrets cross the bus encrypted (dh-ietf1024-sha256-aes128-cbc-pkcs7, plain only as libsecret's fallback or never with `RequireEncryption`); unlock and create prompts with dismissal and context timeouts; prompt results are accepted only from the service. On macOS, `Open` uses the login Keychain's generic passwords through Security.framework over `sys/ffi` (attributes limited to service and username; tested on macOS 27). On Windows it uses the Credential Manager's generic credentials; run on GitHub runners, and saving and deleting a secret was checked by a script on Windows 11. |
| `sys/ffi` | macOS, Linux amd64, arm64 and 386 (Linux experimental, needs `sys/ffi/dynlink`) | **Experimental.** Calls C functions in system libraries without cgo, and C calls Go through `NewCallback`. `Stub` is a C function to install as Objective-C method implementations: it returns replies set ahead of time per selector and records calls (retaining or copying object arguments) for Go to read later, optionally calling a notify function such as one that posts an event to wake an AppKit loop; that covers protocols like NSTextInputClient without C calling into Go. Live tests pass on macOS 27 on arm64, and on amd64 under Rosetta. |
| `sys/ffi/dynlink` | Linux amd64, arm64 and 386 | **Experimental.** EXPERIMENTAL, WORK IN PROGRESS. Dynamic loader hook so `sys/ffi` can call C on Linux (for libvulkan.so.1); import it from GPU binaries only. |
| `sys/objc` | macOS | **Experimental.** Objective-C on top of `sys/ffi`: classes, selectors, `Send` with typed results (integers, BOOL, doubles, NSPoint/NSSize/NSRect), NSString/NSData/NSURL/NSArray helpers, autorelease pools, frameworks opened by name, C functions and globals (`CallFunc`, `Global`). Callback-free patterns: `Collector` (an NSMutableArray as the target or observer, `addObject:` as the selector, drained by the program) and `NoopBlock` for APIs that insist on a completion block. |
| `sys/notify` | Linux/BSD, macOS, Windows | Desktop notifications: title, body, icon or image, buttons, urgency, timeout, sound, category, replacing and withdrawing by ID, and an `Events` channel of clicks (with Wayland activation tokens) and closes. freedesktop.org Notifications (KDE, GNOME, dunst, mako), the Notification portal in Flatpak/Snap, UserNotifications in a macOS app bundle and AppleScript otherwise; on Windows a notification area balloon (shown as a toast on Windows 10 and 11; one at a time, no buttons, no AppUserModelID needed); a WinRT toast was tried by hand on Windows 11, the balloon was not. On KDE Plasma a click on a button and on the body, and dismissing, were tried by hand (0.2), and on macOS clicks on both (0.7.1). The portal and balloon backends and `StartOnClick` are **experimental**. |
| `sys/tray` | Linux/BSD, macOS, Windows | System tray icon with a menu: StatusNotifierItem with a com.canonical.dbusmenu menu (submenus, checkboxes and radio groups that toggle themselves, icons, disabled and hidden items), theme icons or images, tooltip, attention state, activate/secondary/scroll callbacks, re-registration when the panel restarts; NSStatusItem on macOS (callbacks through `Poll` on the main thread); Shell_NotifyIconW on Windows (image or resource icons, tooltip, popup menu, re-added when Explorer restarts), tried by hand on KDE Plasma and Windows 11. `Status`, the attention icon and `Options.OnScroll` are **experimental**. New in 0.7: `Options.WaitForHost` (**experimental**, Linux and Windows) waits for the panel or taskbar, as at login. |
| `sys/launcher` | Linux/BSD, macOS, Windows | Count badge, progress bar and urgent flag on the app's own icon: the Unity LauncherEntry signal on the session bus (KDE Plasma, Ubuntu's dock, Dash to Dock, Plank), received as sent by the code of Plasma 5.27's task manager and Ubuntu's dock; ITaskbarList3 progress and a drawn overlay icon plus `FlashWindowEx` on Windows, and the dock tile's badge, a drawn progress bar and `requestUserAttention:` on macOS. Looked at on screen on macOS (the Dock) and Windows 11 (count and bar). |
| `sys/mpris` | Linux/BSD | Media player remote control (MPRIS 2.2): media keys, GNOME/KDE media controls, lock screens and playerctl drive the program through `On…` callbacks (play, pause, next, previous, stop, seek, set position, open URI, volume, shuffle, repeat, raise, quit); setters report status, track metadata, position (`Seeked` signal), volume, shuffle and repeat. Capabilities follow the callbacks set. No TrackList or Playlists interfaces; rate fixed at 1. Tried with playerctl 2.4.1, KDE Plasma 5.27's MPRIS engine and GNOME Shell 46's media controls. |
| `sys/dbusapp` | Linux/BSD | **Experimental.** Serves `org.freedesktop.Application`, so that the desktop starts the program, opens files with it and runs its actions over D-Bus (`DBusActivatable=true` in the desktop entry): `Serve` claims the program's ID and calls `OnActivate`, `OnOpen` or `OnAction` with the activation token that brings its window to the front. New in 1.3. |
| `sys/nowplaying` | Linux/BSD, Windows, macOS | **Experimental.** One API for the system's media controls: the program reports the current track (title, artists, album, length, cover from a URL or image bytes), status, position, shuffle and repeat, and gets play, pause, toggle, stop, next, previous, seek, jump to a position, shuffle, repeat and raise through `On…` callbacks that run one at a time on one goroutine. MPRIS through `sys/mpris` on Linux and the BSDs, SystemMediaTransportControls on Windows (named by the Start Menu shortcut with `Options.DesktopEntry` as its AppUserModelID), MediaPlayer's Now Playing on macOS. One Session per process. Linux tested against an MPRIS client on a private bus; Windows and macOS tried by hand (0.3). |
| `sys/sound` | Linux/BSD, Windows, macOS | Play sound on the computer's output device: `Play` runs any `audio.Source` (a decoder of `media/mp3`, `media/opus`, `media/vorbis`, `media/flac`, `media/aac`, `media/ac3`, `media/alac`, `media/wav`, `media/wavpack` or `media/speex`, a filter, samples of your own) with pause, volume, exact seek, position and an end callback; `Open` gives a `Stream` to write samples to. Latency from 10 ms (macOS: 40 ms) to 2 s, a gap counter, a list of the devices with a watcher, a move to another device while it plays, and the sound goes on at the new default device when headphones are unplugged. The PulseAudio protocol on Linux and the BSDs (PipeWire serves it too), WASAPI on Windows, Audio Queues on macOS. `CaptureProgram` (experimental) takes the sound that one program plays: on Linux and macOS (14.2 or later, with the user's permission) away from the speakers, on Windows as a copy. Linux tested on real PulseAudio and PipeWire servers, Windows under Wine; the live test has passed on real Fedora, Windows 11 and macOS machines. |
| `sys/hotkey` | Linux/BSD, macOS, Windows | **Experimental.** Global shortcuts that work while another program has focus, written as "Ctrl+Alt+T": the GlobalShortcuts portal (the desktop may ask the user; `Bindings` says what was bound, `Configure` opens the settings), Carbon `RegisterEventHotKey` on macOS (events arrive by themselves in a program with radui windows, else through `HandleEvent`), `RegisterHotKey` on Windows (one hotkey tried by hand on Windows 11). Press and release events. |
| `sys/assoc` | Linux/BSD, macOS, Windows | URL schemes ("deep links") and file types: `Register` writes the desktop file, a shared-mime-info package for new extensions and the defaults in mimeapps.list (macOS: Launch Services; Windows: per-user classes in the registry, registration tested on GitHub's runners and tried by hand on Windows 11; `Default` and `IsDefault` have run there, `ShowDefaultAppsSettings` not); `Default`/`IsDefault` follow the mimeapps.list lookup order; `Open` opens a URL or file with its handler; `Targets` sorts launch arguments into URLs and files; `Receiver` collects macOS's get-URL and open-documents Apple events. |
| `sys/autostart` | Linux/BSD, macOS, Windows | Start at login: XDG autostart entries (hiding system-wide ones per user), the Background portal in a sandbox, launchd agents on macOS, the user's Run key on Windows (turning it on and off was checked by a script on Windows 11, starting at sign-in was not). `Enable`, `Disable`, `Enabled`. For supervised background processes, see `sys/service`. |
| `sys/elevate` | Linux, macOS, Windows | **Experimental.** Run a helper with administrator rights through the platform's own prompt (pkexec on Linux, UAC on Windows, Authorization Services on macOS) and talk to it over a framed JSON channel: `Start` returns a `Helper` whose `Call` sends one command at a time with progress reports; the helper calls `Serve` first in `main` with a fixed set of `Commands`. A helper in a location the user can change is refused (`ErrInsecurePath`); `Serve` refuses `GODEBUG`, resets the environment and (Linux, macOS) the resource limits, and exits when the caller goes away, after an idle timeout or a maximum lifetime. Tested with a stand-in pkexec and, on CI's elevated Windows runners, with real ShellExecuteEx, and on its macOS runners with the real Authorization Services. A person has answered the real prompt on Windows 11 and on KDE Plasma, where Cancel arrives as `ErrDenied`, and the macOS dialog (see the package documentation). |
| `sys/service` | Linux (systemd), macOS, Windows | **Experimental.** Background services. Run side: `Run` gives the service body a context cancelled on stop requests and a `Notifier` (sd_notify ready, status, watchdog and extend-timeout; the SCM dispatcher on Windows), SIGHUP reload, systemd and launchd socket activation (`InheritedSockets`; launchd new in 0.6), and `NewLogHandler`, a slog handler for journald (native protocol, sealed memfd for big entries) or the Windows Event Log. Manage side: `Install`, `Uninstall`, `Start`, `Stop`, `Reload` (new in 0.4), `Query` for user and system scope (systemd units over D-Bus, launchd agents and daemons, Windows services; a logon task for user scope on Windows, new in 0.6), and `RegisterBundled` for agents and daemons inside a macOS app bundle (SMAppService, new in 0.6). Never elevates (`ErrNeedsElevation`), touches only definitions it wrote, and refuses system services whose program others could change. On real machines a per-user service on a Mac has been tried, and the end-to-end tests of Windows User services and of sockets on macOS (both new in 0.6) have passed on a Windows 11 PC and a Mac. A bundled service has not been registered from a signed app yet. |
| `sys/fileop` | Linux, macOS, Windows | File manager style `Copy`, `Move` and `Remove` of files and folder trees: totals counted first and progress per chunk (`OnProgress`), cancellation that removes the partly written file, a `Resolution` when the destination exists (replace or merge, keep both as "name (2).ext", skip, cancel, optionally for all), duplicates when copying into the same folder, rename with a copy-and-delete fallback across file systems that keeps symbolic links, refuses special files (`ErrNotMovable`) and removes sources only once everything is copied (`ErrSourceChanged` keeps an edited one), files written to a temporary name and renamed into place, a replaced item of another type kept until the new one is complete (inside a merge or under a remembered answer a type change keeps both instead, so nothing the user was not asked about is removed), and `UniqueName`. Tested on Linux; the Windows and macOS cross-device fallback is unchecked. |
| `sys/atomicfile` | Linux, macOS, Windows | Crash-safe file replacement: `WriteFile(path, data, opt)` and a streaming `Create` with `Commit`/`Abort` write a temporary file in the same folder, sync it, rename it over the target (MoveFileEx with write-through on Windows) and sync the folder; the old file's mode (and owner where allowed) is kept, symbolic links are followed, and `Options.Backup` keeps a `name~` copy. `RenameNoReplace` (experimental) renames a file or folder only if nothing is at the new name, never overwriting. Tested on Linux, and by CI on Windows and macOS. |
| `sys/flock` | Linux/BSD, macOS, Windows | Advisory cross-process file locks on an `*os.File`: `Exclusive` or `Shared`, `Lock`, `TryLock` (`ErrLocked`), `LockContext` that waits until a context ends, and `Unlock`; flock(2) on Unix, LockFileEx on Windows. Tested on Linux, including between processes; Windows and macOS tested by CI. |
| `sys/trash` | Linux/BSD, macOS, Windows | `Move(ctx, path)` puts a file, folder or link in the Trash or Recycle Bin and never deletes: freedesktop.org Trash spec 1.0 (home trash, `$topdir/.Trash/$uid` and `.Trash-$uid`, exclusive `.trashinfo`, name collisions), `IFileOperation` with a check that refuses permanent deletion on Windows, `NSFileManager trashItemAtURL` on macOS; `ErrNoTrash` when the drive has none; inside Flatpak/Snap it goes through the `org.freedesktop.portal.Trash` portal (links not supported there). Tested on Linux (portal against a fake only); Windows and macOS have no tests in this package; both have been run on real machines (see the package documentation). |
| `sys/power` | Linux, macOS, Windows | Battery state (per battery and combined, charging state, time estimates; peripheral batteries skipped) from sysfs or IOKit, power saver mode, `Inhibit` idle or sleep (portal, org.freedesktop.ScreenSaver, logind with its descriptor, GNOME's session manager or PowerManagement.Inhibit for sleep; IOKit assertions), and `Watch` for sleeping, resumed (logind, or the wall clock jumping past the monotonic clock) and changed events (`Sleeping`, `Resumed` and the time slept are **experimental**: no real suspend has been tried). Linux compared with UPower over made-up supplies and tried with real logind, power-profiles-daemon, GNOME and PowerDevil inhibitors. On Windows GetSystemPowerStatus (one combined battery), power requests and WM_POWERBROADCAST; on Windows 11 and macOS the status and inhibitors agreed with the system's own tools, and on Windows 11 a change between charger and battery was seen. Other systems return `ErrUnsupported`. |
| `sys/netmon` | Linux, macOS/BSD, Windows | **Experimental** ("Online" does not mean the same on every system and has not been seen to turn false on a Mac). Network state: online, connectivity (local, limited, captive portal, full) and metered, with a `Changes` channel. NetworkMonitor portal or NetworkManager, else the routing table watched over netlink (tried against NetworkManager 1.46 and the portal on virtual links); on macOS and the BSDs the interfaces, watched over a routing socket; on Windows the Network List Manager, which never reports a captive portal (on Windows 11 and macOS the state agreed with the system's own tools, and going offline and back was tried by hand on Windows 11). |
| `sys/idle` | Linux/BSD, macOS, Windows | Time since the user's last input and screen lock state (Mutter IdleMonitor, the Wayland compositor's ext-idle-notify for `Watch`, org.freedesktop.ScreenSaver, logind; IOKit HIDIdleTime and the window server on macOS; GetLastInputInfo and session notifications on Windows), and `Watch(threshold)` for idle/back and lock/unlock events. Under Wayland only GNOME gives `Time`. Tried against headless KWin 5.27 and GNOME Shell 46; on Windows 11 and macOS idle time and lock state agreed with the system's own; lock, unlock and idle by hand on Windows 11, lock and unlock on macOS. |
| `sys/sandbox` | Linux | **Experimental.** Whether this program itself runs as a Flatpak or Snap app, not only a program started from one. |
| `sys/screenshot` | Linux/BSD, macOS, Windows | **Experimental** (no capture of the screen seen on a Mac). Still screenshots as `*image.RGBA`: `Screen`, `Area`, `Window` and `Monitors` over X11, GDI (per monitor DPI aware, `PrintWindow` for windows) and CoreGraphics (sRGB, the Screen Recording permission with `HasPermission`/`RequestPermission`, own windows without it), the xdg Screenshot portal on Wayland, and `Pick` for the desktop's own picker (portal, `screencapture -i`). Image files from other processes are size-checked before decoding. On Windows 11 monitors and a window capture were checked; on macOS monitors only. |
| `sys/serial` | Linux, macOS, Windows | Serial ports: `Open` with baud rate, data bits, parity, stop bits and RTS/CTS flow control; `Read` with a read timeout (`ErrTimeout`), DTR and RTS lines, CTS/DSR/RI/DCD status, RS-485 transmit enable by the driver where it has one (**experimental**), break, drain (**experimental**) and buffer flushes; `Ports` lists the machine's ports. termios through the runtime poller on Linux and macOS, overlapped Win32 comm I/O on Windows. Tested against pseudo-terminals on Linux and against real hardware on Windows (RS-232, 4800 7E1); the macOS backend has run on a Mac against pseudo-terminals only. |
| `sys/win32` | Windows | **Experimental.** Win32 API without cgo for windowing toolkits and desktop apps: windows, classes and the message loop (`NewWndProc`), input, per-monitor DPI, GDI DIB sections and layered windows, IMM32 input method contexts, DWM attributes, clipboard text, registry values, common file dialogs, notification area icons and popup menus. DLLs load from System32 only; missing functions return `ErrProcNotFound`. Types and constants build on every platform. Cross-compiled for amd64, arm64 and 386 and run under Wine 9; its tests, also as 386, passed on a real Windows 11 Arm PC (0.2). |
| `sys/msix` | Windows | **Experimental.** Packaged (MSIX, Store) apps: the package this program runs in, whether its writes to AppData are redirected (found by writing a file, as a program started by a packaged app inherits it), and an installed package and its execution aliases by family name. New in 0.7. |
| `sys/winname` | all | **Experimental.** Whether Windows would keep a file's name as written, and which names collide there. |
| `sys/appctl` | Linux/BSD, macOS, Windows | **Experimental.** Ask another running program to quit, as its Quit command would (macOS; on Windows as the Restart Manager does, hidden windows too), or to come to the front (macOS; KDE Plasma through a KWin script). New in 0.7. |
| `sys/proc` | Linux, macOS, Windows | Lists processes, starts, stops and ends whole process trees, and starts a program that outlives this one, reporting an early failure (`StartDetached`). Experimental: `Ancestors`, `End` (only the process that the caller saw), `EndTree` and `WaitExit` (they take a bare PID), `CleanEnviron` (the environment without what the AppImage runtime set) and `Holders` (who has a file or folder in use; Linux, macOS). |
| `sys/shellenv` | Linux/BSD, macOS, Windows | **Experimental.** The environment of the user's login shell, so a program started from the desktop finds the same commands as a terminal (on Windows, the process's own). On Linux, `SessionEnviron` gives a program started over ssh or by a service the graphical session's variables (new in 0.7). |
| `sys/sysinfo` | Linux, macOS, Windows | System-wide statistics (CPU, memory, load, disk and network traffic) and the identity of the system and machine; temperatures and fans (**experimental**, Linux). Compared with the system's own tools on Linux, Windows 11 and macOS. |
| `sys/term` | Linux, macOS, Windows | The terminal of a command-line program: detection, raw mode, size and its changes, colour support, password input. |
| `sys/volume` | Linux, macOS, Windows | Mounted volumes and free space, mounting and ejecting removable drives (Linux; `Eject` is **experimental**: no physical drive tried), and changes as they happen (`Watch` is **experimental**: never seen to report one on Windows). Compared with the system's own tools on Linux, Windows 11 and macOS. |
| `sys/recent` | Linux/BSD, macOS, Windows | **Experimental.** The desktop's list of recently used files, and an app's own "Open Recent" list. Shared on Linux with GTK and KDE; the live test has not run on Windows or macOS. |
| `sys/mimeinfo` | Linux/BSD, macOS, Windows | The type of a file as the desktop sees it (shared-mime-info, the registry, Uniform Type Identifiers), with descriptions and icon names. Agrees with GIO on Linux, and for common types with the system on Windows 11 and macOS. |
| `sys/icontheme` | Linux/BSD | Finds icons by name in the freedesktop.org icon theme, choosing sizes as GTK and KDE do, and names the theme the user chose. Compared with GTK 4.14 over every Adwaita and Breeze icon and with KDE Frameworks 5.115 over Breeze. |
| `sys/thumbnail` | Linux/BSD, macOS, Windows | The freedesktop.org shared thumbnail cache (a private one on macOS and Windows), and making thumbnails. Shared on Linux with Tumbler, KDE's previews and GIO; the macOS and Windows cache has run on GitHub's machines only. |

### app

Building blocks for desktop applications.

| Package | What it does |
|---|---|
| `app/build` | A Makefile replacement written in Go: a `build.go` (`//go:build ignore`) describes a step graph and runs with `go run build.go [flags] [step...]`. `Builder.App` sets up a desktop program in one call (check, cross-builds, `.app` and its zip, AppImages, Flatpak manifest and optionally the `.flatpak`, archives, `SHA256SUMS`, optional signed Forgejo, Gitea or GitHub release; publishing to GitHub is **experimental**), for one program or several. Signing hooks for macOS (`CodeSign`: codesign and notarytool) and Windows (**experimental**). Single `Step` type for custom steps: go build target matrix (`CGO_ENABLED=0`), test, vet per target, generate, gofmt, commands, packaging through `app/pack`, minisign. Version from `git describe`, dates from the last commit (reproducible); parallel runs (`-j`), content-hash cache, typed `-Dname=value` options, quiet output with live progress and logs only on failure, `-n` dry run, `-l` listing. |
| `app/cli` | (**experimental**) Command-line programs on the standard `flag` package: a tree of commands whose flags are `flag.FlagSet`s, GNU-style flags after arguments and grouped short flags (a small pre-pass, checked against `flag` by a differential fuzz test; `GoFlag` syntax gives flag's exact rules), global flags, environment variable fallbacks, generated help, "did you mean", `Split` for REPL lines, exit codes; shell completion for bash (3.2 and later), zsh, fish and PowerShell through one `__complete` callback, with `Choice` and `Completer` for flag values. New in 0.3. |
| `app/crash` | Crash capture for GUI programs: `Init` copies the runtime's output for unrecovered panics and fatal errors in any goroutine to a per-run file in the state folder (`runtime/debug.SetCrashOutput`); on the next start `Pending` returns `Report`s with the stack, panic value (`crash.Go`), build info, version, OS/arch, uptime and the last log lines from a `slog.Handler` that keeps them on disk. Home folder paths redacted; no network code. A running second copy's file is left alone (flock / unshared handle). |
| `app/instance` | Single instance per user: the first launch holds an flock and listens on a Unix socket in the runtime directory; later launches send their arguments, working directory and activation token (`Start` does it in one call) and can get a reply, which also makes a command-line remote control (`Call`). A crash never leaves a stale lock. On Windows from 0.4 on, where a later launch also lets the running one bring its window to the front. |
| `app/settings` | Typed, persistent application settings: `Open[T]` loads a Go struct from defaults, system files, the user's TOML file and optional environment variables; `Update` saves only the changed keys after a short delay, atomically (`sys/atomicfile`) and under a `sys/flock` lock so two processes keep each other's changes; `OnChange` reports changes, including outside edits with `Options.Watch` (`sys/fswatch`); schema versions with a `Migrate` hook; a damaged file is kept as `.corrupt` and the defaults used. Tested on Linux, and on Windows and macOS on GitHub's runners; the macOS tests have also passed on a real Mac (Apple silicon, macOS 27). |
| `app/undo` | Undo and redo stacks: commands with `Do` and `Undo`, nested groups that can be taken back, merging, limits on steps and memory, and a marker for the saved state. |
| `app/install` | (**experimental**) Per-user install without administrator rights: `Install` copies the program (on Linux the AppImage this process runs from, or the program plus `Files` from a tarball) to `~/.local/share/<ID>`, writes a desktop file, hicolor icons and an optional `~/.local/bin` link, and registers file types through `sys/assoc`; `Find` reads the install record, `Uninstall` removes only what the record lists that still has the content Install wrote, and only folders Install created; `Relaunch` starts the installed copy. On Windows: `%LOCALAPPDATA%\Programs\<Name>`, Start Menu and Desktop shortcuts (`IShellLinkW`, AppUserModelID = app ID) and an HKCU "Installed apps" entry; a running copy is moved aside. On macOS: the bundle moves to `/Applications` or `~/Applications`, and Uninstall moves it to the Trash. Refuses to run elevated (`ErrElevated`) and under Flatpak, Snap, a system package, Program Files or WindowsApps (`ErrManaged`). |
| `app/install/setup` | (**experimental**, Windows) The program inside the setup programs that `app/build`'s `Builder.WindowsInstaller` makes, and the `uninstall.exe` beside the installed program: one task dialog, or `--silent` with exit codes. For the user who runs it, or for every user of the computer with administrator rights (`WindowsInstallerOptions.AllUsers`). Programs do not import it. |
| `app/update` | Auto-update from a minisign-signed JSON manifest: `Check` finds a newer version for this OS/arch, `Install` downloads it (or a bsdiff/zstd patch against the installed file, falling back to the full file), verifies SHA-256s (again at `Apply`, so a staged file changed after download is refused), and swaps the executable, AppImage or `.app` bundle in with a rename; legacy (non-prehashed) minisign signatures only with `AllowLegacySignature`; `Restart` execs the new one. Release side: `SignManifest`, `HashFile`, `MakePatch`. Refuses under Flatpak/Snap. To only say that a newer version is out, `Forge` reads a repository's newest release on GitHub, Forgejo or Gitea (unsigned, never installed; Experimental). |
| `app/pack` | Packaging from any OS, from one `App` description: macOS `.app` bundles (`Info.plist` with URL schemes, document types and exported/imported UTIs from the same `assoc.Types` used on Linux, icon, resources, agent apps), universal Mach-O binaries (`Universal`, like `lipo -create`), `.icns` icons from PNGs, AppImages (AppDir + type 2 runtime + SquashFS, update information), Flatpak manifests for prebuilt binaries, further programs and extra files beside the main one, and the desktop entry and AppStream metainfo they carry. New in 0.7: `App.AdHocSign` (**experimental**) signs a `.app` ad hoc on any system. |
| `app/cron` | **Experimental.** Cron expressions (crontab(5), with seconds and `@every`) and a scheduler with overlap and catch-up policies. |
| `app/logging` | For `log/slog`: a log file that rotates itself and a coloured handler for terminals. |

### storage

| Package | What it does |
|---|---|
| `storage/filesync` | **Experimental.** Two-way sync of two local folders, made to lose nothing: three-way comparison with the last sync (a storage/kv state file), conflict copies, renames that change only case or accents, a dry run (`Plan`, `Apply`), a stop when many files would be deleted or replaced, or when a folder is suddenly empty or is another one (each has a marker, so an older copy of a drive is noticed), old versions kept for 30 days, and recovery after a crash or power cut. Files are moved aside and read again before they are replaced or deleted; links and special files are left alone. SFTP and WebDAV are planned. |
| `storage/kv` | Embedded single-file key-value store. Named buckets of ordered keys in copy-on-write B+trees, snapshot read transactions alongside one write transaction, atomic and durable commits through two checksummed meta pages, overflow pages for large values, cursors and range scans, file locking (flock on Unix, LockFileEx on Windows), `Check` for the whole file. |
| `storage/kv/table` | **Experimental.** Typed records in a `storage/kv` bucket with secondary indexes, updated in the same transaction. |
| `storage/lru` | In-memory caches: `Cache` (safe for concurrent use) and `Unlocked`, with LRU, ARC or S3-FIFO eviction, an optional cost bound (LRU), per-entry TTL, an `OnEvict` callback run outside the lock, and `GetOrLoad`, which loads each missing key once however many callers wait for it. |

### internal

`internal/rtable`, `internal/ucd` and `internal/utf8g` are the range tables,
Unicode Character Database reader and UTF-8 helpers the `unicode` packages
share. `internal/sketch` holds the API sketches listed under
[Packages](#packages). `internal/interop` holds two Python reference servers used only for
interop testing (see [Testing](#testing)).

## Examples

### URLs, domains and sites

```go
u, err := url.Parse("HTTP://EXAMPLE.com:80/a/../b c?q=1#top")
fmt.Println(u)            // http://example.com/b%20c?q=1#top
fmt.Println(u.Origin())   // http://example.com
fmt.Println(u.Hostname()) // example.com

rel, _ := u.Resolve("../img/logo.png")
fmt.Println(rel) // http://example.com/img/logo.png

a, _ := idna.WHATWG.ToASCII("bücher.example")
fmt.Println(a) // xn--bcher-kva.example

site, _ := psl.RegistrableDomain("www.news.bbc.co.uk")
fmt.Println(site) // bbc.co.uk
```

### Regular expressions

Patterns and flags are JavaScript's. Offsets from `ExecUTF16` are UTF-16 code
units, as in a JavaScript engine; the `*String` helpers take UTF-8 and return
byte offsets. `AppendExecUTF16` is `ExecUTF16` that appends the group offsets
to a slice you pass, so a loop over matches can reuse one slice and not
allocate.

```go
re := regex.MustCompile(`(?<year>\d{4})-(?<month>\d{2})`, "u")
fmt.Println(re.FindStringSubmatch("released 2026-12")) // [2026-12 2026 12]

// Bound the work of a pattern you did not write.
evil := regex.MustCompile(`(a+)+$`, "")
evil.BacktrackLimit = 1_000_000
fmt.Println(evil.MatchString("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!")) // false, promptly
```

### Text encodings

```go
enc := textenc.Lookup("latin1") // a label, as in a Content-Type charset
fmt.Println(enc.Name())         // windows-1252
fmt.Println(enc.DecodeString([]byte{0x93, 'h', 'i', 0x94})) // “hi”

sjis, _ := textenc.Lookup("shift_jis").EncodeString("日本語", textenc.Fatal)
fmt.Printf("% x\n", sjis) // 93 fa 96 7b 8c ea
```

`Encoding.NewDecoder` gives a streaming decoder for input that arrives in
pieces, and `textenc.Decode` applies the standard's BOM sniffing first.

### Unicode

```go
s := "e\u0301 👨\u200d👩\u200d👧 שלום" // decomposed é, a ZWJ family, Hebrew
fmt.Println(strings.HasPrefix(norm.NFC.String(s), "\u00e9")) // true: composed to one code point
fmt.Println(segment.GraphemeCount(s))                         // 8
fmt.Println(width.String("日本語 ok"))                           // 9 terminal cells

for seg := range linebreak.Segments("The quick brown fox.\nNext line") {
	fmt.Printf("%q %v\n", seg.Text, seg.Mandatory)
}
// "The " false, "quick " false, "brown " false, "fox.\n" true, "Next " false, "line" true

text := "abc שלום 123"
res := bidi.Resolve(text, bidi.Auto)
for _, run := range res.VisualRuns(0, len(text)) { // one line, left to right on screen
	fmt.Println(run.Start, run.End, run.RTL())
}
// 0 4 false, 13 16 false, 4 13 true
```

### Fonts

```go
fonts := sysfont.Scan() // scans the font directories; call once and keep it
f, ok := sysfont.Match(fonts, sysfont.SansSerif(), 400, false)

data, _ := os.ReadFile(f.Path)
col, _ := sfnt.ParseCollection(data)
font, _ := col.Font(f.Index)

var o sfnt.Outline // reuse across glyphs
g := font.GlyphIndex('A')
font.LoadGlyph(g, &o) // MoveTo, LineTo, QuadTo, CubicTo in font units, y up
adv, _ := font.GlyphAdvance(g)
kern := font.Kern(g, font.GlyphIndex('V'))
```

`sfnt.ReadInfo` reads just a font's names and style from an `io.ReaderAt`,
which is what `sysfont.Scan` uses to get through hundreds of files quickly.

Shaping turns a run of text (one script, one direction) into glyphs:

```go
sf, _ := sfnt.Parse(data)
f := shape.NewFont(sf) // keep it: shaping plans are cached per font

for _, g := range shape.ShapeString(f, "office", nil) {
	// g.ID is the glyph, g.Cluster the byte offset of the text it came
	// from; advances and offsets are in font units.
	fmt.Println(g.ID, g.Cluster, g.XAdvance, g.XOffset, g.YOffset)
}

liga, _ := shape.ParseFeature("-liga") // HarfBuzz syntax: "kern[3:5]=0", "aalt=2"
glyphs := shape.ShapeString(f, "مرحبا", &shape.Options{Features: []shape.Feature{liga}})
```

Script and direction are guessed from the text unless `Options` sets them;
right-to-left runs come back in visual order, as from HarfBuzz.

Colour glyphs (emoji, colour icon fonts) are painted through an interface
that mirrors HarfBuzz's `hb_paint_funcs_t`; the renderer supplies the
drawing:

```go
import fontcolor "git.radon.win/radon/radgo/radlib/font/color"

cf := fontcolor.New(sf) // keep it with the sfnt.Font
if cf.IsColorGlyph(g) {
	opt := &fontcolor.PaintOptions{Palette: 0, Foreground: textColor, PPEM: 32}
	cf.Paint(g, myPainter, opt)   // COLR first, then sbix/CBDT bitmaps
	ext, _ := cf.Extents(g, opt)  // ink box in font units, y up
	_ = ext
}
png := cf.PNG(g, 64) // raw PNG from the best bitmap strike, or nil
```

`Painter` gets transforms, glyph and rectangle clips, solid colours,
gradients (with a `ColorLine` to read stops from), groups with a
`CompositeMode`, and PNG `Image`s. `ReduceLinearAnchors` and
`NormalizeColorLine` do the COLRv1 gradient geometry most renderers need.

### Colour management

```go
img, info, _ := jpegmeta.Decode(f)
img, err := icc.ToSRGB(img, info.ICC) // no-op when the file has no profile
```

`image/webp` and `image/apng` report their embedded profiles the same
way. For other conversions, build a transform once and reuse it:

```go
src, _ := icc.Parse(profileBytes)
t, _ := icc.NewTransform(src, icc.SRGB(), icc.Perceptual, icc.BlackPointCompensation)
t.Bytes(dst, src8)    // packed 8-bit pixels (RGB, CMYK, grey...)
t.Words(dst16, src16) // 16-bit
t.Float(out, in)      // float64: device 0..1, Lab in real units, XYZ with Y=1
rgb, _ := t.Image(img)  // any image.Image, rows spread over GOMAXPROCS
```

`Float` follows LittleCMS's floating-point path. `Bytes` and `Words`
precompute tables (curves, and a 33³ or 17⁴ grid for LUT profiles); a
matrix profile to sRGB runs at about 17 ns a pixel.

### Decompression

```go
switch resp.Header.Get("Content-Encoding") {
case "br":
	body = brotli.NewReader(body)
case "zstd":
	body = zstd.NewReader(body)
}

// Serving: compress a response body, flushing as the handler does.
bw, _ := brotli.NewWriter(w, &brotli.WriterOptions{Quality: 5})
bw.Write(page)
bw.Flush()
bw.Close()

// zstd with a dictionary trained on similar small payloads.
raw, _ := zstd.BuildDict(samples, &zstd.DictOptions{Size: 16 << 10})
dict, _ := zstd.ParseDict(raw) // raw is also the file zstd --train would write
small, _ := zstd.Encode(msg, &zstd.WriterOptions{Level: 9, Dict: dict})
back, _ := zstd.DecodeDict(small, dict)
```

### Compression and archives

```go
// .xz with an x86 branch filter, the way xz --x86 does it.
w, _ := xz.NewWriter(out, &xz.WriterOptions{Level: 6, BCJ: bcj.X86})
io.Copy(w, in)
w.Close()

// LZ4 frames the lz4 tool reads; level 9 is LZ4HC-style.
frame, _ := lz4.Encode(data, &lz4.WriterOptions{Level: 9})

// A ZIP entry encrypted with AES-256, then read back.
zw := zip.NewWriter(f)
ew, _ := zipx.CreateEncrypted(zw, &zip.FileHeader{Name: "secret.txt", Method: zip.Deflate}, "pa55")
ew.Write(secret)
ew.Close()
zw.Close()
rc, _ := zipx.Open(zr.File[0], "pa55") // also Deflate64, bzip2, LZMA, zstd, xz, PPMd

// 7z, including solid and encrypted archives.
r, _ := sevenzip.OpenReader("photos.7z", password)
for _, f := range r.File {
	rc, _ := f.Open() // in order: a solid folder is decoded once
	_ = rc
}

// Write a 7z of a directory, encrypted with its file names hidden.
out, _ := os.Create("backup.7z")
zw, _ := sevenzip.NewWriter(out, &sevenzip.WriterOptions{Password: pw, EncryptHeader: true})
zw.AddFS(os.DirFS("docs"))
zw.Close()
out.Close()

// Random access into a big compressed file.
f, _ := os.Open("dump.xz") // or a seekable .zst with zstd.NewSeekableReader
fi, _ := f.Stat()
sr, _ := xz.NewSeekableReader(f, fi.Size())
sr.ReadAt(buf, 1<<30) // decodes only the block holding that offset

// Unpack anything into a directory, refusing paths and links that escape.
err := extract.File("out/", "download.tar.xz", &extract.Options{MaxBytes: 10 << 30})
```

### PDF text

```go
r, err := pdf.OpenFile("paper.pdf", &pdf.Options{Password: pw}) // Password only when encrypted
if err != nil { ... }
defer r.Close()
fmt.Println(pdf.TextString(r.Info()["Title"]))
for _, p := range r.Pages() {
	text, _ := p.Text()   // reading order
	chars, _ := p.Chars() // boxes for search highlights, in points from the top left
	...
}
```

### Markdown

```go
html := markdown.ToHTML(src, nil) // GFM; &markdown.CommonMark for plain

doc := markdown.Parse(src, nil)
doc.Walk(func(n *markdown.Node, entering bool) bool {
	if entering && n.Kind == markdown.Heading {
		fmt.Println(n.Level, n.Text(), n.Line) // outline; src[n.Start:n.End] is its source
	}
	return true
})
```

### Spreadsheets

```go
wb, err := xlsx.OpenFile("report.xlsx", nil)
if err != nil { ... }
defer wb.Close()
rows, _ := wb.Sheets[0].ReadAll() // [][]string as Excel shows them

w := xlsx.NewWriter(f, nil)
s, _ := w.NewSheet("Sales")
s.WriteStyledRow(&xlsx.Style{Bold: true}, "Item", "Qty", "Price")
s.WriteRow("Apple", 3, xlsx.Styled{Value: 0.5, Style: &xlsx.Style{NumFormat: "$0.00"}})
s.WriteRow("Total", xlsx.Formula("SUM(B2:B2)"))
err = w.Close()
```

### QR codes

```go
c, err := qr.Encode("https://example.com", qr.M)
png.Encode(f, c.Image(8)) // or c.SVG(), or fmt.Print(c) in a terminal

r, err := qr.Decode(photo) // any image.Image
fmt.Println(r.Text)
```

### E-books

```go
b, err := epub.OpenFile("book.epub", nil)
defer b.Close()
text, _ := b.Text() // chapters in reading order; b.TOC, b.Cover, b.Items

w := epub.NewWriter(f, &epub.Metadata{Title: "Notes"})
w.AddMarkdown(src)
err = w.Close()
```

### OpenDocument

```go
d, err := odf.ReadTextFile("letter.odt", nil) // a *docx.Document
fmt.Print(d.Markdown(nil))

ss, err := odf.ReadSpreadsheetFile("budget.ods", nil)
rows := ss.Sheets[0].Strings() // as displayed
```

### RTF

```go
d, err := rtf.ReadFile("letter.rtf", nil) // a *docx.Document
fmt.Print(d.Markdown(nil))                 // or d.Text(), d.Write(f)
```

### Word documents

```go
d, err := docx.ReadFile("letter.docx", nil)
if err != nil { ... }
fmt.Print(d.Markdown(nil)) // or d.Text()

out := &docx.Document{Title: "Notes"}
out.Add(docx.Heading(1, "Today"), docx.Para(docx.Text("Ship "), docx.Bold("v0.1")))
err = out.Write(f)

err = docx.FromMarkdown(src, nil).Write(f) // Markdown export
```

### PDF writing

```go
w := pdf.NewWriter(f, &pdf.WriterOptions{Info: pdf.Info{Title: "Notes"}})
font, _ := w.LoadFont(ttf) // embedded as a subset; or w.StandardFont(pdf.Helvetica)
page := w.NewPage(pdf.A4)  // points, origin top left
page.Text(font, 12, 72, 72, "Hello")
w.AddOutline("Hello", pdf.Dest{Page: page})
err := w.Close()
```

### Search

```go
ix := fts.New(nil)
ix.Add(path, fts.Field{Name: "title", Text: title}, fts.Field{Name: "body", Text: body})

q := fts.ParseQuery(typed).PrefixLast(typed) // search as you type
for _, h := range ix.Search(q, &fts.SearchOptions{Limit: 20, Weights: map[string]float64{"title": 3}}) {
	snippet, marks := fts.Snippet(bodyOf(h.ID), ix.Highlight(q, "body", bodyOf(h.ID)), 120)
	...
}
ix.WriteTo(f) // and ix.ReadFrom(f) on the next start
```

### Sign-in

```go
// Desktop app: system browser, loopback redirect, PKCE.
p, _ := oidc.Discover(ctx, "https://accounts.example.com")
cfg := p.OAuth2Config(clientID, "", "", "openid", "email")
tok, err := cfg.AuthorizeLoopback(ctx, openBrowser, nil)
idt, err := p.Verifier(clientID).Verify(ctx, tok.IDToken)
client := cfg.Client(ctx, tok) // refreshes the access token as needed

// Your own tokens.
token, _ := jwt.Sign(myClaims, jose.EdDSA, privKey, nil)
_, err = (&jwt.Parser{Algorithms: []string{jose.EdDSA}, Key: pubKey, Audience: "app"}).Parse(token, &myClaims)

// Passkeys: BeginRegistration/FinishRegistration and BeginLogin/FinishLogin
// take and return the JSON the browser's WebAuthn API uses.
rp := &webauthn.RelyingParty{ID: "example.com", Origins: []string{"https://example.com"}}
opts, session, _ := rp.BeginLogin(nil)
cred, err := rp.FinishLogin(session, body, lookupCredential)
```

### Content sniffing

```go
mimesniff.Sniff(first1445Bytes, "", mimesniff.Options{}) // "image/png" for PNG bytes

mt, _ := mimesniff.ParseMIMEType(`Text/HTML; Charset="utf-8"`)
fmt.Println(mt.Essence(), mt) // text/html text/html;charset=utf-8
```

### SSH and SFTP

```go
conn, _ := net.Dial("tcp", "example.com:22")
known, _ := ssh.LoadKnownHosts(os.ExpandEnv("$HOME/.ssh/known_hosts"))
pem, _ := os.ReadFile(os.ExpandEnv("$HOME/.ssh/id_ed25519"))
key, _ := ssh.ParsePrivateKey(pem, nil) // pass a passphrase for an encrypted key

client, err := ssh.NewClient(conn, "example.com:22", &ssh.ClientConfig{
	User: "josh",
	Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
	HostKeyCallback: func(host string, _ net.Addr, k ssh.PublicKey) error {
		return known.Check(host, 22, k)
	},
})
defer client.Close()

// Run a command.
sess, _ := client.OpenSession()
sess.Exec("uname -a")
io.Copy(os.Stdout, sess)
status, _ := sess.Wait()

// Transfer a file.
ch, _ := client.OpenSession()
ch.Subsystem("sftp")
ftp, _ := sftp.NewClient(ch)
defer ftp.Close()
h, _ := ftp.Open("/etc/hostname", sftp.FlagRead, nil)
defer ftp.CloseHandle(h)
ftp.Download(h, 0, -1, os.Stdout)
```

Supported: key exchange `curve25519-sha256`, `ecdh-sha2-nistp256/384/521`,
`diffie-hellman-group14-sha256`, `group16-sha512` and `group14-sha1`;
ciphers `chacha20-poly1305@openssh.com`, `aes128/256-gcm@openssh.com` and
`aes128/192/256-ctr`; MACs `hmac-sha2-256/512` (plain and `-etm`) and
`hmac-sha1`; host keys and user keys Ed25519, ECDSA and RSA (`rsa-sha2-256`
and `-512`). Authentication is by public key, password,
keyboard-interactive or an agent (`ssh.DialAgent`). `ParsePrivateKey` reads
OpenSSH, PKCS#1, SEC1 and PKCS#8 keys, plain and encrypted. Host key checks
return `KeyUnknownError` or `KeyMismatchError` so a caller can prompt.

### HTTP/3

```go
pc, _ := net.Dial("udp", "example.com:443")
qc, err := quic.Dial(ctx, pc, &tls.Config{ServerName: "example.com", NextProtos: []string{"h3"}}, nil)
cc, err := http3.NewClientConn(ctx, qc)
defer cc.Close()

resp, err := cc.RoundTrip(ctx, &http3.Request{Fields: []http3.HeaderField{
	{Name: ":method", Value: "GET"}, {Name: ":scheme", Value: "https"},
	{Name: ":authority", Value: "example.com"}, {Name: ":path", Value: "/"},
	{Name: "user-agent", Value: "radlib-go"},
}})
defer resp.Body.Close()
fmt.Println(resp.Status)
io.Copy(os.Stdout, resp.Body)
```

The request is a list of fields in wire order, pseudo-headers first, so the
caller decides exactly what is sent and in what order.

### D-Bus

```go
bus, err := dbus.SessionClientContext(ctx) // or dbus.SystemClientContext(ctx)
defer bus.Close()
// a{sv} is map[string]any; see dbus.Decoder.Value for the whole table.
vs, err := bus.Call(ctx, "org.freedesktop.Notifications", "/org/freedesktop/Notifications",
	"org.freedesktop.Notifications", "GetCapabilities", "")
caps := vs[0].([]string)

stop, err := bus.Subscribe(ctx, dbus.Match{Sender: "org.freedesktop.login1",
	Iface: "org.freedesktop.login1.Manager", Member: "PrepareForSleep"},
	func(m *dbus.Message) { /* m.Values() */ })

bus.Export("/org/example/App", "org.example.App", &dbus.Interface{
	Methods: map[string]dbus.Method{"Ping": {In: "s", Out: "s",
		Call: func(_ *dbus.Message, args []any) ([]any, error) { return args, nil }}},
	Props: map[string]dbus.Prop{"Version": {Sig: "s", Get: func() any { return "1.0" }}},
})
bus.RequestName(ctx, "org.example.App", dbus.NameFlagDoNotQueue)
```

### Desktop portal

```go
p, err := portal.Open(ctx) // errors wrap ErrUnavailable and the D-Bus error
defer p.Close()
dark, _ := p.ColorScheme(ctx) // portal.Dark, portal.Light or portal.NoPreference
stop := p.WatchColorScheme(func(c portal.ColorScheme) { /* restyle */ })
res, err := p.OpenFile(ctx, &portal.FileOptions{
	Title:   "Open image",
	Filters: []portal.Filter{{Name: "Images", MIMEs: []string{"image/*"}}},
})
if err == portal.ErrCancelled { /* the user closed the dialog */ }
fmt.Println(res.Paths)
```

### Desktop integration

```go
// One instance; later launches hand over their arguments.
inst, err := instance.Start("org.example.App", os.Args[1:])
if errors.Is(err, instance.ErrRunning) {
	os.Exit(0)
}

// Notifications with a button.
n, _ := notify.New(ctx, &notify.Options{AppName: "Example", DesktopEntry: "org.example.App"})
id, _ := n.Send(ctx, notify.Notification{Title: "Done", Body: "report.pdf is ready",
	Actions: []notify.Action{{ID: "open", Label: "Open"}}})

// A tray icon.
t, _ := tray.New(ctx, &tray.Options{ID: "org.example.App", Icon: "mail-unread", Tooltip: "Example",
	Menu: []*tray.MenuItem{{Label: "Quit", OnClick: quit}}})

// A global shortcut, deep links, start at login.
hk, _ := hotkey.Register(ctx, nil, hotkey.Hotkey{ID: "show", Description: "Show", Keys: "Super+Shift+E"})
assoc.Register(ctx, assoc.App{ID: "org.example.App", Name: "Example"}, assoc.Types{Schemes: []string{"example"}})
autostart.Enable(ctx, autostart.App{ID: "org.example.App", Args: []string{"--minimized"}})

// System state.
st, _ := power.Read(ctx)          // st.OnBattery, st.Percent
release, _ := power.Inhibit(ctx, power.InhibitIdle, "Playing a video")
net, _ := netmon.Check(ctx)        // net.Online, net.Metered
away, _ := idle.Time(ctx)
```

### Shared memory

```go
f, err := memfd.Create("framebuffer", width*height*4)
defer f.Close()
copy(f.Data, pixels) // f.FD can be sent to another process, which maps the same pages
```

## Limits

Where an input could make the work or the stack grow without bound, the
package stops and returns an error instead.

- **`text/regex`** matches by backtracking, as JavaScript requires, so a
  pattern can take exponential time. It is bounded by default: each match
  attempt gets `DefaultBacktrackLimit` steps and each search
  `DefaultSearchLimit`, plus k per code unit of input, where k is the
  pattern's size in instructions clamped to 64..1024; past them `ExecUTF16`
  returns `ErrBacktrackLimit`. A positive `Regexp.BacktrackLimit` or
  `Regexp.SearchLimit` replaces a budget and a negative one turns it off
  (both negative, as a JavaScript engine needs, means unbounded). Before
  v0.5.0 a zero limit meant no limit. The worst case is about 1 s plus
  4 to 60 s per MB of hostile input, so set tighter limits where latency
  matters. A step is a backtrack, a loop iteration, 4 instructions run, 8
  characters scanned or compared, or 16 capture slots cleared or saved, so
  that bound holds for patterns with tens of thousands of groups too.
  `FindAllStringSubmatchIndex` stops (returning the matches so far) before
  its result passes `Regexp.ResultLimit` ints, by default
  `DefaultResultLimit` (4 Mi) plus, per code unit of input, the ints of one
  match up to `DefaultMaxResultPerUnit` (256): every match holds two ints
  per group, so a pattern with 65,536 groups would otherwise hold 1 MB per
  match; patterns with up to 127 groups are never cut short.
  The matcher is a bytecode machine
  whose backtrack stack lives on the heap, so it never recurses: millions of
  iterations of a repeated group such as `(?:a|b)*` work, as in V8. Past 16
  million backtrack entries (256 MB) `ExecUTF16` returns `ErrStackLimit`.
  Patterns nested more than 2000 deep, or compiling to more than 4 million
  instructions, are syntax errors; so are patterns with more than
  `DefaultMaxCaptureGroups` (65,536) capture groups or
  `DefaultMaxBackreferences` (65,536) backreferences, and those wrap
  `ErrTooLarge`. The `*String` helpers (`MatchString`,
  `FindString...`) report either limit silently as "no match", so they are
  unsafe as an allow or deny filter on untrusted patterns or input; use
  `ExecUTF16` and treat its error as a failure.
  `Regexp.SearchLimit` bounds the total work of one search across all start
  positions; `text/highlight` sets it so a pathological grammar pattern on a
  long line makes a token plain instead of stalling.
- **`image/jbig2`** refuses pictures over `Options.MaxPixels` (default 2²⁶ pixels) before allocating; bitmaps, tables and decoding steps count against bounds that grow with the picture's pixels (and the time also with the length of the data), so a small file cannot take more time or memory than a page of that size may.
- **`image/jpx`** refuses pictures over `Options.MaxPixels` (default 2²⁶ pixels) from the header; everything it keeps counts against `MaxMemory` (default 2 GiB, 1 GiB on 32-bit systems) before it is allocated, and coding passes, packets, precincts and tiles against `MaxWork` (default 128 steps for each sample and 1024 for each byte of data). `Decode` takes a context.
- **`image/avif`** refuses images over `Decoder.MaxPixels` (default 2²⁵ pixels, enough for 8K) before allocating, and `DecodeAll` refuses animations whose frames add up to more than `MaxTotalPixels` (default 2²⁷, 512 MB as NRGBA): AV1 can repeat a whole frame in three bytes. Grid tiles share decoders, so a grid of many tiny tiles costs no more memory than its output.
- **`image/jxl`** refuses pictures over `Decoder.MaxPixels` (default 2²⁵ pixels) before allocating, and animations whose frames, also hidden ones, add up to more than `MaxTotalPixels` (default 2²⁷); channels, patches, splines, tables, metadata and the scans of a packed JPEG have bounds of their own that grow with the pixels.
- **`font/woff`** refuses fonts whose decoded size is over the caller's
  limit (default 256 MB) before allocating, and WOFF2 files whose declared
  data is over 100 times the file size, as the reference decoder does.
- **`font/sfnt`** stops loading a composite glyph after 4096 components or
  262,144 segments, and a CFF charstring after 65,536 operators.
- **`font/shape`** uses HarfBuzz's limits: output of at most
  max(512 × input, 65,536) glyphs, an operation budget of 65,536 per input
  glyph (at least 524,288), and lookups nested at most 64 deep. Past a limit
  the result is whatever was shaped so far, never an error or a hang.
  Lookups are parsed on first use, and parsing stops after 8 subtable
  references per byte of the table (HarfBuzz's sanitizer budget), so lookups
  that share one long subtable array cannot multiply the work.
- **`font/color`** uses HarfBuzz's COLR limits: paint graphs nested at
  most 64 deep, at most 16,384 paint edges and a budget of 2^24 per glyph
  (a colour stop costs 16), with cycle detection on glyph and layer
  references. Glyphs without a clip box are only painted if a first pass
  shows they are bounded. At most 256 CBLC strikes and 8 `sbix` 'dupe'
  hops are followed.
- **`net/url`**, **`net/idna`**, **`net/psl`** and the **`unicode`** packages
  are linear in the input: megabyte data URLs, domains with a hundred
  thousand labels and thousands of combining marks on one character are all
  covered by tests.
- **`net/hpack`** and **`net/qpack`** take a maximum string or table size
  from the caller. **`image/sixel`** takes a maximum side. **`image/webp`**
  refuses canvases or frames over `Decoder.MaxPixels` (default 2^26), and
  `DecodeAll` refuses frames whose decoded bytes together exceed
  `Decoder.MaxTotalBytes` (default 512 MiB), with `ErrTooLarge`; it checks
  that a lossless stream can hold the prefix-code groups it declares before
  allocating them.
- **`image/apng`** and **`image/gifanim`** refuse canvases and frames over
  `Decoder.MaxPixels` (default 2^26), and `DecodeAll` refuses frames whose
  decoded bytes together exceed `Decoder.MaxTotalBytes` (default 512 MiB)
  with `ErrTooLarge`. A malformed APNG animation still gives the default
  image. **`image/exif`** keeps at most 4096
  tags and 64 MiB of decoded values (as held in memory), and looks at no more than 65,536
  directory entries; **`image/jpegmeta`** accepts ICC profiles up to
  64 MB, and `Decode` refuses frames of more than 2^26 pixels
  (a `Decoder` with `MaxPixels` set takes another limit) before `image/jpeg`
  allocates them.
- **`image/icc`** reads at most 100 tags, bounds every curve, CLUT and
  text record by the tag's size before allocating, refuses CLUTs over 15
  inputs, and stops black point detection after 4 nested profile links.
  Segmented curves are searched by binary search; curves whose breakpoints
  are out of order (which LittleCMS scans linearly) may have at most 64
  segments.
- **`compress/brotli`**, **`compress/zstd`**, **`compress/lzma`**,
  **`compress/xz`**, **`compress/lz4`** and **`compress/deflate64`** do not
  limit output size. `Decode` returns everything in memory; use
  `NewReader` and stop reading when you have enough, or `archive/extract`
  with `MaxBytes`. The LZMA decoder's dictionary grows with the output, so
  a header claiming a 4 GiB dictionary allocates nothing up front.
  **`compress/snappy`** rejects blocks whose header claims more than 22
  times their input (the format's maximum expansion) before allocating.
  **`compress/xz`**'s `NewSeekableReader` refuses files whose indexes list
  more than `DefaultMaxBlocks` (1,048,576) blocks, or that hold more than
  that many streams, with `ErrTooLarge` before reading the index
  (`NewSeekableReaderOptions` sets another limit; negative means none).
  Before v1.1.0 there was no limit.
- **`encoding/toml`**'s `Decoder.Decode` reads at most `DefaultMaxBytes`
  (32 MiB) and refuses longer input with `ErrTooLarge`
  (`Decoder.SetMaxBytes` sets another limit; negative means none). Before
  v1.1.0 it read without limit. `Parse` and `Unmarshal` take a byte slice
  the caller already holds and are not limited.
- **`crypto/pkcs12`** requires a MAC (`ErrNoMAC`; `DecodeOptions.AllowNoMAC`
  opts out) and refuses key derivations over 10,000,000 iterations each or
  2,000,000 for the whole file, and files with over 1024 bags
  (`ErrTooLarge`; `DecodeOptions` changes the limits). PBMAC1 files are
  rejected with `ErrUnsupported`.
- **`archive/sevenzip`** bounds every header count by the header's size,
  refuses headers declaring more than `DefaultMaxFiles` (262,144)
  entries, spending more than 1 KiB of header structures per allowed
  entry across files, names, folders, coders and streams (so at most
  `MaxFiles` x 1 KiB plus twice `MaxHeaderSize`: 384 MiB at the
  defaults, 192 MiB at `MaxFiles` 65,536), or unpacking to more
  than `DefaultMaxHeaderSize` (64 MiB) with `ErrTooLarge` (set both with
  `ReaderOptions`; `archive/extract` passes its `MaxFiles` down), caps
  folders at 32 coders, and refuses AES key derivations above 2^24 rounds
  (7-Zip uses 2^19).
- **`archive/extract`** never writes outside the destination: it checks
  names with `filepath.IsLocal`, creates files through `os.Root`, creates
  symlinks only when asked and only if they stay inside (and are not
  under another symlink), and copies hard-linked files rather than
  linking them. Total size and entry count are limited by default
  (`DefaultMaxBytes` 4 GiB, `DefaultMaxFiles` 65,536); zero options mean
  the defaults and only a negative value turns a limit off.
- **`sys/dbus`** reads messages whose body and header fields are each up
  to 1 MiB (`Conn.MaxMessage`; a larger one is skipped and the
  connection stays usable) and nests arrays, structs and variants at
  most 64 deep together; at most 253 descriptors per message.
- **`encoding/plist`** nests at most 512 deep, rejects reference cycles,
  and stops binary lists that expand to more than 64 objects per input
  byte (shared references).
- **`app/instance`** accepts messages up to 16 MB.

## Known gaps

- `font/sfnt`: `Font.Instance` varies TrueType (gvar) and CFF2 outlines,
  advances (HVAR, or gvar phantom points), side bearings, MVAR metrics and
  `Style`, but kerning, VVAR and `Subset` stay at the default instance; a
  font that declares more than 64 axes is treated as not variable. CFF2
  fonts cannot be subset, so `doc/pdf` cannot embed them, and `doc/pdf`'s
  `AddFont` refuses an instance other than the default one
  (`ErrUnsupported`). WOFF and WOFF2
  are unwrapped with `font/woff`.
- `font/shape`: of Apple's AAT tables only `morx` is read, and only in fonts
  without `GSUB` (Apple Color Emoji); features set for part of the text, and
  its language-dependent features, do not reach it. No `kerx`, `ankr` or `trak`, no unsafe-to-break flags. Variable fonts shape at an instance (`NewFont(sf.Instance(...))`),
  but vertical advances (VVAR) stay at the default instance and the draft
  FeatureVariations 1.1 lookup records are not read. Cross-stream `kern` subtables are
  ignored, and the PUA remapping for old Windows Arabic fonts (Simplified and
  Traditional Arabic) is missing.
- `font/color`: no `SVG ` table. Bitmaps are PNG only: uncompressed EBDT-style
  CBDT formats and `sbix` JPEG or TIFF are found but not painted, as in
  HarfBuzz.
- `unicode/linebreak`: Thai, Lao, Khmer and Myanmar break only at spaces and
  punctuation unless a `Dictionary` is given (`unicode/linebreak/dict`, which
  follows ICU 78). Other complex-context scripts (Tai Tham,
  Tai Le, New Tai Lue and the rest) have no dictionary, as in ICU.
- `net/quic` and `net/http3` are clients only. `net/qpack` never uses the
  dynamic table. `net/ssh` is a client only (it forwards ports but cannot serve SSH).
- `compress/deflate64` is a decoder only.
- Brotli quality 11 output is within about 2% of the reference encoder's
  (smaller on some inputs) at about the same speed; quality 10 is smaller
  than the reference's quality 10 but about half as fast. Shared Brotli dictionaries (`dcb`) are not
  supported; `dcz` (zstd) is.
- zstd level 19 output is about 1.5% larger than libzstd's. The zstd
  decoder runs at about 300 MB/s one-shot and 360-550 MB/s streaming on
  source text (libzstd about 1100 MB/s).
- The LZMA encoder runs at about 3 MB/s at level 6 (xz -6 about 3.2 MB/s
  on the same input).
- PPMd runs at about 10 MB/s at order 6 (7-Zip about 15 MB/s). ZIP PPMd's
  "freeze" restore method is not supported (7-Zip does not support it
  either), and a ZIP PPMd entry may ask for up to 256 MiB of model memory.
- The 7z writer needs an `io.WriteSeeker`. It does not write BCJ2, and
  non-solid archives allocate a new encoder per file (about 11 MB for
  LZMA2 level 6), which is slow for many small files.
- JPEG: the standard library's `image/jpeg` cannot decode arithmetic-coded
  or 12-bit files; `image/jpegmeta` reports them.
- `image/icc`: no named-colour profiles, no ICC v5. The 8-bit
  path for LUT profiles interpolates a precomputed grid, so it can differ
  from the exact result by a few levels (LittleCMS's own 8-bit path differs
  by more).
- `intl/datetime` formats the Gregorian calendar only (other `-u-ca`
  values resolve to `gregory`). There is no
  `Intl.Segmenter` (use `unicode/segment`) yet.
- `sys/notify`, `sys/tray` and `sys/hotkey` have automated tests against fake services (notification server, StatusNotifierWatcher and host, GlobalShortcuts); the icon and menu of `sys/tray` were also tried by hand, on KDE Plasma, macOS and Windows 11 (see its documentation). `sys/portal`, `sys/mpris`, `sys/power`, `sys/netmon` and `sys/idle` have been tried against the real Linux services and programs in a container (see each package), not on a real desktop or laptop. Of all these, `sys/notify` and `sys/tray` have been tried on a real KDE Plasma desktop, not on GNOME. What of their macOS backends has been tried on a Mac is said in each package's documentation. Of the Windows backends, those of `sys/notify` (toast only), `sys/tray`, `sys/hotkey`, `sys/power`, `sys/netmon`, `sys/idle`, `sys/keyring`, `sys/autostart`, `sys/fswatch` and `sys/pty` were each tried in part on a Windows 11 desktop (0.3).
- `app/pack` signs a `.app` bundle only ad hoc (`App.AdHocSign`); for a Developer ID signature and notarization use codesign and notarytool on a Mac; its tests check AppImages with unsquashfs and a stand-in runtime (`APPIMAGE_RUNTIME=... go test ./app/pack` uses the real one) and do not run flatpak-builder; both were tried by hand through `app/build`. `app/update` swaps a `.app` directory with two renames rather than one atomic exchange, and patches only single-file assets.
- macOS: `sys/notify` reports clicks only for a program in an `.app` bundle. Sleep and lock notifications need a run loop observer, so `sys/power`/`sys/idle` notice wake-ups and locks by polling.
- `sys/hotkey` on Linux needs the GlobalShortcuts portal (KDE Plasma 5.27+, GNOME 48+); there is no X11 grab fallback.

[The roadmap](../.agent/ROADMAP.md) tracks what comes next.

## Testing

```
go test ./...
go vet ./... && GOARCH=arm64 go vet ./... && GOOS=darwin go vet ./...
GOARCH=386 go test -short ./...
```

Everything is checked on linux/amd64, tested with `GOARCH=386 go test -short`, and vetted for arm64 and darwin. 32-bit and 64-bit targets are supported.
The 386 tests of `sys/ffi/dynlink` need 32-bit glibc with `/lib/ld-linux.so.2` (Debian/Ubuntu: `dpkg --add-architecture i386 && apt-get install libc6:i386`); without it they skip with that message.
`-race` needs cgo and is not used.

How each area was verified beyond its unit tests:

| Area | Checked against |
|---|---|
| `unicode/norm`, `segment`, `linebreak`, `bidi` | The official Unicode 18 conformance files, zero failures: NormalizationTest (403,420 checks), GraphemeBreakTest (853 cases), WordBreakTest (1,944), SentenceBreakTest (512), LineBreakTest (19,346), BidiTest (770,241) and BidiCharacterTest (91,707). Fuzzed, with tests for invalid UTF-8 and empty input. |
| `unicode/width` | No official conformance file exists for terminal widths. `Rune` is checked against every entry of EastAsianWidth.txt for Unicode 18 (357,226 code points: Wide and Fullwidth are 2 cells except seven Mn marks, nothing else is wider than 1); the rest is unit tests of the zero-width, emoji and cluster rules and a fuzz test. |
| `unicode/emoji`, `unicode/emoji/annotations` | The data against Unicode's emoji-test.txt and CLDR's JSON, at generation and in the tests. |
| `sys/dbus` | dbus-daemon's own validation of every value type in one message; GLib's encodings (`gdbus emit`) decoded; fuzzed decode/re-encode. `Client` against a private dbus-daemon: calls, errors, nested calls from handlers, properties, introspection, signals from an impostor with the same interface ignored, descriptors both ways. |
| `sys/notify`, `sys/tray`, `sys/hotkey`, `sys/power`, `sys/netmon`, `sys/idle` | Fake services on private session and system buses that check every argument the client sends (notification hints and image data, dbusmenu layouts, toggles and signals, GlobalShortcuts sessions and requests, logind inhibitor descriptors, NetworkManager and portal state) and drive the signals back. |
| `sys/mpris` | By hand against playerctl 2.4.1, Plasma 5.27 and GNOME Shell 46. In the tests, a controller on a private dbus-daemon reads every property of both interfaces, calls every method (stale track IDs, negative and past-the-end positions, int64 extremes in Seek, unsupported URI schemes, callback errors), sets the writable properties with valid and invalid values, and checks each PropertiesChanged and Seeked signal; capabilities with and without callbacks; name rules, taken names, Unique, shared and closed buses, one player to a connection, callbacks that refuse or set a value. Track ID to object path mapping fuzzed for validity and injectivity. |
| `sys/sound` | Real PulseAudio 16.1 and PipeWire 1.0.5 servers with a virtual device (`RADLIB_SOUND_SERVER=pulseaudio` or `pipewire`): what the device's monitor records equals the source sample for sample over a whole play, a pause, seeks, a gap and a drain; one program's sound is captured, its later streams too, and it gets its speakers back when the capturing program closes or is killed (PulseAudio 17.0 as well); the sound goes on after its device is removed and after the server is killed and started again; formats from 8 kHz mono to 384 kHz and 11 channels. The default tests run the Stream and Player on a fake device and the wire protocol against a fake server, which is also fuzzed. `RADLIB_SOUND_LIVE=1` plays a quiet tone on the computer's own device; `RADLIB_SOUND_LIVE=ear` is a check for a listener. Windows: the live test and 776 closes during a drain under Wine 9.0 (amd64); 386 and arm64 not run. The live test has also passed on real Fedora, Windows 11 and macOS machines. Played by ear, macOS was clean; on one Windows 11 PC short skips were heard, which PlaySound has there too. macOS: also against a stand-in library in C that follows the headers, and playback to the virtual devices of GitHub's Macs. `RADLIB_CAPTURE_LIVE=1` captures a program on macOS, where the system first asks for permission; it runs on GitHub's macOS 15 and 26. |
| `sys/assoc`, `sys/autostart`, `encoding/desktopentry` | Generated files pass `desktop-file-validate`; `xdg-mime query default` agrees with `Default`; `update-mime-database` compiles the MIME packages. Desktop entry parsing fuzzed for stable round trips. |
| `sys/service` | Units written by the package pass `systemd-analyze verify` (systemd 255); a fuzz test re-reads written units with a splitter modelled on systemd's `extract_first_word` to check that no field adds a line, directive, specifier or variable. The systemd D-Bus client against a fake `org.freedesktop.systemd1` on a private dbus-daemon; sd_notify, socket activation (re-executed test binary) and journald (datagram and sealed memfd) against test sockets; journald field encoding fuzzed; `launchctl list` parser and Windows ACL parser fuzzed; Windows structure sizes for 386, amd64 and arm64. Gated end-to-end tests (`RADLIB_SERVICE_E2E=1`) for real systemd, launchd and the SCM on the GitHub runners; on real machines a per-user service on a Mac was tried by hand, and the tests of Windows User services and of sockets on macOS have passed on a Windows 11 PC and a Mac. |
| `encoding/plist` | Python's `plistlib` reads what we write in both formats and we read what it writes back, for every value type (big unsigned integers, non-ASCII strings, dates, data, nesting); fuzzed decode/re-encode. |
| `encoding/vcard` | Evolution's libebook-contacts 3.52, Python vobject 0.9.13 and ical.js, property by property, on ez-vcard's sample exports (Android, iPhone, Outlook, Gmail, Lotus Notes, Thunderbird and others), the RFC 6350 property examples and hard cases; files written from them read back by libebook-contacts and vobject. Limits tested; fuzzed for no panics and stable write/re-read round trips. Not tried by importing into a phone. |
| `encoding/ics` | The RFC 5545 section 3.6.1 example and a hand-written planner export in unit tests; limits tested; fuzzed for no panics and stable write/re-read round trips, DURATION, RRULE and expansion. Against libical 3.0.17: the 164 .ics files of the Python icalendar library's tests (149 read, 15 malformed ones refused), its rewritten output read back by libical, libical's VTIMEZONEs for 312 zones, 12000 random rules (99 differ, where libical skips the first week of a WEEKLY rule). Also every RFC 5545 3.8.5.3 example, 400 random rules from python-dateutil (testdata), DST gaps and overlaps. RANGE=THISANDFUTURE against python recurring-ical-events 3.10.3 (7992 of 8000 random calendars agree, the others on purpose), and the .ics files in the tests of that library, ical.js, node-ical, golang-ical and go-ical. No files from a user's own accounts. Experimental: see the package documentation. |
| `encoding/feed` | Python feedparser 6.0.14 over its test documents (about 1,100) and about 90 feeds saved by gofeed and feed-rs, field by field; RFC 4287's examples; feedparser's and gofeed's date tables; OPML, both ways, against listparser's test files. JSON Feed against gofeed's expected results for two feeds only. Fuzzed. Not tried on feeds fetched live. |
| `app/instance` | Two real processes: the second hands over its arguments, directory and activation token and exits. |
| `app/crash` | Crashes in a child process on Linux (panics in goroutines, a fatal error, `crash.Go`); the same tests, and the Windows file claim, on GitHub's Windows and macOS machines. Neither has been tried on a real one. |
| `app/logging` | The `File` on Linux, with rotation by another `File` on the same path and concurrent writers in one process; on macOS and Windows on GitHub's machines only. The terminal handler's output format is the package's own. |
| `app/settings` | Unit tests on Linux, with two stores on one file and reloads through `sys/fswatch`; on Windows and macOS on GitHub's machines only. |
| `net/url`, `net/idna`, `net/mimesniff`, `net/psl` | Web Platform Tests `urltestdata`, setters and `toascii`; IdnaTestV2; the WPT MIME type tests; the PSL's own test list. |
| `text/textenc` | The standard's own `indexes.json` (`testdata/`): every single-byte table, every pointer of Big5, EUC-KR, GB18030, JIS X 0208 and 0212 decoded through each encoding that uses it, the encoders' choice of pointer for every code point, and all of GB18030's four-byte ranges. Vectors for the standard's error handling, round trips of every code point an encoder accepts, byte-at-a-time streaming equal to whole-buffer decoding; fuzzed. Data is CC BY 4.0 (WHATWG); see `text/textenc/NOTICE`. |
| `text/buffer` | Random edit, undo, redo, multi-edit and mark sequences against a byte-slice model with piece sizes from 3 bytes to 4 KiB, checking every read method, the tree's balance and totals, and old snapshots; fuzzed. |
| `text/ansi` | tmux 3.4, cell by cell: on 7,200 random strings the lines of `Wrap` and `Isolate` and the results of `Truncate` show the colours, attributes and links of the original, and leave none on; `Cut` gives the rows the terminal wraps to on 1,500; escape sequences are consumed as tmux consumes them (not its passthrough, which is documented). Widths are `unicode/width`'s. Fuzzed (`Width(Truncate(s, n)) <= n`, wrapped lines fit and keep the text). |
| `text/columns` | tmux 3.4: in 1,500 random tables (CJK, combining marks, colours, links, wrapping, cutting, right alignment) every column starts on one screen column, no line within `MaxWidth` wraps and the padding has no style. Plain ASCII tables equal text/tabwriter's. Unit tests of layouts and limits; small inputs with huge tables stop with `ErrTooLarge`; fuzzed (cut lines fit, no text is lost, output size bounded). |
| `sys/term/lineedit` | Scripted keys through a pseudo-terminal into a `text/vt` screen (Linux and macOS): the screen and the result are checked for each key, both width models, wrapping and resize, paste, output from another goroutine, history keys, Ctrl+R and Ctrl+S, Tab completion and its listing, Ctrl+C, Ctrl+D, timeout and `Close`; plain mode from a pipe; Ctrl+Z in a process of its own. History files: escapes round trip, two `History` values sharing a file, trimming; fuzzed `OpenHistory` on random files. tmux 3.4 beside GNU readline (bash 5.2 `read -e`), the same keys to both: the lines returned for editing, kill and yank, undo, history and search keys, wrapping and paste; the differences left are in the package doc. The Windows console path has no test; it was tried by hand on Windows 11 before the resize fix. |
| `sys/term/progress` | Live bars through a pseudo-terminal into a `text/vt` screen (Linux and macOS): counts, finished and failed lines above, removal, `Writer`, more bars than rows, resize; plain lines checked against a fake clock (interval, rate, ETA). Run in tmux 3.4 (lines above the bars, more bars than rows, resizes with output above, Ctrl+C); byte sizes equal `numfmt --to=iec-i` on 23,000 values except ties. The Windows console path has no test; it was tried by hand on Windows 11 before the resize fix. |
| `text/fuzzy` | Scores, spans and positions of every term kind (v2, v1, exact, boundary, prefix, suffix, equal) equal fzf v0.76.0's `algo` package in three schemes and both directions; `fzf --filter` result order equals `Rank` on 2,886 plain and 4,416 extended pattern, scheme and tie-break combinations (`conformance_test.go`; regenerate with `testdata/fzfgen`). Candidates whose folding differs from fzf's (accent folding beyond Latin, title-case letters) are skipped and counted. Matching, parsing and spans fuzzed. |
| `text/fts` | Scores equal SQLite FTS5's `bm25()` (unicode61, remove_diacritics 2) to 1e-9 on 61 queries over a generated corpus, before and after removing and re-adding documents and after a save/load round trip (`testdata/gen_fts5.py`). Query parser and loader fuzzed; every byte flip of a saved index is detected. 10,000 documents of 300 words search in 2-12 ms. |
| `text/semver` | node-semver 7.7.2 on our own corpus plus seeded mutations (`testdata/node/gen.mjs`): 2,863 versions parsed in each dialect (358 with 16 or more digits skipped), comparisons, increments and 3,922 range and version pairs, no differences; golang.org/x/mod/semver v0.22.0 on the GoModule dialect; the specification's regular expression on a list of valid and invalid versions. Parsers fuzzed. |
| `text/glob` | git 2.43.0 `check-ignore` on our own and random corpora: 43,639 pattern and name pairs (and the same rules through `Ignore`) and 1,677 paths in trees of `.gitignore` files, with the deciding rule; brace expansion against bash 5.2. No git test data is used (`testdata/NOTICE`). Fuzzed: braces against their expansions, `path.Match`, `Ignore`. |
| `text/editorconfig` | The EditorConfig core tests (`testdata/core-test`) except the command-line ones; behaviour beyond them follows editorconfig-core-py and editorconfig-vim except where the package doc says otherwise. |
| `text/diff` | GNU diffutils 3.10 `diff -u --minimal` and git 2.43.0 `diff --no-index --minimal` on 2,000 random file pairs: the same edit distance always, byte-identical output in 97% (the rest place an insertion elsewhere in a run of equal lines); GNU patch 2.7.6 on 20,000 random patches with offsets, fuzz and rejects, and 10,000 more with `-R`: the same results, output and `.rej` files. 600 of these cases are kept as golden files, so `go test` needs neither tool. Parsers and apply fuzzed. |
| `text/linkify` | The GFM mode by the GFM spec tests of `doc/markdown`; the default mode by the package's own tests; fuzzed for ordered, non-overlapping links. |
| `encoding/urilist` | Thunar 4.18, Nautilus 46.4 and Dolphin 23.08 under Xvfb: ten awkwardly named files copied and cut in each and read back, and the package's payloads pasted into each, which copied or moved the files (their captured clipboard data is in `testdata/filemanagers`). GLib 2.80 on generated input: `g_uri_list_extract_uris` on 20,000 lists with LF or CRLF lines (GLib's handling of a bare CR, a one-character line and a comment after a blank line is not followed), `g_filename_from_uri` on 30,000 URIs, and every URI `FileURI` writes for 20,255 paths read back to the path. Windows paths against the cases of Wine's shlwapi tests. Fuzzed round trips. |
| `encoding/uuid` | `NewV5` against the RFC 9562 Appendix A.4 example and Python 3.13's `uuid` for every predefined namespace; the layout of `NewV7` against the Appendix A.6 example. Run on Linux only; the package has no platform code. |
| `encoding/terminfo` | ncurses 6.4's `infocmp` on the entries a Debian system installs and on RadTerm's own entry; not ncurses 5 or another terminfo reader. |
| `encoding/jsonc` | JSONTestSuite (every `y_`, `n_` and `i_` case, in strict mode against encoding/json) and the 52 parse cases of microsoft/node-jsonc-parser; offset preservation and the streaming decoder fuzzed against `Standardize`. |
| `encoding/msgpack` | All 85 cases (233 encodings) of kawanet/msgpack-test-suite decoded, and re-encoded to the smallest listed encoding; struct mapping, limits, duplicate keys, streams; fuzzed round trips and stream-versus-buffer decoding. |
| `text/regex` | 600,000 random patterns and inputs compared with V8 and JavaScriptCore on syntax errors and match indices. The remaining differences are a V8 bug in `v`-mode case folding and JavaScriptCore accepting some invalid `v`-mode classes. The bytecode matcher that replaced the recursive one agrees with it on 1.7 million further random cases. `CompileOniguruma`: the 15,000 regular expressions of the 260 grammars in npm tm-grammars, 116,000 searches on source lines (half of them matching, chained from each match end so `\G` is exercised) against vscode-oniguruma 2.0.1 (Oniguruma 6.9.8), no differences apart from two Oniguruma bugs listed in `onig_diff_test.go`; 2 patterns use unsupported syntax (`\K`, absent operators). |
| `text/highlight` | Every sample file of the 260 grammars in npm tm-grammars (304 files, 44,290 lines in 242 grammars) tokenizes to the same tokens and scope stacks as vscode-textmate 9 with vscode-oniguruma; every token of those files styled by 10 themes from npm tm-themes (3.9 million characters) gets the same colours and font style as vscode-textmate's theme engine. The `Highlighter` is checked against full re-tokenizing after random edits; fuzzed. |
| `text/vt` | esctest: 413 of 640 tests pass, and 42 of the others fail in xterm itself or need one of its options; vttest: 732 of 1,176 pages as a real xterm 390 shows them, and all but for sequences that aren't supported; kitty 0.48.2's own tests: 689 of 738 screens and keys the same. Each difference is listed with its reason (`internal/vtsuite`). Sixel and iTerm2 pictures, the shell integration and most of reflow: tests of our own only |
| `text/spell` | Hunspell's own test suite (729 files; every word of its `.good` and `.wrong` lists, 1,453 words) checks and suggests exactly as libhunspell; 9,000 sampled and mutated words of the en_US, de_DE and ru_RU dictionaries give the same check results and 900 the same suggestion lists as libhunspell built without its time limits (`SPELL_NOLIMIT`, `testdata/oracle.cxx`). With Hunspell's real time limits, suggestions differ only where its clock cut a search short. Golden tests on two small dictionaries (UTF-8 and ISO 8859-1); fuzzed loading and suggesting. |
| `text/hyphen` | libhyphen's test suite (41 tests) and the 51 LibreOffice dictionaries Pyphen bundles, against libhyphen itself (`HYPHEN_ORACLE`, `testdata/horacle.c`): 96,000 dictionary words plus 20,000 random strings per dictionary give identical hyphenated words, hyphen vectors and replacements. TeX patterns: all 88 hyph-utf8 files against a direct implementation of Liang's algorithm (`HYPHEN_TEX`), 0 differences. Golden tests on small dictionaries written for the tests; fuzzed loading of both formats. |
| `intl/*` | Node 22 (ICU 78.3, CLDR 48.2) as the reference, with generator scripts in each package's `testdata`. Compared and equal: 14,929 locale tags (7 tags with known CLDR/ICU data differences and 5 ICU `minimize` quirks are not compared, 22 `minimize` results are accepted as equivalent to ICU's), plural rules (all 15,041 CLDR samples select their own category, and 18,063 Node cases; the 81 `und` cases are skipped), 68,412 number formats (60 skipped) and 51,792 number ranges with parts and sources (54 skipped), 9,765 lists, 19,572 relative times, and for date/time 41,708 cases (all locales, 82 option sets, 55 zones in 6 name styles, locale keywords, `resolvedOptions`) plus 96,353 range cases, where 7 and 3 cases with known ICU data patches are not compared. |
| `intl/po` | GNU gettext 0.21 on the 1,801 PO and POT files of the gettext, GLib and GTK sources: the same files accepted, `WriteMO`'s bytes equal to `msgfmt --no-hash` for the 1,788 without system-dependent strings, glibc's `gettext` and `ngettext` finding every message and plural form in them (400,790 and 249,260 lookups), system-dependent strings read as `msgunfmt` reads them, `msgcat`'s layout rewritten byte for byte for 1,736 (the rest wrap a line elsewhere or write a control character raw), and the plural form `intl/message` picks equal to Plural-Forms for counts 0 to 1,099 on 152 of 159 language and rule pairs (the rest report `ErrPluralMismatch` or have a tag that is not BCP 47). Reference files made with those tools are kept (`testdata/gettext`). Parsers and plural expressions fuzzed. |
| `intl/collate` | ICU's CollationTest (UCA root, both variable-weighting modes, every line), and 297,013 comparisons plus 2,587 `resolvedOptions` records from Node 22 over its 151 collation locales, random option sets and every valid `co` type (`testdata/node_collate.js`). |
| `intl/message` | About 54,000 random patterns (nested plural, selectordinal and select, offsets, `=N`, `#`, apostrophe quoting, number styles) over ten locales, against npm `@messageformat/core`, with no differences; cases it rejects (plural keywords the locale lacks) and negative plural values (it uses the signed value, CLDR the absolute one) are skipped. Unit tests of every style, the catalog's fallback and the error cases; fuzzed. |
| `encoding/toml` | Every test of toml-lang/toml-test for TOML 1.1 and 1.0 (218 and 208 valid, 502 and 509 invalid documents), with each valid document also encoded and parsed back; 100,000 mutated test files parsed by Python's `tomllib` (TOML 1.0) with the same accept/reject decision and values, except year 0000 and integers past int64, where `tomllib` is wrong. |
| `encoding/yaml` | All 402 cases of yaml-test-suite (parser events, errors, values against `in.json`, and parse-write-parse equality), plus 60,000 mutated suite files compared with the npm `yaml` package (YAML 1.2 core schema): the same accept/reject decision and values except for the differences listed in `diff_test.go`, where npm yaml is lenient and this package follows the specification. |
| `encoding/ini` | 90,000 mutated files parsed by Python's `configparser` (RawConfigParser, no interpolation) with the same accept/reject decision and values, except files with text after a `]` on a header line, which this package rejects; parse and marshal round trip fuzzed. |
| `encoding/sqlite` | 460 random databases made by Python's SQLite 3.53 (page sizes 512 to 65536, UTF-8/16LE/16BE, auto-vacuum, overflow chains, WITHOUT ROWID, composite keys, generated columns, ADD COLUMN defaults, deletes, WAL files that were never checkpointed, copied from a live writer) whose every table and row, rowid, `Get` result and index entry count matches what SQLite reads; mutated and truncated copies of those files and hand-built corrupt trees (cycles, shared children, loops in overflow chains) all fail cleanly; fuzzed. |
| `storage/filesync` | A simulated user edits, renames and deletes in two in-memory folders (ignoring case or not, clocks off by hours or 400 days, 2-second times, no exchange, no change times), and every sync is compared with a plain rule; afterwards both sides are equal, a second sync does nothing, and no content the user last saved is gone. The same with the user at work between any two steps of the sync, with an I/O error or a full disk at any step, and with a power cut or kill at any step that loses what was not synced to disk: about 25,000 such histories with `-race`. The edit and crash runs also on real folders, a real process killed mid-run, again and again while users work in both folders, on seven Linux file systems and on full disks (`TestKillModel`: nothing saved is lost or half written, links are not followed, nothing deleted comes back), every combination of changes to one path, links and pipes swapped in, and 14 safety checks removed one by one to see a test fail for each. Whole folders whose names differ only in case, against a side that ignores case. Older copies of a folder, or an empty one, put in its place at random. Fuzzed. No comparison with another sync program. |
| `storage/kv` | Random operation sequences against a Go map (512 to 16384 byte pages, commits and rollbacks, reopen, every read path forward and backward); power failure injected at every I/O step of random commits with each unsynced write kept, lost or torn at a sector boundary, over many seeds, requiring the old or the new state and a clean `Check`; torn meta pages; snapshot isolation under concurrent writers; mutated and truncated files (with checksums repaired, so the structure checks run) and a fuzz target. |
| `storage/kv/table` | Random operations against a Go map: every index forward, backward, by range, prefix and page, with rollbacks and duplicates. A writer process killed at random points, also while it builds indexes and migrates records, and on a disk that gets full: what it said was committed is there, the transaction it was in is there as a whole or not at all, and `Check` of the collection and the file finds nothing. |
| `storage/lru` | Random operation sequences for each policy against a naive model of the same policy (LRU, ARC as in Megiddo and Modha's paper, S3-FIFO as in its Algorithm 1), with costs, TTLs, resizes and the evictions reported; fuzzed. Hit counts on a generated trace equal to libCacheSim 0.3.5's for all three; on recorded traces LRU and ARC equal too and S3-FIFO within 0.01 of a point, LRU also equal to hashicorp/golang-lru request by request. `GetOrLoad` single flight, cancellation and invalidation; `-race` on concurrent use. |
| `sys/fswatch` | Every operation (create, write, chmod, rename pairs, remove, directories, a watched file, recursive watches, many watches, overflow of the kernel queue, goroutines after Close) against both the inotify and polling backends; random file operations whose event stream must replay to the final directory listing, on both. The same suite passes against kqueue on macOS 27 (arm64, also with -race); on freebsd, openbsd, netbsd and dragonfly kqueue only compiles. |
| `sys/keyring` | Live against gnome-keyring 46 on a private bus, in encrypted and plain sessions: secrets of every length 0 to 70 with binary bytes, replace, search, delete, and items written here read by libsecret's `secret-tool` and the other way round. A fake service drives what a live keyring rarely does: collection creation and unlock prompts, dismissal, timeouts (the prompt is dismissed), forged `Completed` signals from another client, locked items, services without DH, degenerate DH keys, bad padding, a secret for another session, concurrent use. The session key is checked against HKDF written out with HMAC; every padding byte value is checked; decryption fuzzed. The macOS glue shared with Linux (attribute mapping, item-by-item delete, newest-wins Get) runs against an in-memory backend; on macOS 27 (arm64) `TestCFRoundTrip` and the `KEYRING_TEST_KEYCHAIN=1` round trip in the login keychain (41 items, binary secrets of length 0 to 40, replace, search, delete) pass. |
| `sys/dirs` | The specification's rules for each variable (unset, empty, relative, trailing slash, `..`), the search lists, macOS ignoring XDG, Windows with and without its variables, no home directory, `user-dirs.dirs` as xdg-user-dirs parses it (quotes, escapes, `$HOME`, `$HOMEX`, comments, later lines overriding, disabled folders), agreement with `os.UserConfigDir` and `os.UserCacheDir`; fuzzed parser. `Compare` on real folders, files, links and missing paths, with a stand-in file system that ignores case. |
| `font/woff` | WOFF, WOFF2 and WOFF2-with-hmtx-transform files that fontTools made from all 109 installed fonts (324 files): every table equal to fontTools' own decoding, glyf compared glyph by glyph; `hmtx` also byte-equal to the original fonts where fontTools' decoder gets it wrong. |
| `font/shape` | HarfBuzz's own shaping test suite (main branch, 5,288 cases with their fonts): 5,252 give identical glyphs, clusters and positions. The rest need AAT or cross-stream `kern`, the Arabic PUA remap, fonts `font/sfnt` cannot open (bitmap-only, CFF2, dfont), Unicode 18, or glyph IDs above 65,535. 1.3 million random Indic, Khmer, Myanmar and USE strings shaped over the 307 test fonts without a panic. Golden output from HarfBuzz on a DejaVu subset is in the unit tests. |
| `font/color` | HarfBuzz main's paint traces (`test/api/results-paint`, printed the way `test-paint.c` does): 27 of 29 identical, the other 2 are CFF2 fonts `font/sfnt` cannot open. HarfBuzz's synthetic CBDT tests (overlapping index records, 256+ strikes). Golden paint traces and extents from HarfBuzz on fontTools-built COLRv0/v1 and `sbix` fonts, in two palettes, with and without synthetic slant. Fuzzed COLR, CPAL, CBDT/CBLC and `sbix`. |
| `font/sfnt` | Every glyph of 121 installed fonts (293,470 glyphs, 47 CFF fonts): outline area against fontTools, bounds and advances against FreeType, and cmap and kerning against HarfBuzz. Subsets (both kinds) keep outlines and advances of the chosen glyphs identical and load in fontTools (`FONTTOOLS_PYTHON`); subsetting fuzzed. CFF2: every glyph of Noto Sans CJK JP (65,535 glyphs, converted to CFF2 by fontTools) matches its CFF original; a fontTools-built variable font matches HarfBuzz and fontTools at 8 weights, outlines and HVAR advances. |
| `image/apng` | Pillow-made APNGs (RGBA, palette, grey+alpha, every dispose and blend mode, hidden default image): every composited canvas equal to Pillow 13.0.0 where Pillow follows the spec. |
| `image/bmp` | 15 files written by Pillow 13 and ImageMagick 6.9 (OS/2 and Windows headers, 1/4/8/16/24/32 bpp, RLE8, bit fields; `testdata/gen.py`), equal to Pillow's decode (16-bit bit fields to a small reader of Chromium's rounding rule in gen.py); hand-built headers for each browser rule (palette past the table, RLE skips, zero alpha, overlapping masks, icon AND masks, calibrated RGB); encode round trips; FuzzDecode. bmpsuite and the browser oracle are still to do. |
| `image/ico` | Icons written by Pillow 13 and ImageMagick 6.9 with PNG and BMP entries (`testdata/gen.py`), every entry equal to Pillow's decode; Chromium's favicon scoring cases; ICO and CUR round trips; FuzzDecode. |
| `image/jbig2` | Pages of every segment type, template and Huffman table, own tables too, made by an encoder in the tests; PDFium decodes them to the same pixels (run by hand; their sum is in the tests), but for the refinement of a part of a page. The tests' MMR coding is byte for byte libtiff's Group 4. Damaged data, bombs of empty bitmaps and of symbol lists, limits; FuzzDecode. |
| `image/jpx` | Pictures written by OpenJPEG 2.5 with every progression order, block style, filter and colour transform come out as they went in (lossy ones within 4 of 255); 314 random ones equal Pillow's decode, up to rounding in the irreversible filter and colour transforms (at most 4 of 255, 3 of 65535; run by hand). Subsampled, signed, 1- to 24-bit components and packed packet headers come from an encoder in the tests, whose files OpenJPEG reads to the same samples. Data that is cut, changed at every place or made to ask for too much; limits; FuzzDecode. |
| `image/tiff` | Every decoded page of libtiff 4.5.1's test images, libtiff's picture set and Pillow 13's test files, and of tiffcp rewrites of them, against libtiff's samples (equal but for JPEG rounding and chroma upsampling; run by hand); libtiff reads every layout `Encode` writes. In `go test`: files written by libtiff 4.5, directly and through Pillow 13 and ImageMagick 6.9 (every compression, CCITT with each option, tiles, predictor, planar, FillOrder 2, 1-16-bit grey, palette, RGB, RGBA both alpha kinds, CMYK, big-endian, several pages; `testdata/gen.py`), LZW and PackBits unit tests (the TIFF 6.0 PackBits example), IFD loops, bombs and limits; FuzzDecode. |
| `image/gifanim` | Pillow's and Go's GIF test files (30) and Pillow-made animations: every canvas equal to Pillow, except where Pillow and Firefox differ (disposal to background, missing palettes, frames past the screen), where it follows Firefox's decoder source. Every truncation of the test files. |
| `image/exif`, `image/jpegmeta` | Orientation transforms against the pixel order Pillow's `exif_transpose` gives on a 3x2 image; progressive, CMYK and JFIF files written by Pillow 13.0.0; an ICC profile split over three APP2 segments, in and out of order, and inconsistent chunk sets refused. Hostile EXIF (self-pointing IFDs, shared values, pointer floods) and JPEG headers (65535 x 65535) stay within their limits. Fuzzed. |
| `image/xmp`, `image/iptc` | Packets and APP13 segments written by exiftool 12.76 (multilingual titles, keywords, creator contact structure, MWG face regions, Latin-1 and UTF-8 IIM). XMP: our output read by exiftool gives the same tags as the original; Adobe-style shorthand forms covered. Both fuzzed with re-encode checks. |
| `image/meta` | Files in six formats tagged by exiftool 12.76 (`testdata/gen.py`) read back to the values written; libavif's EXIF/XMP AVIF. Rewritten and stripped files decode with the standard decoders and pass `exiftool -validate`. Fuzzed: reading never panics, stripping never breaks an image that decoded. |
| `image/qr` | Encoder output identical, mask choice included, to zxing-cpp 3.2 for 48 symbols up to version 29 (`testdata/gen_zxing.py`), and module for module to segno 1.6.6 with forced masks across all 40 versions. Decoder reads 494 of the 608 images (ZXing's six QR photo sets, each at four rotations, `QR_CORPUS`), where zxing-cpp reads 464; four of those photos are in testdata. Reed-Solomon decoding is checked with random errors up to capacity. Fuzzed: encode/decode round trips, grids and images. |
| `image/icc` | LittleCMS master as a C harness (source in `testdata`): every pair of 63 profiles (the Compact-ICC set, 10 of which are committed in `testdata`, and the LittleCMS and Pillow test profiles) plus sRGB, in every intent with and without black point compensation: 22,326 transforms agree within 2×10⁻⁴ in `Float`, and both refuse the same 2,634. Floating-point tags: 100 profiles from a LittleCMS-based generator (`testdata/genfloat.c`: segmented curves with sampled and formula segments, matrices, float CLUTs of 1 to 5 inputs, every device space with XYZ and Lab PCS), every pair, 12,020 transforms within 2×10⁻⁴, the same 10,216 refused. Golden results for the committed profiles are in the unit tests. Pillow 13 (LittleCMS 2.19) on 8-bit images: within 1 level for matrix profiles. LittleCMS 2.19 has a black point bug fixed later on master (commit 6a5a890); this package follows master. Fuzzed. |
| `media/matroska` | Files from ffmpeg (VP9+Opus, VP8+Vorbis, H.264 with B-frames+AAC, 60 ms Opus, FLAC+PCM, live WebM with unknown sizes) and mkvmerge (laced Vorbis, Opus, FLAC and PCM, a TimestampScale of 11111): every packet's track, size, key flag and timestamp equal to ffprobe's, and the same after a remux through `Writer`, which mkvinfo accepts (`RADLIB_MKV_REF=1`). Seeking with and without Cues. Fuzzed. |
| `media/mpegts` | Files ffmpeg 6.1.1 made (H.264, H.265, MPEG-2; AAC, MP2, AC-3; 188 and 192 byte packets): packet times, key pictures and sizes of sound the same as ffprobe's but for 1 tick of rounding. Cut and damaged streams. Fuzzed. No broadcast or camera recordings. |
| `media/mpegps` | Files ffmpeg 6.1.1 made (MPEG-1 and MPEG-2 video; MP2, MP3, AC-3, DTS, DVD PCM of 1, 2, 6 and 8 channels; DVD subtitles): the bytes of every stream and the pictures' times the same as ffmpeg's and ffprobe's. Seeking, cut, damaged, joined and scrambled streams built by the tests. Fuzzed. 20-bit PCM only against bytes written by hand. No disc or camera recordings. |
| `media/flv` | Files ffmpeg 6.1.1 made (H.264, H.265, AV1, VP9, H.263; AAC, MP3, PCM): packet times, sizes and key marks the same as ffprobe's. Older sound and enhanced RTMP's Opus, AC-3 and additions against bytes written by hand. Cut and damaged files. Fuzzed. No recordings of streaming programs. |
| `media/avi` | Files ffmpeg 6.1.1 made (MPEG-4+MP3, H.264+AC-3, MJPEG+PCM): packet times, key pictures and sizes the same as ffprobe's. OpenDML indexes tested with a file built by the test, not with a real one past 2 GB. Cut and damaged files. Fuzzed. No camera recordings. |
| `media/demux` | Every container package's test files: the right reader is found, packets keep their data and their place in the file, streams give the same packets, `Seek` lands on a key packet. Fuzzed. |
| `media/hls` | Streams ffmpeg 6.1.1 made (TS, fragmented MP4, AES-128, sound kept apart) served on loopback: packet counts and times, seeking, discontinuities, byte ranges, a live window, silent and missing servers. Playlist and packed-audio parsers fuzzed. Not tried against a public server or a CDN. |
| `media/dash` | Streams ffmpeg 6.1.1 made (H.264, AAC, VP9, Opus; templates, timelines, lists, sidx, Cues) from a server in the test with a speed and a clock of its own: packet counts and times, seeking, changes of quality on a fast, a slow and a changing connection, overlapping periods, live streams by number and by timeline, lost segments, servers that fail, seeking in live streams, codecs that change between periods, a wrong clock. Manifest and index parsers fuzzed. Two public on-demand streams that Shaka Packager made were read to the end and played; another two, of several periods and of mixed codecs, were read to the end. Not tried against a public live stream. |
| `media/mp4` | Files from ffmpeg (H.264 with B-frames+AAC, faststart, fragmented with and without default-base-is-moof, CMAF one frame per fragment, Opus, FLAC, VP9, AV1, HEVC, QuickTime .mov, rotation) and MP4Box (rewritten and DASH single-file): every sample's size, key flag and presentation time equal to ffprobe's in both seekable and streaming reads; each remuxed through `Writer` as progressive and fragmented files, which ffprobe reads the same and ffmpeg decodes without a warning. Matroska H.264 with B-frames converts with exact presentation times. Fuzzed. |
| `media/ogg` | Files from ffmpeg (libopus at 2.5 ms frames, VBR, 5.1; libvorbis mono and stereo; FLAC) and opusenc (10 and 60 ms frames): every packet's size, timestamp and duration equal to ffprobe's (`RADLIB_OGG_REF=1`). Write-read round trips, packets spanning many pages, seeking on a 60 s stream. Fuzzed. |
| `media/subtitle` | Tests of each format and of the packets of each kind of track. TTML also with ffmpeg's and the files of one public stream. No files of other subtitle programs, nothing compared with libass. PGS and VobSub tracks made with ffmpeg 6.1.1 from a PGS stream that the tests write: rendered pixels the same as ffmpeg's overlay. No discs. Fuzzed. Captions of MPEG-2 and H.264 files made with ffmpeg 6.1.1, and teletext that the tests write, gave the words that ffmpeg gives (its teletext reader is zvbi, which differs on a few national characters); CEA-708 against packets that the tests write and the output of another encoder (the Rust crate cea708-types 0.4.1), with the same characters. Arabic teletext only against the tables of the standard: nothing else here reads it. No recording of a broadcast. Fuzzed. Finding and loading files: a folder built by the test, and `.sup` reading checked against reading in order. Fuzzed. |
| `media/subtitle/ass` | 48 pictures compared with those of libass 0.17.1, drawn with the same fonts: the same but for rounding, which moves some letters by a fraction of a pixel. More while it was written, with fonts as they come. Scripts that ask for as much as they can end in the time that the limits say. No scripts from the wild, no fonts of CJK, no comparison with VSFilter. Fuzzed. |
| `media/audio` | Unit tests, and with `RADLIB_GAPLESS_REF=1` 17 files of ffmpeg and mkvmerge, whose decoders give as many frames as went in, each at its place, where the file says enough; the interfaces are used by the `media/aac`, `media/ac3`, `media/aiff`, `media/alac`, `media/wavpack`, `media/wav`, `media/flac`, `media/mp3`, `media/opus` and `media/vorbis` rows. |
| `media/player` | Made-up films, a fake decoder and a fake device on a simulated clock: each picture against the sound that is heard with it, seeks, stalls, slow decoding, lost devices and decoders, two hours at a stretch, random use, uneven and broken times, and albums sample by sample. A real AV1 and Opus file, and a real PulseAudio server with a null device. Never looked at or listened to on a real machine. |
| `media/player/remote` | Files and live streams from a test server: with and without ranges, headers, a server that falls silent, pages that are no video; an MPEG-DASH stream whose picture changes its size, and its codec, while it plays, and a live one that goes back. |
| `media/audio/dsp` | `Resampler` against ffmpeg 6.1.1 (`RADLIB_DSP_REF=1`, 9 pairs of rates): within -130 dB of its own resampler with a long filter; soxr is within -135 dB for whole ratios and itself -85 to -98 dB away from the exact wave for the others, where `Resampler` is at -135 dB. Measured in the default tests: pass band flat within 0.0002 dB to 91% of the Nyquist frequency, aliases below -120 dB, distortion and noise below -128 dB, time and length exact. `Remix` factors equal those of ffmpeg for the pairs of 13 layouts, except for mono (copied at full level) and back to side pairs in 6.1. `Gain`: peaks never over 1, a tone 20 dB too loud keeps distortion below -110 dB. `Tempo`: level of tones from 40 Hz within 1%, pitch, length within 15 ms, envelope of a synthetic voice and beats, noise at full scale never over 1.42. `Mixer`: adding, removing and closing during reads under the race detector. The short tests also pass on arm64 (under qemu), where the compiler fuses multiply and add. With `-race` the measurements are shortened. Every filter gives the same output for every read size (fuzzed, with damage and any bit pattern as samples). |
| `media/wav` | ffmpeg 6.1.1 in both directions (`RADLIB_WAV_REF=1`): 80 files it wrote (every sample format, mono to 7.1, RIFF and RF64) and one from a pipe give the samples it decodes; files of the Writer in 9 formats give it the samples written and the same channel layout. A table of about 40 headers, good and broken. A-law and mu-law against ffmpeg and G.711's end values. ADPCM: 16 small files of ffmpeg give the samples it decodes (Microsoft and IMA) or that libsndfile decodes (QuickTime's IMA 4:1, which ffmpeg decodes otherwise). `NewTrackReader`: 552 files that ffmpeg 6.1.1 wrote (14 sample formats in MOV, MP4, Matroska and CAF, 4 rates up to 192 kHz, 1 to 6 channels) give its samples, read through and after seeks. Fuzzed. G.722 and G.726: decoders give the samples of the C code they are translated from, files of ffmpeg and libsndfile in the default tests, ffmpeg agrees on G.722 and differs at G.726 (see PROVENANCE.md of `media/internal/g72x`); ITU-T's own test sequences not run. Fuzzed. |
| `media/aiff` | ffmpeg 6.1.1 (`RADLIB_AIFF_REF=1`): 288 files it wrote, 144 of them into a pipe (9 sample formats, 1 to 8 channels, 4 rates), give the samples it decodes. Every integer size in every byte order and hand-built headers, good and broken. Fuzzed. |
| `media/aac` | ffmpeg 6.1.1 (`RADLIB_AAC_REF=1`): 17 files of its encoder (8 to 96 kHz, mono to 7.1, with channels stated in the stream) are decoded alike to 136 dB, or 45 dB with noise that every decoder makes on its own. HE-AAC: 14 files of fdk-aac's encoder (16 to 96 kHz, mono, stereo and 5.1) agree to 100 dB, one to 76 dB, and 7 of HE-AAC v2 to 95 dB (`RADLIB_AAC_FILES` names a folder); 18 random streams of SBR and 4 of parametric stereo, which use the settings of the format, agree to 60 dB or more in at least 98 of 100 packets. Left out there: a setting of SBR where decoders differ (a last patch of less than three bands), 34 bands and phases in parametric stereo. Small files of each kind, seeks against a straight decode, damage, tags, checksums, joined and cut .aac files in the default tests. No files of Apple's encoder. Fuzzed. |
| `media/ac3` | ffmpeg 6.1.1 (`RADLIB_AC3_REF=1`): random streams that use nearly every setting of both formats (coupling, enhanced coupling, spectral extension, hybrid transform, short blocks, 7.1, low rates) agree to 97 dB or more. Left out there: what ffmpeg does otherwise than the specification says, listed in random_test.go. Small files of ffmpeg's encoder, seeks against a straight decode, damage, joined files, changing channels in the default tests. No files of Dolby's encoders, and no E-AC-3 at half the rates. Fuzzed. |
| `media/alac` | ffmpeg 6.1.1 (`RADLIB_ALAC_REF=1`): 192 files of its encoder (3 sounds, 4 rates, 8 channel layouts, 16 and 24 bits, in m4a, mov, mka and caf) give the samples it decodes, seeks included; 150 files of an encoder in the tests, which uses every part of the format with 16 to 32 bits and 1 to 8 channels, give what went in, and the same from ffmpeg where it reads them. Damage and seeking with rounded times in the default tests. No files of 20 or 32 bits or of more than two channels from Apple programs. Fuzzed. |
| `media/wavpack` | wavpack 5.6.0 (`RADLIB_WAVPACK_REF=1`): 330 comparisons over 10 sample formats, 1 to 7 channels and 16 encoder settings, and files of ffmpeg's encoder, give bit for bit what wvunpack gives, seeks included, and hybrid files put into Matroska by mkvmerge; up to 200 channels and rates from 1 Hz to 1 MHz by hand; Matroska tracks against ffmpeg. Damage, missing correction blocks and MD5 in the default tests. No files of encoders older than 5.6.0. Fuzzed. |
| `media/speex` | speexdec 1.2.1 (`RADLIB_SPEEX_REF=1`): 108 comparisons over the three bands, every quality, variable and average bit rate, silence detection, several frames to a packet and stereo, with and without the enhancement, give its 16-bit samples. Files of speexenc and FFmpeg, seeking, damage and cut files in the default tests. No files from Flash or from telephone software. Fuzzed. |
| `media/caf` | ffmpeg 6.1.1 (`RADLIB_CAF_REF=1`): 525 files it wrote (18 codecs, 1 to 6 channels, 6 rates, PCM also into a pipe): the packets it reads from them, and for PCM the samples; FLAC against the source. AAC, which it cannot write into CAF, in files built by the test that it reads back. No files from Apple programs. Fuzzed. |
| `media/flac` | All 86 files of the IETF CELLAR decoder testbench (`RADLIB_FLAC_TESTBENCH`): 74 match their MD5, seeking included; the other 12 change their format in mid stream or have a missing or wrong header, and are refused. A random encoder in the tests covers 4 to 32 bits, 1 to 8 channels and every subframe type; the flac 1.4.3 tool accepts its streams, and 64 files from flac and ffmpeg decode with the right MD5 (`RADLIB_FLAC_REF=1`). Damage, lost frames, wrong seek tables, and Ogg, Matroska and MP4 tracks. Fuzzed. |
| `media/opus` | The 12 official test vectors of RFC 8251 (`RADLIB_OPUS_VECTORS` names their folder): all pass, with 99.8 to 100% on the scale of `opus_compare` in stereo and 93 to 99.9% in mono, where 0 is enough, and with the right state of the range decoder after every packet. The decoder in appendix A of RFC 6716, with the changes of RFC 8251, as a program: streams from libopus 1.4 of every mode, bandwidth, frame size and mono and stereo, and 66 that change between them at random, end every packet with the same state of the range decoder. The sound of SILK is the same bit for bit; that of CELT and hybrid frames differs by -84 to -106 dB, 99.7 to 99.9% on the same scale. Two such streams are in the default tests. Files from FFmpeg 6.1.1, mkvmerge 82 and GStreamer 1.24 (.opus, .webm, .mka, .mp4, frames of 2.5 ms, 3 to 8 channels): the length and the place of every sample, seeks against a straight decode, the order of the channels. Lost and damaged packets, pauses, chained files, input that cannot seek, wrong headers. Fuzzed: packets, files, and containers with any times. Not comparable with others: the sound made up for lost packets, which every decoder does its own way. |
| `media/mp3` | The 18 ISO conformance streams for Layer III (11172-4 and 13818-4, as minimp3 has them, `RADLIB_MP3_VECTORS`): full accuracy on each, the RMS of the difference at most 37% of the limit and the largest one 1/2^15, half of what is allowed. FFmpeg 6.1.1 (`RADLIB_MP3_REF=1`): 90 files it wrote with LAME (every sample rate, mono and stereo, constant and variable) decode to the same samples within 4e-6, with the length of the source, and so do 54 random streams with every feature within 1e-5. In the default tests random streams of all versions against the formulas of the standard in float64, small LAME files against the sound that was encoded, seeks bit for bit against a straight decode, damage, tags, joined and cut files, wrong headers, data that is not MP3 but looks like it, and Matroska and MP4 tracks. Layers I and II against FFmpeg: 168 files of its Layer II encoder (every rate and bit rate) within 2e-6, and 48 random streams of both layers with their checksums within 1e-5; in the default tests random streams of both layers against the formulas of the standard. 142,478 files of a Linux system (`RADLIB_MP3_SCAN`, a list of folders): the one MP3 among them is found, 2 cursor files are taken for Layer II, and all others are refused as not MP3. Fuzzed. Not checked: mixed blocks at 8 kHz, and with intensity stereo in MPEG-2. |
| `media/vorbis` | Xiph.Org's 29 test files, written by the encoders of 2000 to 2005 (`RADLIB_VORBIS_VECTORS`): the lengths of libvorbis, and its 16-bit samples within 1.01/32768 for floor 1 (the rounding) and 2.4/32768 for floor 0, where one file with packets that no mode decodes gets silence for them. libvorbis 1.3.7 and the decoder of FFmpeg 6.1.1 (`RADLIB_VORBIS_REF=1`): files of 8 to 96 kHz, 1 to 8 channels and several qualities from libvorbis and from FFmpeg's own encoder have the exact length and differ by at most 5e-5 from the 16-bit output of libvorbis and 2e-7 from FFmpeg; the same sound that both encoders write to WebM and Matroska gives the samples of the Ogg file; 240 random streams that use the whole format (floor 0, residues 0 to 2, both vector lookups, coupling, submaps) decode as libvorbis does. In the default tests four of these with its output, small encoder files against the sound that went in, seeks bit for bit against a straight decode (Ogg with small, large, late and cut pages, Matroska, WebM), damage, lost pages, chained files, bad and oversized headers. Fuzzed as files and as bare packets. |
| `media/tags` | Files written by FFmpeg 6.1 (ID3v1, ID3v2.3, ID3v2.4, FLAC, Ogg Vorbis, Opus, M4A and Matroska, with covers) against ffprobe's tags and durations; APEv2 and ID3v2.2 only against hand-built tags. Written files are read back, and Ogg and MP4 ones decoded with FFmpeg to the same audio. Fuzzed. Not checked with other taggers or players. |
| `video/decode` | Clips from x264, x265, libvpx and SVT-AV1, 8 and 10 bits: every frame equal to ffmpeg's, on GitHub's macOS (Apple silicon and Intel) and Windows (x64 and arm64), and with the Go decoders. Vulkan Video ran against a stand-in driver only so far. The stream parsers agree with ffmpeg's `trace_headers` and are fuzzed. |
| `video/av1` | Streams from libaom, rav1e and SVT-AV1 (via ffmpeg) covering every coding tool: lossless and lossy stills, intra block copy, palette, 8/10/12-bit, 4:2:0/4:2:2/4:4:4/monochrome, tiles, superres, loop restoration, compound (average, distance, wedge, difference), inter-intra, OBMC, local warp and rotzoom global motion, dual filter, skip mode, segmentation, resized references, film grain: every frame equal to dav1d's, on amd64 and 386 (`RADLIB_AV1_DIR` with `name.obu` and `name.yuv` pairs). Golden hashes of the committed streams are in the unit tests. Fuzzed. |
| `video/mpeg2` | Clips of FFmpeg's encoder and 200 streams of random macroblocks that use every part of the standard, field pictures and dual prime included: every frame is the one of FFmpeg's decoder, on amd64, 386 and arm64, with its results as sums in the unit tests (`RADLIB_MPEG2_REF` compares with an installed one). Damaged streams, and fuzzed. |
| `video/mjpeg` | Clips of FFmpeg and libjpeg-turbo in every sampling that is supported, RGB, with restart markers, scans of one component, and the finest and coarsest quantization: every frame is the one of FFmpeg 6.1.1 (`-idct simple`). Interlaced files made from them by hand, which FFmpeg puts together the same way, except for AVI files with the even field first. Damaged images, and fuzzed. No recordings of a real camera or capture card. |
| `video/mpeg4` | Clips of FFmpeg's and Xvid's encoders and 600 streams of random macroblocks that use every part that is supported, with the names of 11 encoders in them: every frame is the one of FFmpeg 6.1.1, with the results for the clips and 150 of the streams as sums in the unit tests (`RADLIB_MPEG4_REF=1` compares with an installed one). Damaged streams, and fuzzed. No files of a real DivX encoder. |
| `video/theora` | Clips of libtheora in 4:2:0, 4:2:2 and 4:4:4 and about 120 random streams with every mode, kind of vector and table, compared with libtheora: every frame is the same (`RADLIB_THEORA_REF` names a program that compares again). Damaged streams with one thread and four, and fuzzed. NEON code only in an emulator. |
| `video/vp8` | The 62 VP8 test vectors of the libvpx project: every frame has the published checksum (`RADLIB_VP8_VECTORS`), on amd64, 386 and arm64, with vectors and without. Streams of libvpx's encoder with its results as sums in the unit tests. Damaged streams, and fuzzed. |
| `video/vp9` | The 314 VP9 test vectors of the libvpx project: every frame has the published checksum (`RADLIB_VP9_VECTORS`), on amd64. Streams of libvpx's encoder in every format, with its results as sums in the unit tests, on amd64, 386 and arm64, with vectors and without. Damaged streams, and fuzzed. |
| `image/avif` | libavif's tests/data (57 files) and 122 files built in the tests from the AV1 test streams (every supported matrix, both ranges, premultiplied and limited-range alpha, odd sizes, image sequences with alpha tracks): every frame equal to libavif built without libyuv, through the C harness in `testdata` (`RADLIB_AVIF_REF`, `RADLIB_AVIF_DIR`), and both reject the same invalid files. Transforms checked against `image/exif`'s orientations. Golden hashes in the unit tests. Fuzzed. |
| `image/jxl` | The 40 files of the official conformance suite within its tolerance (`RADLIB_JXL_CONFORMANCE`, by hand). 196 files of cjxl 0.14 with its options for effort, predictors, transforms, passes, resampling, filters, noise and color spaces: lossless ones equal to djxl, lossy ones within 1 of 255 (djxl dithers; at 16 bits usually within 1 of 65535; by hand, 38 of them as test files). 15 kinds of JPEG given back byte for byte. Cut and changed files, limits; FuzzDecode, 24 million runs; tiny files built to take the most time and memory. |
| `image/webp` | All 128 decodable files of libwebp-test-data (the VP8 conformance vectors, lossless vectors, alpha filters) and 219 files Pillow made across qualities, methods, sizes, palettes and animation: every pixel equal to libwebp 1.6.0's output. |
| `compress/brotli`, `compress/zstd` | 702 streams (390 Brotli, 312 Zstandard) produced by the reference encoders across their quality levels and window sizes, plus libzstd streams made with trained and raw dictionaries. The reference decoders (python `brotli` 1.2, `zstandard` 0.26) decode everything the encoders write at every level, with and without dictionaries; pyzstd reads our seekable files and we read its. A decoder window limit (inclusive) refuses Window_Descriptor and Single_Segment frames just over it (8 MiB for HTTP) from the header, before allocating, and accepts those at or under it, also as the second frame of a stream. |
| `compress/lzma`, `compress/xz`, `compress/bcj` | Streams from xz 5 at presets 0-9e, unusual lc/lp/pb, 4-8 KiB dictionaries, end markers, uncompressed LZMA2 chunks, every check type, multithreaded output, every BCJ filter and Delta+x86 chains; xz decodes everything the encoders write. RISC-V both ways against xz 5.8 on input dense with JAL and AUIPC pairs. |
| `compress/lz4`, `compress/snappy` | Frames from the lz4 command (levels 1-12, linked blocks, checksums, legacy) and python-snappy blocks and streams; both tools decode our output. |
| `compress/bzip2` | The standard library and bzip2(1) decode the output; SA-IS checked against a naive rotation sort. |
| `compress/deflate64` | 7-Zip's Deflate64 at levels 1, 5 and 9 (including distances past 32 KiB), and the standard library's DEFLATE at every level. |
| `compress/ppmd` | 7-Zip 23 archives at orders 2-32 and 64 KiB to 16 MiB of model memory (including runs where the model restarts): the encoder's output is byte-identical to 7-Zip's. Variant I: 15 ZIP entries from 7-Zip 23 (orders 2-16, 1-128 MiB, restart and cut-off, inputs up to 5 MB so both restore paths run many times) decode, and our encoder reproduces each byte for byte. Re-checked on a Mac against 7-Zip 26 (`TestCross7zFormat`, `TestCrossZipFormat`, run when 7-Zip is installed): 7z streams at orders 2-32 and 64 KiB-16 MiB, ZIP entries at orders 2-16 with restart and cut-off, all byte-identical. 7-Zip shrinks the model for small inputs and its encoder takes orders only up to 32. |
| `archive/zipx`, `archive/sevenzip` | Archives from 7-Zip 23 (every 7z method and filter, BCJ2, AES with encrypted headers; ZIP Deflate64, BZip2, LZMA, PPMd, ZipCrypto, AES-128/256), Python's zipfile and Info-ZIP; `7z t` accepts the ZIPs we write. 7-Zip and py7zr extract every kind of 7z the writer makes, with modes, symlinks and mtimes intact. With 7-Zip installed, `TestCross7ZipArchives` and `TestCross7ZipZips` have it make fresh archives with every method, filter and encryption it offers (7-Zip 26: all 7z filters including RISC-V, multithreaded LZMA2 and BZip2; ZIP Deflate, Deflate64, BZip2, LZMA, PPMd and xz, each plain, ZipCrypto, AES-128 and AES-256) and read them, and `7z t` every ZIP method we write, plain and AES (Zstandard included). |
| `hash/xxhash` | The reference library's XXH32/XXH64 digests for 219 inputs and seeds, and its XXH3/XXH128 digests for every length 0-261 and long inputs up to 1 MiB with three seeds, one-shot and streamed. |
| `crypto/*` | RFC vectors, OpenSSL-generated keys and files, and the Go standard library where it has the same primitive. |
| `crypto/age` | All 128 X25519, scrypt, armor, header and STREAM vectors of the C2SP CCTV age test suite (the 19 post-quantum vectors are skipped), and files exchanged both ways with age 1.1.1 on Linux. |
| `net/webdav`, `net/webdav/caldav`, `net/webdav/carddav` | Gated interop tests (`internal/interop/dav.py`): the WebDAV client against WsgiDAV 4.4 (mkdir, conditional put, get and range, dead properties, copy, move, lock with and without the token, refresh, unlock, `fstest.TestFS` on the `fs.FS` view, quota) and the CalDAV and CardDAV clients against Radicale 3.9 (home sets, MKCALENDAR and extended MKCOL, put, get, time-range and text queries on a recurring event, multiget, sync-collection, stale ETags, bogus sync tokens). Unit tests use the RFC 4918, 4791, 6352 and 6578 examples, golden request bodies, an in-memory fake server with fault hooks (sync truncation, expired tokens, foreign hrefs, redirects, missing ETags, no Range), redirect and credential-rule cases; the multistatus, error-body and lockdiscovery readers and href resolution are fuzzed. Run by hand against Apache mod_dav 2.4.58, nginx 1.24, WsgiDAV 4.4.1, Cyrus IMAP 3.8.2, Radicale 3.1.8 and 3.9.4 and Xandikos 0.4.11 (and Ubuntu's Xandikos 0.2.10, which fails on its own faults) and SabreDAV 1.8.12 (which has no sync-collection), over TLS with a test CA and with curl and cadaver for comparison; their answers that needed code are recorded in `servers_test.go`. Sync against any SabreDAV server is untested. Not yet run against Nextcloud, current SabreDAV (4.x), iCloud or Fastmail (smoke items DV1 to DV6). |
| `net/ssh`, `net/sftp` | A real asyncssh server across every key exchange, cipher, MAC and host key type, with forced re-keying, all 28 key file encodings and transfers of tens of megabytes. |
| `net/ftp` | vsftpd 3.0.5, ProFTPD 1.3.8b and Pure-FTPd 1.0.50 on loopback, plain and TLS (explicit, and implicit with the first two), passive and active, with odd file names, large, resumed, abandoned and refused transfers, compared with curl and lftp; their replies are played back in the tests. |
| `net/download` | nginx 1.24.0 (HTTP/1.1 and HTTP/2) and Apache 2.4.58 on loopback: cut and resumed downloads, files changed between attempts, redirects, authentication, compression and chunked answers; how they answered is played back in the tests. |
| `net/mailmsg`, `net/mailsubmit` | Messages read back with net/mail, mime/multipart and Python's `email` package (decoded subjects, names, file names and bodies equal; no defects other than the deliberate RFC 2047 `name=` parameter and raw UTF-8 local parts; `RADLIB_MAILMSG_PYTHON=1`). Sent through aiosmtpd 1.4.6 with STARTTLS and implicit TLS, AUTH PLAIN and LOGIN, a refused password and SMTPUTF8 (`RADLIB_SMTP_AIOSMTPD=1`). Submitted to Postfix 3.8.6 (Cyrus SASL and Dovecot authentication) and Dovecot 2.3.21's submission server: PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and OAUTHBEARER (Keycloak tokens), beside swaks and curl. Pipelining, enhanced codes, injected STARTTLS data and malformed replies against a scripted fake server. Fuzzed. Not run against a hosted provider. |
| `net/jsonrpc` | In-memory pipes with `-race`, the messages of the JSON-RPC 2.0 specification's examples, fuzzing of the reader, and gopls and clangd through `net/lsp`'s tests. |
| `sys/atomicfile`, `sys/flock` | Tests on Linux, Windows and macOS (CI); `sys/flock` also between processes. |
| `sys/proc` | Tests on Linux, macOS and Windows; the structure offsets the package reads are taken from the system headers. Stopping a console program gracefully is not tested on Windows. |
| `sys/serial` | Linux against pseudo-terminals, which accept but do not act on baud rate, parity and modem lines; Windows against real hardware (a USB RS-232 adapter at 4800 baud, 7E1, also unplugged and plugged in again); macOS against pseudo-terminals only. |
| `sys/term` | Linux and macOS on ptys from `sys/pty`, never on a real terminal by the tests; the Windows console code by hand only, through `lineedit` and `progress`. |
| `sys/trash` | The freedesktop.org implementation on Linux (home trash, `$topdir` rules, collisions, encoding); the sandbox route against a fake portal only. No test runs the Windows or macOS implementation; both were tried on real machines. |
| `net/quic`, `net/http3` | A real aioquic server, including runs through a relay that drops 15% of datagrams. |
| `net/websocket` | The Autobahn TestSuite (crossbario/autobahn-testsuite in Docker): the `Upgrader` passes every case of sections 1-10 and of the permessage-deflate sections 12 and 13 (`testdata/autobahn` has the driver and configs; run each 12.x/13.x group in its own container, because the suite's memory grows across cases). The client is also tested against Bun's uWebSockets. |
| `net/sse` | Node's EventSource (undici) on 3,000 random streams (BOM, CR/LF/CRLF, invalid UTF-8, NUL in IDs, retry values, partial fields): identical events and IDs, except one stream where undici ignores an empty `id:` line that the spec says resets the ID. Fuzzed decode/encode round trip. |
| `web/html` | html5lib-tests: all 7,042 tokenizer cases (4 with lone surrogates skipped) and all 82 encoding-sniffing cases; the 1,967 tree-construction cases web-platform-tests maintains (`html/syntax/parsing/resources`, including fragments and scripting on/off), every one passing; the `scripted_*.dat` files need a JavaScript engine and are skipped. Serialize-reparse round trips over the same documents. Fuzzed. Hostile input (100,000-level nesting, misnested formatting elements, Noah's Ark, 100,000 attributes, huge comments and DOCTYPEs) parses in linear time and memory: like browsers, the stack of open elements is limited (`Parser.MaxDepth`, default 512; deeper start tags are ignored). |
| `web/css` | css-parsing-tests (tokens, component values, declarations, rules, block contents, stylesheets, stylesheet bytes, An+B), with the handful of cases that still expect the 2021 algorithms listed in the test. Serialize-reparse round trips fuzzed; hostile inputs (deep nesting, long rule-like runs) stay linear. Colors and math functions against Chrome 158: 8,381 color inputs (specified and computed serializations; Chrome's rec2020 curve and rounded a98-rgb matrices are listed as known differences, since CSS Color 4 now specifies otherwise), math results checked by hand against Chrome. Color parsing fuzzed for serialize-reparse stability. |
| `web/css/selector` | Parsing, querySelectorAll results and selectorText against Chrome 158 on WPT's selector test document (its valid and invalid selectors) and two local fixtures with ~200 extra cases (`:has()`, nesting, forms, `:dir()`, quirks mode); the spec-over-Chrome differences are listed in the test. Fuzzed for serialize-reparse stability; descendant chains stay linear on deep trees. |
| `web/css/media` | Parsing, `mediaText` serialization and evaluation against `matchMedia()` in Chrome 158 on 250 queries (`testdata/chrome.sh`); the features Chrome lacks and its two departures from MQ4 are listed in the test. Fuzzed for serialize-reparse stability. |
| `web/sri` | The specification's examples and twelve integrity values checked against Chrome 158 (`testdata/chrome.py`); fuzzed. |
| `web/html/sanitize` | Chrome 159 as the parser and URL reader of the output: the inputs of DOMPurify's and bluemonday's test suites, the HTML5 Security Cheatsheet, OWASP's filter evasion sheet, the html5lib tree cases, random markup, 250,000 URLs and 50,000 style values; no preset let script, another element or attribute, another scheme or a CSS load through, and what is kept was compared with DOMPurify 3.5.2 and bluemonday's UGC policy (run by hand). In `go test`: hostile-input vectors and a fuzz test for a fixed-point, allow-list-only output. Firefox and WebKit were not tried. |
| `web/pagemeta` | 1,565 saved pages of real sites (from the test sets of Readability, Trafilatura, metascraper and htmldate) against Chrome 159's DOM and URL parser, the metadata the same except where the two guess an undeclared charset apart, where `og:image:secure_url` is preferred and where Chrome escapes more than the URL Standard; compared with open-graph-scraper 6.14.2, which takes the last of a repeated tag; `ParseManifest` against Chrome's manifest reader on 1,500 generated manifests (all run by hand). In `go test`: written pages, an `httptest` server, and a fuzz test of the `<body` scanner against `web/html`'s tokenizer. `Fetch` has not been run against live sites. |
| `web/css/property` | WPT css/*/parsing valid/invalid cases (7,697 for known properties, `testdata/wpt.py`): 7,447 agree; the rest are prose-only rules and draft features, and the test fails if the count of disagreements grows. Shorthand expansion checked against Chrome (`testdata/expand.sh`): 953 of 961 cases agree. Unit tests for every grammar construct; matching bounded by a step budget and fuzzed. |
| `web/css/cascade` | `getComputedStyle()` in Chrome 158 for 30 scenarios covering every feature and HTML's default styles (`testdata/cases.txt`, `testdata/chrome.sh`): 7,403 values agree; 14 known differences are listed in the test (Chrome reverts an important `revert-layer` to the user agent origin where the package follows the spec; values that need layout or Chrome's monospace size rule). Unit tests for sources, origins, hints, animations, imports, registration, logical mapping, the substitution size bound; fuzzed. |
| `doc/markdown` | CommonMark spec 0.31.2 (all 655 examples), GFM spec 0.29-gfm (661 of 672; the 11 skipped are listed in the test: task list HTML and GitHub's collapsed nested `<strong>`), and cmark-gfm's `extensions.txt` and `regression.txt` (55 cases), all with zero failures. Source offsets and line numbers of blocks checked; cmark's pathological inputs must each finish within a second; fuzzed. |
| `doc/docx` | Four Apache POI sample files read to Markdown goldens that were checked against `pandoc -t gfm` when made; Markdown to DOCX to Markdown round trips; writer round trips; a test that 500,000 runs read in linear time; fuzzed. A larger corpus is compared word for word with pandoc by `DOCX_CORPUS=dir` (needs pandoc, skipped otherwise). |
| `doc/epub` | A pandoc-made EPUB 2 file and a book written here and read back; broken archives rejected; fuzzed. `EPUB_CORPUS=dir` compares each book's words with pandoc's (needs pandoc, skipped otherwise). |
| `doc/odf` | `sample.odt` and `sample.fodt` as converted by LibreOffice 24.2 read to the expected Markdown and document properties; `formats.ods` (LibreOffice's conversion of doc/xlsx's `formats.xlsx`) read cell by cell against LibreOffice's own CSV of it; repeat-count bombs refused; fuzzed. `ODT_CORPUS` (pandoc) and `ODS_CORPUS` (LibreOffice CSV) compare larger sets when set. |
| `doc/rtf` | Three files (a LibreOffice 24.2 export, Apache Tika's Word-written `testRTFVarious.rtf`, a hand-written code page file) read to Markdown goldens checked against LibreOffice's text export when made; unit tests for formatting, encodings, lists, tables, notes, pictures and malformed or deeply nested input; linear time on many formatting groups; fuzzed. `RTF_CORPUS=dir` compares words with pandoc or LibreOffice exports when set. |
| `doc/xlsx` | `formats.xlsx` (made with openpyxl) formatted cell by cell against LibreOffice 24.2's CSV of it ("as shown"), 0 differences; Apache POI's shared-formula, inline-string and boolean files; reading and row budgets with hostile input; fuzzed. The writer's sample is opened in LibreOffice and its CSV compared when `soffice` is installed (skipped otherwise); `XLSX_CORPUS` compares a larger set. |
| `auth/jose` | The IETF JOSE cookbook (RFC 7520 and the cookbook's curve25519 and RFC 7797 unencoded-payload cases), RFC 7638 thumbprints, RFC 8037 keys, RFC 3394 key wrap; tokens made by Python's `jwcrypto` (recorded in `testdata/jwcrypto.json`, generator `jwcrypto_gen.py`) verified and decrypted here; with `JOSE_PY` set to a Python with jwcrypto, our tokens are checked by it too. Every algorithm signs, verifies, encrypts and decrypts; algorithm confusion, bad keys and decryption limits tested; fuzzed. |
| `auth/jwt` | The RFC 7519 section 3.1 example (signed with the RFC 7515 A.1 key); claim validation, nested tokens and malformed input as unit tests. No outside implementation was compared. |
| `auth/webauthn` | The test vectors of WebAuthn Level 3 section 16 (registration and authentication for each listed algorithm, extracted by `testdata/extract.py`; the Ed448 case must report unsupported); a full register/sign-in flow; sessions without a challenge never match; authenticator data fuzzed. |
| `auth/oauth2` | Keycloak 26.8.4 and Dex, each run locally: metadata, the code flow with PKCE, each `AuthStyle`, the device grant, refresh with rotation, client credentials, revocation and introspection, and the tokens used for SMTP AUTH against Dovecot 2.3.21. No hosted provider. |
| `auth/oidc` | The OpenID Connect Core `at_hash` and `c_hash` examples, and Keycloak 26.8.4 and Dex, each run locally: discovery, ID tokens of the signing algorithms, bad tokens, key rotation, UserInfo and logout. No hosted provider and not the OpenID conformance suite. |
| `encoding/cbor` | RFC 8949 appendix A (`cbor/test-vectors` `appendix_a.json`): decoded values, diagnostic notation and byte-exact re-encoding of the round-trip vectors (`f818` must be rejected); struct mapping, errors, floats, stream decoding; fuzzed round trips. |
| `compress/bsdiff` | Round trips and corrupt or hostile patches (a control run that expands a million to one is refused); patches made here applied by `bspatch`, and `bsdiff` patches applied here, when both tools are installed (skipped otherwise); fuzzed. |
| `archive/squashfs` | Images written with zstd and gzip are unpacked by `unsquashfs` and compared with the source tree (file contents, modes and symlink targets), including an image after a 12,345-byte prefix like an AppImage runtime, with a fixed mod time and reproducible output. Needs `unsquashfs` (skipped otherwise); the `fs.FS` writer test runs without it. |
| `archive/extract` | Tar (plain, gzip, xz, with hard links and symlinks), zip, 7z (encrypted headers) and single compressed files extracted to the expected tree; paths and links that would leave the target directory refused (nine cases); size and file-count limits. Unit tests only, no outside tool. |
| `app/build` | Graph order, parallelism, cancellation, cycles, options and the cache as unit tests; the go steps, archives, `SHA256SUMS` and AppImage/Flatpak/`.app` packaging run the real go command on a scratch module; signatures verify with `crypto/minisign`. Release upload runs against fake servers written from the Gitea/Forgejo and GitHub API docs; publishing, replacing files and drafts were also tried against a live Gitea server, never against GitHub. The `.zsync` file is compared with `zsyncmake` 0.6.2's. By hand, December 2026, with Notes: the AppImage and Flatpak (with and without flatpak-builder) on Fedora KDE, `CodeSign` with a Developer ID and notarization on macOS, and the setup program on Windows 11 (amd64). |
| `app/cli` | Table tests of parsing, globals, environment precedence, help text and exit codes; a differential fuzz test against `flag.Parse` (same values, set flags, arguments and error) in both syntaxes; GNU syntax compared once with `getopt_long` (util-linux `getopt`, 30,000 argument lists) and `Split` with `dash` and `bash --posix`; `Split` fuzzed (quoting round trip); the completion engine as table tests; with `RADGO_SHELL_TESTS=1`, the four scripts run in real bash, zsh (stubbed completion functions), fish and pwsh with hostile candidate names (spaces, quotes, `$( )`, backquotes), checked never to run them. Tab was also typed at real prompts on Linux (bash 5.2 and 3.2, zsh 5.9, fish 3.7, PowerShell 7.4). Windows PowerShell 5.1 is untested. |
| `app/undo` | Random operations (nested and aborted groups, merging, both limits, marks inside groups) against a plain model; tests of failing, panicking and re-entrant commands. No outside reference exists. |
| `app/pack` | AppDir, AppImage, Flatpak manifest, `.app` bundle, ICNS and universal Mach-O output: `desktop-file-validate`, `appstreamcli` and `unsquashfs` check the Linux output, Go's `debug/macho` opens the universal binary and Python's `plistlib` the `Info.plist`, each when installed (skipped otherwise). The AppImage runs with a real runtime only when `APPIMAGE_RUNTIME` is set. Flatpak manifests are not built with flatpak-builder, and no test signs with a Developer ID or notarizes. |
| `net/hpack`, `net/qpack` | RFC 7541 Huffman and appendix C.4 request examples (shared dynamic table), RFC 9204 B.1; encode/decode round trips; list size limits; fuzzed. Not run against another implementation. |
| `net/ntlm` | MS-NLMP section 4.2 vectors (NT/LM hashes, NTLMv2 proof string); the type 1 message equals curl's byte for byte; round trips and version selection; challenge parsing fuzzed. |
| `net/cookiejar` | The http-state parser suite (abarth/http-state, the tests written with RFC 6265; the 214 of its 218 cases the suite does not disable, at a fixed 2011 clock), with the cases RFC 6265bis changed listed in the test; date parsing, partitioned cookies, `__Host-` and `__Secure-` rules, eviction and persistence; fuzzed. |
| `net/dataurl` | web-platform-tests `fetch/data-urls/resources/data-urls.json` and `base64.json` (forgiving base64), run in full; fuzzed. |
| `net/punycode`, `net/altsvc`, `net/bloburl` | Unit tests only: RFC 3492 section 7.1 samples and invalid input with a fuzzed round trip (punycode); RFC 7838 examples, parsing, formatting round trip and cache (altsvc); the blob store (bloburl). No outside implementation was compared. |
| `net/dnsmsg`, `net/doh` | The RFC 8484 section 4.1 example query; compressed names, pointer loops and over-long names; fuzzed parser. DoH against an in-process HTTP server (lookups, cache expiry, EDNS padding, refusals); a live query only when `DOH_TEST_URL` is set. |
| `net/httpcache` | RFC 9111 behaviour as unit tests (freshness, revalidation, Vary, heuristics, `no-cache`, `stale-while-revalidate`, `stale-if-error`, Age, partitions, unsafe-method invalidation, 304 handling, disk store with truncated files, exact Cache-Status on every path). Cache-Status (RFC 9211) is appended after the origin's and upstream caches' members, which are now visible and stored with the response; a 304's Cache-Status replaces the stored one. Tests cover multiple field lines, repeated hits, 304s and malformed values; `FuzzCutCacheStatus` and `FuzzCutCacheStatusLines` fuzz the member split. No other cache implementation was compared. |
| `image/gfx` | All blend modes and the linear and radial gradients (every spread mode) against goldens drawn by cairo (`testdata/blend.py`, `gradients.py`); exact and antialiased fills, circle area, fill rules, clips, strokes, dashes, joins; shadows, blur and filters checked against expected values written in the tests; a fuzzer that draws hostile paths and parameters must not panic, hang or write outside the surface. |
| `image/colorspace` | CSS colour parsing against Bun's `Bun.color` (lightningcss) on 3,410 generated inputs, 2,783 compared (colours outside sRGB are left out; see the test); gamut mapping, round trips and known values as unit tests; fuzzed. |
| `image/anim` | One hand-computed compositing test (disposal modes and blend modes over four frames). The decoders that feed it are checked in the `image/apng`, `image/gifanim` and `image/webp` rows. |
| `image/sixel` | Unit tests of the decoder (bands, colour registers in RGB and HLS, the default palette, repeat and carriage return, transparency, size limits); fuzzed. No outside decoder was compared. |
| `image/xcursor` | Unit tests of the decoder (sizes, frames, hotspots, premultiplied clamping, every malformed-header and limit case, shared-chunk amplification) and of theme lookup (search path, Inherits order and reading, cycles, depth limit, the `default` fallback) against temporary directories; fuzzed. Outside the tests, against libXcursor 1.2.1 through ctypes: 2,469 cursor files (132 animated) from ten theme packages at 19 sizes identical; every cursor name in their themes loads the same file; 20,000 random theme trees differ only where libXcursor gives up (a parent loop back to the start, 32 themes deep, a CR before a line end) and we find a cursor; 1,500 mutated files decode the same where both accept them, and Decode rejects more (a file whose unused sizes are damaged, which libXcursor never reads). |
| `font/sysfont` | Directory discovery and a scan of a test font directory; a system scan only checks that a default sans font is found where fonts are installed. |
| `font/fontconfig` | `Substitute` and the pattern rendering settings equal `fc-pattern -c` (fontconfig 2.15) on an Ubuntu 24.04 configuration of 41 files and 380 rules, for 17 family names in 18 languages; `sysfont.Match` over `Preferred` picks what `fc-match` picks for sans-serif, serif and monospace there. The settings portal and KDE reading are tested against a fake portal on a private bus and sample files, not a real GNOME or KDE session. Fuzzed. |
| `text/highlight/grammars`, `text/highlight/themes` | Every bundled grammar tokenizes a sample line to the scope it must contain (the vscode-textmate comparison is in the `text/highlight` row); every theme loads, by name and title, and styles a keyword differently from plain text; very deep nesting is bounded. |
| `text/hyphen/patterns` | All 77 bundled languages open; language tag matching; known hyphenations (en-US, en-GB, de, fr; nb is only opened). The engine is checked against libhyphen in the `text/hyphen` row. |
| `text/intern`, `unicode/width` | Unit tests. `text/intern`: the table and concurrent use. `unicode/width`: runes, emoji properties, clusters and strings as listed cases, fuzzed; the widths were not compared with another implementation. |
| `sys/mimeinfo`, `sys/sysinfo`, `sys/volume`, `sys/power`, `sys/netmon`, `sys/idle`, `sys/launcher`, `sys/screenshot`, `sys/recent` | Live tests on Windows and macOS (`RADLIB_<PACKAGE>_LIVE=1`) that compare with the system's own tools where there are any. On a Windows 11 x64 PC and a Mac (Apple silicon, macOS 27) they passed for `mimeinfo`, `sysinfo`, `volume`, `power`, `netmon`, `idle`, `launcher` and `screenshot` (on the Mac without screen capture); `recent` was skipped on both. No real suspend or resume was tried anywhere. |
| `sys/portal`, `sys/memfd` | `sys/portal` against a fake portal on a private `dbus-daemon` (settings, file chooser, OpenURI, Inhibit, print, screenshot and colour picking, a portal that goes away, unavailable; skipped without dbus-daemon), and by hand against xdg-desktop-portal 1.18.4 with KDE's (5.27), GNOME's (46) and GTK's backends, headless. `sys/memfd`: create, share and resize on Linux. |
| `sys/screenshot` | The X11 path against a fake X server (screen, areas clipped to the screen, strips, windows partly off the screen, unmapped and missing windows, cancel while the server is silent) and on Xvfb in CI (a drawn pattern read back with `Area`, `Window` and `Screen`). The portal path against a fake portal (cancel, refusal, a non-file URI, a PNG whose header claims too many pixels, a FIFO), and by hand against KDE's (5.27) and GNOME's (46) portals, headless. Pixel decoding for 24 and 32 bits per pixel in both byte orders and 10-bit channels on every OS. Windows: a live test (`RADLIB_SCREENSHOT_LIVE=1`) compares the monitors with Windows' own list and captures a window of four colours, and skips without an interactive desktop. macOS: `Pick` against a fake `screencapture`; the live test compares the monitors with `system_profiler` and checks colour profiles, and captures only where screen recording is allowed. |
| `sys/ffi`, `sys/objc` | Live calls (integers, floats, struct returns, stack arguments, error paths, stub layout and use as a method, Objective-C basics and a no-op block) that run only on macOS: on GitHub's Macs (Apple silicon) and on a real Mac (Apple silicon, macOS 27). Intel Macs (amd64) are compiled and vetted only. |
| `font/outlinetext` | Recognition of text laid out from the bundled font (rotated, symbols, touching pairs), the context deadline, 1,000 squares read as nothing in milliseconds (`BenchmarkSquares1000`), the scorer against the v0.3.1 reference code, fuzzed. Letters cut into pieces, accented letters, percent signs and underscores, DejaVu, other typefaces and widths, lost signs, hostile sizes and counts; 2,000 random filled polygons read as at most 150 runs (`TestJunkShapes`; about 1,100 with the shape checks off), and short wiring labels (L1, CR4, #14...) read at 0° and 90° in Liberation Sans and, when installed, FreeSans (`TestShortLabels`). Text drawn in FreeSans, FreeSans Bold and DejaVu Sans gives at least as many exact lines and right characters with the fill prefilter, and with the hole and solidity checks, as without them (`OUTLINETEXT_CROSSFONT=1`; counts only, not each reading or size). Measured on one plotted wiring diagram against its AutoCAD drawing (see the package doc). Experimental. |
| `math/geom` | Predicates against exact `big.Rat` evaluation on random, nearly collinear and nearly cocircular input from subnormal to near-overflow scales (and fuzzed); segment intersection kinds against an exact brute-force test (fuzzed); winding numbers against a ray-casting oracle on grid polygons; hull, simplification, Bézier and arc bounds, flattening, length, nearest point and line intersection against dense sampling and closed forms; arc transforms and SVG and bulge round trips; triangulation for an exact cover of the polygon (edges cancelled in pairs, exact areas, overlap tests) on random polygons with touching holes (fuzzed); the R-tree against brute-force search under random inserts, deletes and bulk loads, with its invariants checked (fuzzed). Not yet compared with Shewchuk's predicates.c, Clipper2 or a CAD kernel. |
| `cad/dxf`, `cad/cleanup`, `cad/drawing` | Unit tests (DXF round trip, write errors, read limits, text; MergeCollinear, arc fitting, ring union; the ACI palette and lineweights); fuzzed DXF reading. Written DXF files are audited with `ezdxf` only when `DXF_EZDXF=1`. Experimental packages. |
| `cad/render` | Each entity, colour rule, lineweight, dash pattern, text alignment and sheet checked pixel by pixel; parts of things up to 1e9 units large; parts of a picture against the whole, and the SVG drawn by image/svg against the PNG; NaN, infinite and huge values, a count of the work, and a fuzz target. Experimental. |
| `cad/dwg` | Bit codes, CRCs and checksums against the ODA spec's worked examples and R14 dumps; every written file is parsed by a strict form of `Read`, written from the spec by the writer's author (sentinels, section CRCs, object map, each object's size, end bit and CRC, every handle reference) and read back to the drawing; round trips, limits (300,000 entities, long strings, NaN and Inf rejected), fuzzed write-read round trips; `Read` against cad/dxf's reader on the same drawings, every truncation and single-byte change of a file, limits, and fuzz targets (raw bytes, changed objects with fixed CRCs, and for R2004 the decompressor, the container and changed sections in a valid container). R2004 runs the same round trips and comparisons, with lying sizes, repeated pages and wrong checksums; a test that is skipped without its private files reads four that AutoCAD 2004 saved. R2007, R2010, R2013 and R2018 run the same round trips, comparisons and damage, with the Reed-Solomon code, padding and check data of R2007 worked out again, and, skipped without them, 101 public drawings that AutoCAD saved, 58 of them compared with their DXF, also with `Expand`, which has tests of its own for block cycles, deep nesting, huge arrays and wrong handles, and a fuzz target. Values the spec leaves open are pinned to bytes AutoCAD 2004 wrote (PROVENANCE.md, "Observed"). Experimental. |
| `media` | The package example only; formats are in the `media/matroska`, `media/mp4` and `media/ogg` rows. |
| `net/socks` | The dialer, all four schemes, on loopback against OpenSSH 9.6's `ssh -D`, Dante 1.4.3 (open and with a password) and microsocks 1.0.3, the odd answers matched against curl 8.5.0; `Server` against curl 8.5.0 (`curl_test.go`), Go's `net/http`, netcat and Chrome, and with radlib's `net/ssh` as its dialer against OpenSSH's sshd. No GSSAPI, BIND or UDP to check. Fuzzed. |
| `net/sysproxy` | GNOME only, on a headless private bus: the portal path against xdg-desktop-portal 1.18 (manual settings, PAC scripts, settings changed while running) and the dconf reader's answers against GLib 2.80's `GProxyResolver`. The KDE reader reads `kwriteconfig5`'s files; the Windows reader has run on a PC with automatic detection only; the macOS reader has not run. |
| `net/netrc` | curl 8.23.0's netrc test cases (`curl_test.go`), except those that pick an entry by user name, which the package has no call for. 6,000 random files gave the same login and password as curl 8.23.0, apart from the documented comment after other tokens and one comment line inside a quoted value. Fuzzed. |
| `net/airplay` | A speaker in the tests that decrypts and decodes every packet and works out when it is heard: both kinds of stream together, pause, jump, gaps, lost packets, a refused anchor, its own clock; six hours of clock drift and an hour of live sound in fast motion. Fuzzed. RadMusic's sender, which the realtime stream comes from, has played on a HomePod mini, a Mac and an Apple TV with a delay of 1.5 s. This package was checked by ear on one HomePod mini only (both kinds of stream, pause, resume, jump, 300 ms delay), and Shairport Sync 4.3.7 played its realtime stream into a file. |
| `net/dlna` | Fake devices on loopback: discovery and which addresses are taken, hostile and broken XML, redirects, paging, every renderer command. Search answers and listings fuzzed. With `RADLIB_DLNA=server/renderer`, MiniDLNA 1.3.3 (browse, search, cover, subtitles, a film played by `media/player/remote`) and gmediarender 0.1 (load, play, pause, seek, stop, volume). Not yet tried with a TV or a NAS. |
| `auth/homekit` | The SRP values that Apple's HomeKit ADK tests with; pairing, verifying and the encrypted connection with pair_ap and HAP-python 6.0.1 (`interop_test.go`, run by hand); damaged and hostile answers against an accessory in the test. Through RadMusic also with AirPlay receivers made by Apple: `SetupTransient` with a HomePod mini and a Mac, pairing with a PIN with an Apple TV. |
| `auth/sasl` | The exchanges printed in RFC 2195, 4616, 4954, 5034, 7628 and 9051; Dovecot 2.3.21 accepts every mechanism, with and without an initial response, and refuses a wrong secret (`dovecot_test.go`, run by setting `RADLIB_SASL_DOVECOT`), its OAuth tokens checked by a local stand-in for a token server. Not run against Google or Microsoft. Fuzzed. |
| `net/retry` | The limiter lets through and waits exactly as `golang.org/x/time/rate` v0.16.0 does on 800,000 random calls without cancelled waits; with them it gives back less (only the last waiter's tokens), and no window of 20,000 random schedules passes rate and burst, where x/time's refund passes them in some. RFC 9110's Retry-After examples and HTTP date forms; backoff ceilings and full jitter against the formula with a fake clock. Fuzzed. |
| `crypto/age` | The age vectors of the C2SP CCTV suite (the post-quantum ones are skipped), and files exchanged both ways with age 1.1.1 on Linux. |
| `text/editorconfig` | The EditorConfig core tests (editorconfig-core-test), but for the command-line ones; past them, what editorconfig-core-py and editorconfig-vim do. |
| `encoding/terminfo` | ncurses 6.4's `infocmp` on the entries a Debian system installs and on RadTerm's own. |
| `encoding/uuid` | `NewV5` against the RFC 9562 example and Python 3.13's `uuid`; the layout of `NewV7` against the RFC's example. Run on Linux only (amd64 and 386). |
| `sys/proc` | Tested on Linux, macOS and Windows, with structure offsets from the system headers. Stopping a console program gracefully is not tested on Windows. |
| `sys/term` | Linux and macOS on ptys from `sys/pty`, never on a real terminal; the Windows console code was tried by hand only, through `lineedit` and `progress`. |
| `sys/serial` | Linux against pseudo-terminals, which do not act on baud rate, parity or modem lines; Windows against a USB RS-232 adapter and a drive; macOS on a Mac against pseudo-terminals only. |
| `sys/trash` | The freedesktop.org trash on Linux (home trash, `$topdir` rules, collisions, encoding), the sandbox route against a fake portal only; the Recycle Bin and the Finder's Trash by hand on real machines, not by a test. |
| `app/settings` | Linux, two stores on one file and reloads through `sys/fswatch` included; the Windows and macOS paths on GitHub's machines only. |
| `app/logging` | Rotation by a second File and concurrent writers on Linux; macOS and Windows on GitHub's machines only. |
| `app/crash` | Crashes in a child process (panics in goroutines, a fatal error, `crash.Go`) on Linux and on GitHub's Windows and macOS machines, not on a real one. |
| `auth/oauth2`, `auth/oidc` | Keycloak 26.8.4 and Dex, each run locally; no hosted provider, and not the OpenID conformance suite. |

The SSH and HTTP/3 interop tests need a reference server and skip unless
`SSH_TEST_ADDR` or `H3_TEST_ADDR` is set.
[internal/interop/README.md](internal/interop/README.md) explains how to run
them. Without those servers the hermetic coverage of `net/ssh`, `net/quic`
and `net/http3` is low, because there is no in-process server yet.

Parsers that take untrusted bytes have fuzz targets (`go test -fuzz`):
brotli and zstd (decoding, with and without a window limit, and encoder round trips), zstd dictionaries,
seekable xz and zstd, deflate64, lz4, snappy, lzma (and its encoder), xz,
bzip2 (round trip), ppmd (decoding and round trip), 7z, webp,
intl/number, intl/datetime (options and raw patterns), apng, gif, exif, jpegmeta, woff, hpack, qpack, ntlm, pkcs8, pkcs12, ocsp, sfnt, shape (text and corrupted fonts), mimesniff,
regex, textenc, norm, segment, linebreak, bidi, intl/collate (rules and
comparison order), sse, html (parse, serialize, fragments), css (parse and serialize round trip), toml, yaml and ini (parse, encode and parse again), sqlite (whole files, and WAL files), the kv file format, wav, flac, mp3 (files, frames and tracks) and the audio filters of media/audio/dsp.

## Regenerating data

Unicode tables are generated from the Unicode Character Database:

```
internal/ucd/fetch.sh /tmp/ucd 18.0.0   # downloads UCD 18.0.0 from a pinned unicodetools commit
cd unicode/norm && go run gen.go -ucd /tmp/ucd -version 18.0.0
```

Do the same in each package that has a `gen.go` (`unicode/*`, `net/idna`,
`text/regex`, `text/textenc`). The Public Suffix List is refreshed with the
`curl` command at the top of `net/psl/psl.go`.

CLDR data for the `intl` packages comes from the cldr-json release:

```
internal/cldr/fetch.sh /tmp/cldr        # CLDR 48.2 JSON, metaZones.xml, ICU zoneinfo64
cd intl/number && go run gen.go -cldr /tmp/cldr
```

Each `intl` package with a `gen.go` takes the same flag. The Node scripts in
`intl/*/testdata` regenerate the reference corpora (`node node_datetime.js`).

## Working on RadLib (radgo)

- Put a new package under the domain it belongs to. Add a domain directory
  only when nothing fits.
- Keep to the rules at the top: standard library only, no cgo.
- A package that implements a standard ships that standard's test suite in
  its `testdata` and passes all of it.
- Anything that reads untrusted bytes gets a fuzz target and a look at how
  it behaves on a megabyte of the worst input you can think of.
- Before pushing, from the radgo root: `gofmt`, `go vet ./...`,
  `GOARCH=arm64 go vet ./...`, `GOOS=darwin go vet ./...` and `go test ./...`.
- radgo is one Go module. RadLib code never imports RadUI, and there is no
  go.mod bump or re-pin.
- Check the exported API against the last tag from the root with
  `go run ./radlib/internal/apicompat -only-breaks`. It covers RadLib and
  RadUI together; the allowlist is [api-breaks.txt](../api-breaks.txt).
  A new name of a Stable package also fails it unless its doc comment says
  `Experimental:` or [api-new.txt](../api-new.txt) lists it.
- Work goes on a short-lived branch off `main`; see
  [.agent/PROJECT.md](../.agent/PROJECT.md#branches-and-access).

## Support and security

- [SUPPORT.md](../SUPPORT.md): supported Go versions, platforms and versions.
- [SECURITY.md](../SECURITY.md): how to report a vulnerability privately.

## License

MIT, see [LICENSE](../LICENSE). Third-party notices are in [NOTICE](../NOTICE).
