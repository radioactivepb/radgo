# RadLib package index

One line per package, from its package comment. Use `go doc <import path>` for the full overview and examples.

| Package | Summary |
|---|---|
| [`app/build`](../app/build) | replaces a Makefile with an ordinary Go program. |
| [`app/cli`](../app/cli) | runs a tree of commands whose flags are standard flag.FlagSets, with generated help and environment variable fallbacks. |
| [`app/crash`](../app/crash) | keeps what a desktop program printed when it crashed and hands it back as a Report on the next start, so a GUI program that panics no longer just disappears. |
| [`app/cron`](../app/cron) | parses cron schedules and runs jobs on them: the background work of services and desktop apps, such as nightly backups, hourly syncs, cleanups, reminders and scheduled downloads. |
| [`app/install`](../app/install) | installs a program for the current user, without administrator rights, and uninstalls it. |
| [`app/install/setup`](../app/install/setup) | is the program inside the Windows setup programs that app/build's Builder.WindowsInstaller makes; a program does not import it. |
| [`app/instance`](../app/instance) | keeps a program to one running instance per user and lets later launches talk to it: the usual behaviour of desktop apps, where opening a file or a link while the app runs hands it to the window already open instead of starting a second copy. |
| [`app/logging`](../app/logging) | gives log/slog two things it lacks: a log file that rotates itself, and a readable, coloured handler for terminals. |
| [`app/pack`](../app/pack) | builds distributable application packages from Go programs: macOS .app bundles (with Info.plist, icons, URL schemes and document types), universal macOS binaries and .icns icons, AppImages, and Flatpak manifests, plus the Freedesktop desktop entry and AppStream metainfo they carry. |
| [`app/settings`](../app/settings) | keeps an application's settings in a Go struct and in a TOML file in the user's configuration folder: typed, layered, saved safely, and kept in step with the file when it changes outside the program. |
| [`app/undo`](../app/undo) | keeps an undo and redo history for an app's documents: the Edit menu's Undo and Redo for a drawing, an image, a file manager's moves and renames, a settings page or any table or tree editor. |
| [`app/update`](../app/update) | keeps a desktop program up to date from a signed release manifest: it checks for a newer version, downloads it (or a small binary patch against the installed version), verifies it, and swaps it in atomically. |
| [`archive/extract`](../archive/extract) | unpacks archives into a directory safely: ZIP (with the methods and encryption of archive/zipx), 7z, tar, and tar or single files compressed with gzip, bzip2, xz, Zstandard or LZ4. |
| [`archive/sevenzip`](../archive/sevenzip) | reads and writes 7z archives. |
| [`archive/squashfs`](../archive/squashfs) | writes SquashFS 4.0 file system images, the format of AppImages, Snap packages and many live and embedded systems. |
| [`archive/zipx`](../archive/zipx) | extends the standard library's archive/zip, which reads and writes ZIP64 but only stores and deflates and cannot decrypt. |
| [`auth/homekit`](../auth/homekit) | pairs with HomeKit accessories and AirPlay 2 receivers, and encrypts the connection to them. |
| [`auth/jose`](../auth/jose) | implements JSON Object Signing and Encryption: JSON Web Keys (RFC 7517, thumbprints from RFC 7638 and RFC 9278), JSON Web Signature (RFC 7515, unencoded payloads from RFC 7797), JSON Web Encryption (RFC 7516) and the algorithms of RFC 7518 and RFC 8037 that the Go standard library can back. |
| [`auth/jwt`](../auth/jwt) | implements JSON Web Tokens (RFC 7519) on top of auth/jose, following the JWT best current practices of RFC 8725: the verifier names the accepted algorithms, "alg": "none" is never accepted, the "typ" header can be required (explicit typing), and claims are validated with a small, explicit clock skew. |
| [`auth/oauth2`](../auth/oauth2) | is an OAuth 2.0 client (RFC 6749) for apps and services: the authorization code grant with PKCE (RFC 7636), refresh tokens, client credentials, the device authorization grant (RFC 8628) for TVs and CLIs, a loopback redirect listener for desktop apps (RFC 8252), token revocation (RFC 7009), introspection (RFC 7662) and authorization server metadata (RFC 8414). |
| [`auth/oidc`](../auth/oidc) | is an OpenID Connect relying party: discovery (OpenID Connect Discovery 1.0), a JWKS cache that follows key rotation, ID token validation (OpenID Connect Core 1.0 section 3.1.3.7, with nonce, at_hash, c_hash, azp and max_age checks), the UserInfo endpoint, and RP-initiated logout URLs. |
| [`auth/sasl`](../auth/sasl) | implements the client side of the SASL mechanisms (RFC 4422) that mail and chat servers offer: PLAIN, LOGIN, CRAM-MD5, XOAUTH2 and OAUTHBEARER. |
| [`auth/webauthn`](../auth/webauthn) | is the relying party (server) side of Web Authentication Level 3: passkeys and security keys. |
| [`cad/cleanup`](../cad/cleanup) | turns raw vector geometry, such as the paths of a PDF drawing, into clean CAD geometry, so that one line drawn in the source becomes one entity: it recognises arcs and circles in flattened polylines and Bézier curves, merges collinear, overlapping and duplicate segments and touching arcs, joins connected pieces into chains for polylines, and merges polygons that tile a region into its outline. |
| [`cad/drawing`](../cad/drawing) | is a neutral 2D CAD drawing model: entities (lines, polylines with bulges, arcs, circles, ellipses, splines, single-line text and solid hatches) with their layer, colour and line style, plus the layer, linetype and text style tables they refer to. |
| [`cad/dwg`](../cad/dwg) | writes AutoCAD DWG files from the model in cad/drawing, and reads them back. |
| [`cad/dxf`](../cad/dxf) | reads and writes AutoCAD DXF files in the ASCII form, from and to the model in cad/drawing. |
| [`cad/render`](../cad/render) | draws a CAD drawing, or one of its sheets, on a gfx.Canvas: in a window, as a PNG, an SVG or a page of a PDF. |
| [`compress/bcj`](../compress/bcj) | implements the branch/call/jump (BCJ) filters of xz and 7z, which make machine code compress better by turning relative branch targets into absolute ones, and the Delta filter for sampled data. |
| [`compress/brotli`](../compress/brotli) | implements a Brotli encoder and decoder (RFC 7932) using only the Go standard library. |
| [`compress/bsdiff`](../compress/bsdiff) | creates and applies binary patches in the BSDIFF40 format of Colin Percival's bsdiff 4, as written by bsdiff(1) and read by bspatch(1). |
| [`compress/bzip2`](../compress/bzip2) | implements a bzip2 encoder. |
| [`compress/deflate64`](../compress/deflate64) | decodes Deflate64, PKWARE's "enhanced deflate" (ZIP compression method 9), which 7-Zip and Windows Explorer write for large ZIP files. |
| [`compress/lz4`](../compress/lz4) | implements the LZ4 block format and the LZ4 frame format (https://github.com/lz4/lz4/tree/dev/doc), compatible with the lz4 command-line tool and liblz4. |
| [`compress/lzma`](../compress/lzma) | implements LZMA and LZMA2, the compression methods of the xz and 7z formats: raw streams, the legacy .lzma ("LZMA_Alone") file format, and LZMA2 chunk streams. |
| [`compress/ppmd`](../compress/ppmd) | implements PPMd variant H (PPMdH) with the range coder used by 7-Zip (method 030401), and PPMd variant I revision 1 (PPMdI) with the carry-less range coder used by ZIP method 98 (NewReaderI, NewWriterI), as encoders and decoders. |
| [`compress/snappy`](../compress/snappy) | implements Google's Snappy compression: the block format and the framing format (https://github.com/google/snappy), compatible with the reference library and with python-snappy. |
| [`compress/xz`](../compress/xz) | reads and writes the .xz file format (https://tukaani.org/xz/xz-file-format.txt): LZMA2 compression with optional BCJ and Delta filters, CRC32, CRC64 or SHA-256 integrity checks, multiple blocks and concatenated streams. |
| [`compress/zstd`](../compress/zstd) | implements a Zstandard encoder and decoder (RFC 8878), including dictionaries, the seekable format and the dictionary-compressed HTTP coding (dcz), using only the Go standard library. |
| [`crypto/age`](../crypto/age) | encrypts and decrypts files in the age v1 format (C2SP age, https://age-encryption.org/v1), readable and writable by the age and rage tools: to X25519 public keys ("age1...") or with a passphrase (scrypt), in binary or ASCII-armored form. |
| [`crypto/argon2`](../crypto/argon2) | implements the Argon2 memory-hard password hash and key derivation function, version 1.3 (RFC 9106), and its PHC string format for storing password hashes. |
| [`crypto/bcrypt`](../crypto/bcrypt) | implements the bcrypt password hash of Provos and Mazieres ("A Future-Adaptable Password Scheme", USENIX 1999), as in OpenBSD. |
| [`crypto/blake2b`](../crypto/blake2b) | implements the BLAKE2b hash (RFC 7693), with optional keying (as a MAC) and any digest size from 1 to 64 bytes. |
| [`crypto/chacha20poly1305`](../crypto/chacha20poly1305) | implements the ChaCha20 stream cipher and the ChaCha20-Poly1305 AEAD (RFC 8439) using only the Go standard library. |
| [`crypto/cose`](../crypto/cose) | implements the parts of CBOR Object Signing and Encryption (RFC 9052, RFC 9053) that apps meet most: COSE_Key public keys (as WebAuthn, passkeys and CWTs carry them) and COSE_Sign1 signed messages. |
| [`crypto/md4`](../crypto/md4) | implements MD4 (RFC 1320). |
| [`crypto/minisign`](../crypto/minisign) | signs and verifies files in the format of Frank Denis's minisign tool, which signify, rsign2, Tauri's updater and many release pipelines also use. |
| [`crypto/ocsp`](../crypto/ocsp) | parses and verifies OCSP responses (RFC 6960), such as the ones a TLS server staples to its handshake. |
| [`crypto/pkcs12`](../crypto/pkcs12) | reads PKCS#12 (.p12 / .pfx) files: the private key, its certificate and any CA certificates. |
| [`crypto/pkcs8`](../crypto/pkcs8) | decrypts password-protected private keys: PKCS#8 "ENCRYPTED PRIVATE KEY" (PBES2 with PBKDF2 and AES-CBC or 3DES-CBC) and legacy OpenSSL PEM encryption (Proc-Type: 4,ENCRYPTED). |
| [`crypto/scrypt`](../crypto/scrypt) | implements the scrypt key derivation function (RFC 7914). |
| [`doc/docx`](../doc/docx) | reads and writes Word documents (.docx, Office Open XML WordprocessingML) and converts them to and from Markdown. |
| [`doc/epub`](../doc/epub) | reads and writes EPUB e-books (EPUB 2 and 3). |
| [`doc/markdown`](../doc/markdown) | parses CommonMark and GitHub Flavored Markdown into a syntax tree and renders it as HTML; converts HTML to Markdown (FromHTML). |
| [`doc/odf`](../doc/odf) | reads OpenDocument text documents and spreadsheets (.odt, .ods, their templates, and the flat XML .fodt and .fods), as written by LibreOffice, OpenOffice, Google Docs and Microsoft Office. |
| [`doc/pdf`](../doc/pdf) | reads and writes PDF files. |
| [`doc/rtf`](../doc/rtf) | reads Rich Text Format documents (.rtf), as written by Word, WordPad, LibreOffice, TextEdit and many other programs, into the doc/docx document model. |
| [`doc/xlsx`](../doc/xlsx) | reads and writes Excel workbooks (.xlsx, Office Open XML SpreadsheetML). |
| [`encoding/cbor`](../encoding/cbor) | implements CBOR, the Concise Binary Object Representation (RFC 8949), with the same Marshal/Unmarshal shape as encoding/json. |
| [`encoding/desktopentry`](../encoding/desktopentry) | reads and writes freedesktop.org desktop entry files: the .desktop files that put programs in application menus, register URL schemes and file types, and start programs at login, and files in the same format such as mimeapps.list. |
| [`encoding/feed`](../encoding/feed) | reads web feeds — RSS 0.9x and 2.0, RSS 1.0 (RDF), Atom 1.0 and JSON Feed 1.0 and 1.1 — into one Feed and Item model, with the podcast extensions apps need, and reads and writes OPML 2.0 subscription lists. |
| [`encoding/ics`](../encoding/ics) | reads and writes iCalendar files (RFC 5545), the .ics format of calendar invitations, exports and subscriptions. |
| [`encoding/ini`](../encoding/ini) | reads and writes INI files. |
| [`encoding/jsonc`](../encoding/jsonc) | reads JSON with comments and trailing commas (JSONC), the dialect of VS Code settings, tsconfig.json, devcontainer.json and many other configuration files that people edit by hand. |
| [`encoding/msgpack`](../encoding/msgpack) | reads and writes MessagePack, the compact binary serialization format specified at https://github.com/msgpack/msgpack/blob/master/spec.md (all formats, extension types and the timestamp extension). |
| [`encoding/plist`](../encoding/plist) | reads and writes Apple property lists in the XML and binary (bplist00) formats: Info.plist files in app bundles, launchd job definitions, and preference files. |
| [`encoding/sqlite`](../encoding/sqlite) | reads SQLite database files without SQLite. |
| [`encoding/terminfo`](../encoding/terminfo) | reads compiled terminfo entries, the files that ncurses' tic writes and that programs look up by $TERM (term(5), "Storage format"): both the classic format with 16-bit numbers (magic 0432) and the format with 32-bit numbers that ncurses 6.1 and later write when a number does not fit in 16 bits (magic 01036), each with the extended section of user-defined capabilities that tic -x adds. |
| [`encoding/toml`](../encoding/toml) | reads and writes TOML 1.1 and 1.0 documents. |
| [`encoding/urilist`](../encoding/urilist) | reads and writes text/uri-list (RFC 2483, section 5), the format of dragged and copied files on Linux desktops, together with the clipboard formats file managers use to tell "cut" from "copy". |
| [`encoding/uuid`](../encoding/uuid) | generates, parses and formats UUIDs (RFC 9562): random version 4, time-ordered version 7 and name-based version 5 (SHA-1). |
| [`encoding/vcard`](../encoding/vcard) | reads and writes vCard contact files: versions 2.1 (the Internet Mail Consortium's vCard 2.1, still what phones send over Bluetooth PBAP), 3.0 (RFC 2425 and RFC 2426) and 4.0 (RFC 6350). |
| [`encoding/yaml`](../encoding/yaml) | reads and writes YAML 1.2. |
| [`font/color`](../font/color) | reads the colour glyph tables of OpenType fonts: COLR (versions 0 and 1) with its CPAL palettes, CBDT/CBLC colour bitmaps and Apple's sbix bitmaps. |
| [`font/fontconfig`](../font/fontconfig) | reads a Linux user's font settings without cgo, without libfontconfig and without running fc-match: fontconfig's configuration files (fonts.conf and the files it includes) and the desktop's own font settings (GNOME through the settings portal, KDE from kdeglobals). |
| [`font/outlinetext`](../font/outlinetext) | recognises text that was drawn as filled glyph outlines rather than as text, as PDF plots of CAD drawings often are (AutoCAD through a PostScript printer driver, for one), and turns it back into characters with their position, size and angle. |
| [`font/sfnt`](../font/sfnt) | parses TrueType and OpenType font files (.ttf, .otf and .ttc collections): glyph outlines from both glyf and CFF tables, character mapping, metrics, kerning and names. |
| [`font/shape`](../font/shape) | turns text into positioned glyphs using a font's OpenType layout tables (GSUB, GPOS, GDEF and the legacy kern table). |
| [`font/sysfont`](../font/sysfont) | finds the fonts installed on the system: it scans the platform's font directories, reads each font's names and style without loading its glyphs, and matches requests by family, weight and slant. |
| [`font/woff`](../font/woff) | unwraps WOFF 1.0 and WOFF 2.0 web fonts into plain sfnt (TrueType/OpenType) bytes that font/sfnt can parse. |
| [`hash/xxhash`](../hash/xxhash) | implements the XXH32, XXH64, XXH3 (64-bit) and XXH128 non-cryptographic hash functions (https://github.com/Cyan4973/xxHash). |
| [`image/anim`](../image/anim) | holds the animation model shared by the animated image decoders (image/gifanim, image/apng, image/webp) and a compositor that turns a sequence of frames into full canvases. |
| [`image/apng`](../image/apng) | decodes animated PNG (APNG) files on top of the standard library's image/png, which only returns the default image. |
| [`image/avif`](../image/avif) | decodes AVIF images: still images (including grids, alpha, premultiplied alpha and the clap/irot/imir transforms) and image sequences (animated AVIF), with ICC, EXIF and XMP metadata. |
| [`image/bmp`](../image/bmp) | decodes and encodes Windows and OS/2 bitmap files (BMP) and headerless device-independent bitmaps (DIBs, as found inside ICO and CUR files and on the Windows clipboard as CF_DIB and CF_DIBV5), the way Chromium and Firefox display them. |
| [`image/colorspace`](../image/colorspace) | converts sRGB colours to and from the cylindrical and perceptual models colour pickers and CSS use (HSV, HSL, HWB, OKLab, OKLCH, CIE Lab and LCH), and parses and formats CSS colours (CSS Color Module Level 4: hex, named colours, rgb(), hsl(), hwb(), lab(), lch(), oklab(), oklch()). |
| [`image/docscan`](../image/docscan) | turns a photo or scan of a paper document into a clean, flat, upright grayscale image and a black-and-white ink image, ready for vectorizing or text recognition. |
| [`image/exif`](../image/exif) | reads EXIF metadata (the TIFF structure inside a JPEG APP1 segment, a PNG eXIf chunk or a WebP EXIF chunk) and applies the Orientation tag to an image, as browsers do for image-orientation: from-image. |
| [`image/gfx`](../image/gfx) | is a CPU rasterizer that draws into a 32-bit framebuffer. |
| [`image/gfx/colorglyph`](../image/gfx/colorglyph) | draws the colour glyphs of a font (emoji, colour icons) onto a gfx canvas. |
| [`image/gfx/filtergraph`](../image/gfx/filtergraph) | runs SVG and CSS filter graphs on gfx surfaces. |
| [`image/gifanim`](../image/gifanim) | decodes animated GIFs into the shared animation model (image/anim) with the leniency browsers show. |
| [`image/icc`](../image/icc) | reads ICC colour profiles (versions 2 and 4) and converts colours between them. |
| [`image/ico`](../image/ico) | decodes and encodes Windows icon (ICO) and cursor (CUR) files: the directory, entries stored as BMP (DIB with AND mask) or PNG, cursor hot spots, and the choice of entry for a size and device pixel ratio. |
| [`image/imghash`](../image/imghash) | computes small fingerprints of images: perceptual hashes for finding near-duplicates, BlurHash strings for compact placeholders, and dominant colours for palettes and accent colours. |
| [`image/iptc`](../image/iptc) | reads and writes IPTC-IIM metadata, the record format news agencies defined and Photoshop embeds in JPEG and TIFF files: titles, captions, keywords, bylines, copyright notices and locations. |
| [`image/jbig2`](../image/jbig2) | decodes JBIG2 (ITU-T T.88), the coding of black and white pictures that scanners and archives use for the pages of a PDF. |
| [`image/jpegmeta`](../image/jpegmeta) | reads the metadata of a JPEG file that the standard library's image/jpeg does not expose: the frame type (baseline, progressive, arithmetic), the embedded ICC profile (reassembled from its APP2 chunks), EXIF and XMP (APP1), the EXIF orientation, JFIF density and the Adobe APP14 color transform. |
| [`image/jpx`](../image/jpx) | decodes JPEG 2000 pictures (ITU-T T.800, ISO/IEC 15444-1): JP2 files and bare codestreams, as archives, maps, medical pictures and the JPXDecode images of PDF files have them. |
| [`image/jxl`](../image/jxl) | decodes JPEG XL images (ISO/IEC 18181): still pictures and animations, lossy and lossless, with up to 16 bits for each color, and the original JPEG file of a picture that was packed from one. |
| [`image/meta`](../image/meta) | finds the metadata in image files and reads it as one summary: title, description, keywords, creators, copyright, rating, capture time, GPS position, camera and exposure, merged from EXIF, XMP and IPTC the way the Metadata Working Group recommends. |
| [`image/qr`](../image/qr) | encodes and decodes QR codes (ISO/IEC 18004, Model 2, versions 1 to 40). |
| [`image/sixel`](../image/sixel) | decodes DEC sixel graphics, the bitmap format terminals such as xterm, foot, WezTerm and the VT340 accept inside a DCS string. |
| [`image/svg`](../image/svg) | parses SVG images and renders them with image/gfx. |
| [`image/tiff`](../image/tiff) | reads and writes TIFF images (TIFF 6.0 baseline plus the common extensions): every page of a file, strips and tiles, the usual compressions, and 1- to 16-bit samples. |
| [`image/vectorize`](../image/vectorize) | turns black-and-white line drawings into geometry: straight lines, circular arcs, full circles and filled dots, each one a single shape rather than a staircase of short segments. |
| [`image/webp`](../image/webp) | decodes WebP images: lossy (VP8), lossless (VP8L), alpha (ALPH), animation (ANIM/ANMF) and the ICC, EXIF and XMP metadata chunks. |
| [`image/xcursor`](../image/xcursor) | reads XCursor files, the cursor format of X11 and Wayland cursor themes, and finds cursors in installed themes the way libXcursor does. |
| [`image/xmp`](../image/xmp) | reads and writes XMP metadata packets (ISO 16684-1): the RDF/XML that cameras, photo editors and PDF tools embed for titles, descriptions, keywords, creators, rights, ratings and much more. |
| [`intl/collate`](../intl/collate) | compares strings in language-sensitive order, as ECMA-402 Intl.Collator does: the Unicode Collation Algorithm with the CLDR root collation and CLDR/ICU locale tailorings. |
| [`intl/datetime`](../intl/datetime) | formats dates and times for a locale as ECMA-402 Intl.DateTimeFormat does in V8 (Node, Chrome): the same option model, ICU's DateTimePatternGenerator skeleton matching, and ICU's SimpleDateFormat field formatting and time zone names, over CLDR 48.2 Gregorian calendar and time zone data. |
| [`intl/displaynames`](../intl/displaynames) | returns localized names of languages, regions, scripts, currencies, calendars and date-time fields as ECMA-402 Intl.DisplayNames does in V8 (Node, Chrome): ICU's LocaleDisplayNames name composition ("Chinese (Traditional, Hong Kong SAR China)"), its dialect names ("Canadian French"), short forms and substitution, over CLDR 48.2 data. |
| [`intl/duration`](../intl/duration) | formats durations for a locale as ECMA-402 Intl.DurationFormat does ("1 hr, 2 min and 3 sec", "1:02:03"), built on intl/number (unit formatting) and intl/list (unit lists), with the digital-style separator from CLDR's time separator symbol. |
| [`intl/list`](../intl/list) | formats lists for a locale as ECMA-402 Intl.ListFormat does ("a, b, and c"), from CLDR 48.2 listPatterns, including ICU's Spanish and Hebrew conjunction adjustments. |
| [`intl/locale`](../intl/locale) | parses, canonicalizes and resolves Unicode locale identifiers (UTS #35, as used by ECMA-402 Intl): BCP 47 syntax with Unicode extensions, CLDR alias replacement, likely subtags (Maximize and Minimize), parent locales for data fallback, and lookup matching. |
| [`intl/message`](../intl/message) | formats ICU MessageFormat (version 1) patterns and keeps catalogs of translated messages. |
| [`intl/number`](../intl/number) | formats numbers for a locale as ECMA-402 Intl.NumberFormat does, from CLDR 48.2 data: decimal, percent, currency and unit styles; standard, scientific, engineering and compact notation; every rounding and sign option; and formatToParts. |
| [`intl/plural`](../intl/plural) | selects CLDR plural categories (UTS #35 Part 3 "Language Plural Rules"), cardinal and ordinal, from a number's decimal form, and resolves plural ranges. |
| [`intl/po`](../intl/po) | reads and writes GNU gettext catalogs: PO files, the text format translators and platforms such as Weblate work in, and the compiled MO files, and loads them into intl/message catalogs. |
| [`intl/reltime`](../intl/reltime) | formats relative times for a locale as ECMA-402 Intl.RelativeTimeFormat does ("in 3 days", "yesterday"), from CLDR 48.2 dateFields. |
| [`math/geom`](../math/geom) | is 2D computational geometry in float64: points and affine transforms, rectangles, segments and lines, polylines and polygons with holes, quadratic and cubic Bézier curves, elliptical arcs, the algorithms built on them (exact orientation and in-circle predicates, segment and curve intersection, point-in-polygon, area and centroid, convex hull, simplification, flattening), polygon boolean operations, offsets and Minkowski sums, triangulation and an R-tree spatial index for hit testing and culling over many shapes. |
| [`media`](../media) | holds the types shared by the container packages (media/mp4, media/matroska, media/ogg) and the codecs: tracks, packets and the codec names that tie a track to its decoder. |
| [`media/aac`](../media/aac) | decodes AAC, the sound of most .m4a files and of most videos: AAC-LC, HE-AAC and HE-AAC v2, from .m4a, .mp4, .caf and .aac files and from tracks of MP4, QuickTime, Matroska and Core Audio Format files. |
| [`media/ac3`](../media/ac3) | decodes AC-3 (Dolby Digital) and E-AC-3 (Dolby Digital Plus), the sound of DVDs, Blu-ray discs, digital television and many videos, from .ac3, .eac3, .mp4 and .mov files and from tracks of video files. |
| [`media/aiff`](../media/aiff) | reads AIFF and AIFF-C audio files (.aif, .aiff, .aifc), the format of Apple's computers that is like WAVE with the bytes the other way round. |
| [`media/alac`](../media/alac) | decodes Apple Lossless (ALAC): .m4a and .caf files, and tracks of MP4, QuickTime, Matroska and Core Audio Format files. |
| [`media/audio`](../media/audio) | holds what the audio decoders (media/aac, media/ac3, media/aiff, media/alac, media/wav, media/flac, media/mp3, media/opus, media/speex, media/vorbis, media/wavpack) share: the description of a stream, the channel layout, and the small interfaces that decoders, filters and playback use to pass samples along. |
| [`media/audio/dsp`](../media/audio/dsp) | has the filters between an audio decoder and what takes its samples: a sample rate converter, a channel mapper, a gain with a limiter, a tempo changer and a mixer. |
| [`media/avi`](../media/avi) | reads AVI files (RIFF, with the OpenDML extension that lets them pass 2 GB). |
| [`media/caf`](../media/caf) | reads Core Audio Format files (.caf), Apple's container for sound, with one audio track: linear PCM, AAC, Apple Lossless, Opus, MP3 and FLAC. |
| [`media/demux`](../media/demux) | opens a video or sound file without knowing what kind of file it is: MP4 and QuickTime, Matroska and WebM, Ogg, MPEG transport streams, MPEG program streams (.mpg, .vob), FLV and AVI. |
| [`media/flac`](../media/flac) | decodes FLAC audio (RFC 9639): .flac files, and FLAC inside Ogg, Matroska and MP4. |
| [`media/flv`](../media/flv) | reads FLV files (Flash Video), as recorders of live streams still write them, with the codecs of the first FLV and those that enhanced RTMP added. |
| [`media/dash`](../media/dash) | plays MPEG-DASH (ISO/IEC 23009-1): the .mpd manifests that name a video's segments, in several qualities, on a web server. |
| [`media/hls`](../media/hls) | plays HTTP Live Streaming (RFC 8216): the .m3u8 playlists that name a video's segments, transport streams or fragmented MP4, on a web server. |
| [`media/matroska`](../media/matroska) | reads and writes Matroska (.mkv, .mka) and WebM files. |
| [`media/mp3`](../media/mp3) | decodes MPEG audio: Layers I, II and III (.mp1, .mp2 and .mp3 files) of MPEG-1 (ISO 11172-3) and MPEG-2 (ISO 13818-3), and Layer III of the unofficial MPEG-2.5, from such files and from tracks of Matroska and MP4 files. |
| [`media/mp4`](../media/mp4) | reads and writes MP4 files (ISO/IEC 14496-12 ISOBMFF and 14496-14), including QuickTime .mov files and fragmented MP4 as used by DASH, HLS and Media Source Extensions. |
| [`media/mpegps`](../media/mpegps) | reads MPEG program streams (ISO/IEC 11172-1 and 13818-1): .mpg and .mpeg files, Video CDs and the .vob files of DVDs. |
| [`media/mpegts`](../media/mpegts) | reads MPEG transport streams (ISO/IEC 13818-1): .ts files, the .m2ts and .mts files of cameras and Blu-ray discs, broadcast recordings and the segments of HTTP live streams. |
| [`media/ogg`](../media/ogg) | reads and writes Ogg files (RFC 3533) with the Opus (RFC 7845), Vorbis, FLAC, Theora and (reading only) Speex mappings. |
| [`media/opus`](../media/opus) | decodes Opus audio (RFC 6716 with the changes of RFC 8251) from .opus files, from tracks of WebM, Matroska and MP4 files, and from single packets of a network. |
| [`media/player`](../media/player) | plays video and sound files: it reads the container, decodes picture and sound, plays the sound and says which picture belongs to it. |
| [`media/player/remote`](../media/player/remote) | opens a video or sound on a web server for media/player: a file, or a stream of the HTTP Live Streaming (.m3u8) or MPEG-DASH (.mpd) kind. |
| [`media/speex`](../media/speex) | decodes Speex speech: .spx files and the Speex tracks of FLV files, narrowband, wideband and ultra-wideband. |
| [`media/subtitle`](../media/subtitle) | reads subtitles and gives them as timed cues: SubRip (.srt), WebVTT (.vtt) and Advanced SubStation (.ass, .ssa), as files and as tracks of video files, and the captions and teletext of television. |
| [`media/subtitle/ass`](../media/subtitle/ass) | draws the subtitles of ASS and SSA scripts the way their authors styled them: placed, turned in space, outlined, blurred, moving, fading, sung along, clipped, and drawn from shapes, in the fonts that the file brings along. |
| [`media/tags`](../media/tags) | reads and writes the metadata of audio files: title, artist, album, track and disc numbers, date, genre, ReplayGain, duration and cover art. |
| [`media/vorbis`](../media/vorbis) | decodes Vorbis audio (the Vorbis I specification of Xiph.Org): .ogg and .oga files, and Vorbis tracks of Matroska and WebM files. |
| [`media/wav`](../media/wav) | reads and writes WAVE audio files (.wav), and plays the uncompressed sound of Matroska, MP4, MOV and CAF files. |
| [`media/wavpack`](../media/wavpack) | decodes WavPack (.wv) sound: lossless, hybrid and with a correction file, from files and Matroska tracks. |
| [`net/airplay`](../net/airplay) | plays sound on AirPlay 2 speakers: HomePods, Apple TVs, Macs and other makers' speakers, one or several at once and in step. |
| [`net/altsvc`](../net/altsvc) | parses the Alt-Svc header field (RFC 7838) and keeps the alternative services a client has learned, such as an HTTP/3 endpoint for an origin first reached over HTTP/1.1 or HTTP/2. |
| [`net/bloburl`](../net/bloburl) | is a blob URL store (W3C File API 8): it mints "blob:<origin>/<uuid>" URLs for in-memory or file-backed data, resolves them, and revokes them. |
| [`net/cookiejar`](../net/cookiejar) | is a cookie store following RFC 6265bis (the current revision of HTTP State Management): Set-Cookie parsing, the storage model with Secure/__Secure-/__Host- rules, SameSite enforcement, partitioned cookies (CHIPS), eviction limits, and saving to disk. |
| [`net/dataurl`](../net/dataurl) | decodes data: URLs with the Fetch Standard's data: URL processor, and implements forgiving-base64 (the Infra Standard's base64 used by data: URLs and atob). |
| [`net/dlna`](../net/dlna) | finds UPnP and DLNA media servers and players on the local network, browses and searches them, and plays on a TV. |
| [`net/dnsmsg`](../net/dnsmsg) | builds DNS queries and parses answers in the RFC 1035 wire format, enough for a stub resolver such as DNS-over-HTTPS (RFC 8484). |
| [`net/doh`](../net/doh) | is a DNS-over-HTTPS stub resolver (RFC 8484). |
| [`net/download`](../net/download) | fetches a URL into a local file over net/http, so that an interrupted download resumes where it stopped, a damaged one is never published, and the user sees how far it got. |
| [`net/dtls`](../net/dtls) | implements DTLS 1.2 (RFC 6347) clients and servers on the standard library's cryptography, with the extensions WebRTC needs: use_srtp (RFC 5764) with keying material export (RFC 5705), extended master secret (RFC 7627, required by default), ALPN and mutual certificate authentication. |
| [`net/ftp`](../net/ftp) | is an FTP and FTPS client (RFC 959, RFC 2228 and RFC 4217 for TLS, RFC 2428 for EPSV and EPRT, RFC 3659 for SIZE, MDTM and REST). |
| [`net/hpack`](../net/hpack) | implements HPACK header compression for HTTP/2 (RFC 7541), plus the prefixed-integer and Huffman primitives that QPACK (RFC 9204) shares with it. |
| [`net/http3`](../net/http3) | is an HTTP/3 client (RFC 9114) over radlib-go/net/quic. |
| [`net/httpcache`](../net/httpcache) | is a private HTTP cache (RFC 9111) as an http.RoundTripper. |
| [`net/ice`](../net/ice) | implements Interactive Connectivity Establishment (RFC 8445) for UDP, with trickle ICE (RFC 8838), mDNS host candidates (draft-ietf-mmusic-mdns-ice-candidates) and consent freshness (RFC 7675). |
| [`net/idna`](../net/idna) | implements Unicode IDNA Compatibility Processing (UTS #46): conversion of internationalized domain names to and from their ASCII (Punycode) form. |
| [`net/jsonrpc`](../net/jsonrpc) | implements JSON-RPC 2.0 (https://www.jsonrpc.org/specification) over any byte stream: a pipe to a child process, a Unix socket, a TCP connection or a net.Conn from a plugin host. |
| [`net/lsp`](../net/lsp) | is a Language Server Protocol 3.17 client: it starts a language server such as gopls or clangd, keeps it told about the open documents, and asks it for diagnostics, completion, hover text and the other features of a code editor. |
| [`net/mailmsg`](../net/mailmsg) | builds Internet mail messages (RFC 5322) with MIME bodies (RFC 2045 to 2049): a text body, an HTML body or both, inline images and attachments. |
| [`net/mailsubmit`](../net/mailsubmit) | is an SMTP client for message submission (RFC 6409): it connects to a mail provider on port 587 (STARTTLS, RFC 3207) or 465 (implicit TLS, RFC 8314), authenticates with SASL (RFC 4954) through auth/sasl, and sends messages. |
| [`net/mdns`](../net/mdns) | implements Multicast DNS (RFC 6762) and DNS-based service discovery (DNS-SD, RFC 6763) on top of it. |
| [`net/mimesniff`](../net/mimesniff) | implements the WHATWG MIME Sniffing Standard: parsing and serializing MIME types, and determining the computed MIME type of a resource from its supplied Content-Type and its first bytes. |
| [`net/netrc`](../net/netrc) | finds login credentials in .netrc files, the format of ftp(1), curl, wget and Git's credential helpers. |
| [`net/ntlm`](../net/ntlm) | builds NTLM authentication messages (MS-NLMP): the NEGOTIATE message, and the AUTHENTICATE message in reply to a server CHALLENGE, using NTLMv2 when the server negotiates extended session security (as curl does) and NTLMv1 otherwise. |
| [`net/psl`](../net/psl) | answers Public Suffix List questions: the public suffix ("effective TLD") of a domain and its registrable domain (eTLD+1), as used for cookie scoping and same-site checks. |
| [`net/punycode`](../net/punycode) | implements Punycode (RFC 3492), the encoding used for internationalized domain name labels. |
| [`net/qpack`](../net/qpack) | encodes and decodes HTTP/3 field sections (RFC 9204) using only the static table. |
| [`net/quic`](../net/quic) | is a QUIC version 1 client (RFC 9000, 9001, 9002) built on the standard library's crypto/tls QUIC support. |
| [`net/retry`](../net/retry) | retries failing operations with exponential backoff and limits the rate of requests or bytes with a token bucket. |
| [`net/rtcp`](../net/rtcp) | implements the RTP Control Protocol (RFC 3550) and the feedback messages real-time media uses: sender and receiver reports, SDES, BYE, generic NACK (RFC 4585), PLI and FIR (RFC 5104), REMB and transport-wide congestion control feedback (draft-holmer-rmcat-transport-wide-cc-extensions). |
| [`net/rtp`](../net/rtp) | implements RTP packets (RFC 3550) with header extensions (RFC 8285), payload formats for Opus (RFC 7587), VP8 (RFC 7741) and H.264 (RFC 6184), retransmission packets (RFC 4588), and the receive side helpers real-time media needs: sequence number unwrapping, a jitter buffer and a sample builder that turns packets back into frames. |
| [`net/sftp`](../net/sftp) | is an SFTP version 3 client (draft-ietf-secsh-filexfer-02), the version OpenSSH implements, over any byte stream such as an SSH "sftp" subsystem channel. |
| [`net/socks`](../net/socks) | is a SOCKS4, SOCKS4a, SOCKS5 and SOCKS5h client dialer, and a SOCKS5 server (Server) for CONNECT without authentication, such as a dynamic SSH forward. |
| [`net/srtp`](../net/srtp) | implements the Secure Real-time Transport Protocol (RFC 3711) and its AES-GCM mode (RFC 7714) for RTP and RTCP: the AES_CM_128_HMAC_SHA1_80, AES_CM_128_HMAC_SHA1_32, AEAD_AES_128_GCM and AEAD_AES_256_GCM protection profiles used by WebRTC. |
| [`net/sse`](../net/sse) | implements Server-Sent Events: the text/event-stream format and the EventSource processing model from the WHATWG HTML Standard (section 9.2). |
| [`net/ssh`](../net/ssh) | is an SSH-2 client (RFC 4251-4254) with the algorithms current OpenSSH servers use, built only on the standard library. |
| [`net/stun`](../net/stun) | encodes and decodes STUN messages (RFC 8489) and provides a small Binding client. |
| [`net/sysproxy`](../net/sysproxy) | picks the proxy for an HTTP request from the desktop's own proxy settings, for net/http.Transport.Proxy. |
| [`net/turn`](../net/turn) | is a TURN client (RFC 8656). |
| [`net/url`](../net/url) | implements the WHATWG URL Standard: the URL parser, serializer and setters that web browsers use, plus application/x-www-form-urlencoded parsing (see Params). |
| [`net/webdav`](../net/webdav) | is a WebDAV client (RFC 4918, class 1 and 2): it lists, reads, writes, copies, moves, deletes and locks resources on a WebDAV server such as Nextcloud, ownCloud, Apache mod_dav, SabreDAV or WsgiDAV. |
| [`net/webdav/caldav`](../net/webdav/caldav) | is a CalDAV client (RFC 4791) on net/webdav and encoding/ics: it finds a user's calendars, creates them, reads and writes events, to-dos and journal entries, queries them by time range and text, and keeps a local copy in step with sync-collection. |
| [`net/webdav/carddav`](../net/webdav/carddav) | is a CardDAV client (RFC 6352) on net/webdav and encoding/vcard: it finds a user's address books, creates them, reads and writes contacts, queries them by property text, and keeps a local copy in step with sync-collection. |
| [`net/websocket`](../net/websocket) | implements WebSocket (RFC 6455) with permessage-deflate compression (RFC 7692): a client (Dialer) and a server side (Upgrader, for net/http handlers). |
| [`storage/filesync`](../storage/filesync) | keeps two folders in step, in both directions: what is new, changed, renamed or deleted in one is brought to the other. |
| [`storage/kv`](../storage/kv) | is an embedded, single-file, crash-safe key-value store. |
| [`storage/kv/table`](../storage/kv/table) | stores typed records in a storage/kv bucket, with secondary indexes that are kept in step with the records inside the same write transaction. |
| [`storage/lru`](../storage/lru) | provides generic, bounded, in-memory caches. |
| [`sys/appctl`](../sys/appctl) | asks another running program to do something with itself, as the person using the desktop could: to quit, so that it can save first, or to come to the front. |
| [`sys/assoc`](../sys/assoc) | makes a program the handler of URL schemes ("deep links" such as example://open/42) and file types, finds out which program handles them, and opens URLs and files with their handlers. |
| [`sys/atomicfile`](../sys/atomicfile) | replaces a file's contents so that a crash, a power cut or a full disk never leaves it empty or half written: readers see either the whole old file or the whole new one. |
| [`sys/autostart`](../sys/autostart) | starts a program when the user logs in. |
| [`sys/dbus`](../sys/dbus) | is a small D-Bus implementation for the session and system buses: authentication, method calls, signals, exported objects and the full type system (see Decoder.Value for the Go types each D-Bus type maps to). |
| [`sys/dbusapp`](../sys/dbusapp) | lets the desktop start a program, open files with it and run its actions over D-Bus. |
| [`sys/dirs`](../sys/dirs) | finds the standard places for an application's files and the user's own folders. |
| [`sys/elevate`](../sys/elevate) | runs a helper program with administrator rights through the platform's own prompt, and talks to it over a private channel: polkit's pkexec on Linux, User Account Control on Windows and Authorization Services on macOS. |
| [`sys/ffi`](../sys/ffi) | calls C functions in system libraries from pure Go, without cgo. |
| [`sys/ffi/dynlink`](../sys/ffi/dynlink) | gives a Linux program a dynamic loader so that package sys/ffi can call C, as the GPU renderer needs for libvulkan.so.1. |
| [`sys/fileop`](../sys/fileop) | copies, moves and removes files and folders the way a file manager does: with progress, cancellation and a choice when the destination already exists. |
| [`sys/flock`](../sys/flock) | takes advisory locks on files, shared between processes: a shared lock for readers, an exclusive lock for one writer. |
| [`sys/fswatch`](../sys/fswatch) | reports changes to files and directories. |
| [`sys/hotkey`](../sys/hotkey) | registers global keyboard shortcuts: keys that reach the program even while another program has the keyboard focus, such as a push-to-talk key or a "show the quick-entry window" key. |
| [`sys/icontheme`](../sys/icontheme) | finds icons by name in the desktop's icon theme, as the freedesktop.org Icon Theme Specification describes: "folder", "text-x-go" or "audio-volume-muted-symbolic" becomes a PNG, SVG or XPM file for a size and scale, from the user's theme, the themes it inherits from, and hicolor. |
| [`sys/idle`](../sys/idle) | reports how long the user has been away from the keyboard and mouse, and whether the screen is locked: for "away" presence in chat programs, pausing work while nobody watches, or locking a password manager with the screen. |
| [`sys/keyring`](../sys/keyring) | stores secrets in the desktop's keyring through the freedesktop.org Secret Service API (GNOME Keyring, KWallet, KeePassXC and others), over D-Bus. |
| [`sys/launcher`](../sys/launcher) | shows a count, a progress bar and an urgent flag on the application's own icon in the dock, task bar or launcher: the unread count of a mail or chat program, or the progress of a download or a long export. |
| [`sys/memfd`](../sys/memfd) | creates anonymous, memory-backed files with memfd_create and maps them into the process. |
| [`sys/mimeinfo`](../sys/mimeinfo) | tells what type of file a file is, as the desktop sees it: "text/x-go", "image/png" or "application/vnd.oasis.opendocument.text", with a description to show ("Go source code"), icon names for an icon theme, and the type tree ("application/x-shellscript" is a kind of "text/plain"). |
| [`sys/mpris`](../sys/mpris) | makes a media player controllable from the desktop: media keys, the media controls of GNOME Shell and KDE Plasma, lock screens, Bluetooth headsets and command-line tools such as playerctl. |
| [`sys/msix`](../sys/msix) | answers what a desktop program needs to know about Windows' packaged (MSIX, Store) apps: whether it runs inside one, whether its writes to AppData go somewhere else, and whether a given package is installed and by which command it can be started. |
| [`sys/netmon`](../sys/netmon) | tells a program whether the network is up, whether the connection is metered (a phone hotspot, a capped plan), and when that changes, so it can pause syncing offline, avoid large downloads on metered links, and reconnect as soon as the network returns. |
| [`sys/notify`](../sys/notify) | shows desktop notifications: the banners and bubbles a program raises for new mail, a finished download or an incoming call, with optional buttons the user can click. |
| [`sys/nowplaying`](../sys/nowplaying) | shows what a media program plays in the system's media controls and receives their commands. |
| [`sys/objc`](../sys/objc) | calls Objective-C and the macOS frameworks from pure Go, without cgo, on top of sys/ffi. |
| [`sys/portal`](../sys/portal) | is a client for the XDG desktop portal (org.freedesktop.portal.Desktop on the session bus), the desktop's own services for sandboxed and ordinary programs alike: native file open and save dialogs, the appearance settings (dark mode, accent colour, contrast), opening URIs in the user's preferred application, showing a file in its folder (OpenDirectory), printing (PreparePrint and Print), and global shortcuts. |
| [`sys/power`](../sys/power) | reports the battery and power state, keeps the system awake while it matters, and tells a program when the system sleeps and wakes. |
| [`sys/proc`](../sys/proc) | lists the system's processes (parent, name, executable, command line, user, start time, CPU and memory), reads a process's working directory, and ends a program together with everything it started: gracefully, then by force, through process groups on Linux and macOS and job objects on Windows. |
| [`sys/pty`](../sys/pty) | opens pseudo-terminals and starts programs on them, as a terminal emulator does for its shell. |
| [`sys/recent`](../sys/recent) | adds files to the desktop's list of recently used files, the list that file dialogs, file managers, the dock or taskbar and "Open Recent" menus of other programs show, and reads it back. |
| [`sys/sandbox`](../sys/sandbox) | tells whether the program runs inside a Flatpak or Snap sandbox. |
| [`sys/screenshot`](../sys/screenshot) | takes still screenshots: the whole desktop, an area of it, one window, or what the user picks. |
| [`sys/serial`](../sys/serial) | opens serial ports (RS-232, USB serial adapters, RS-485 converters) and lists the ones a machine has. |
| [`sys/service`](../sys/service) | runs a program as a background service under the platform's service manager, and installs, removes, starts, stops and queries services. |
| [`sys/shellenv`](../sys/shellenv) | reads the environment the user's login shell would give, so that a GUI program finds the same commands as a terminal. |
| [`sys/sound`](../sys/sound) | plays sound on the computer's output device, with no C code: the samples of any audio.Source, such as an MP3, Opus, Vorbis, FLAC, Apple Lossless or WAV decoder, or samples the program writes itself. |
| [`sys/sysinfo`](../sys/sysinfo) | reports system-wide statistics (CPU model, cores and usage, memory and swap, load, uptime, disk and network counters, temperatures and fans) and the identity of the operating system and machine: for About dialogs, crash reports, status widgets and system monitors. |
| [`sys/term`](../sys/term) | controls the terminal a command-line program runs in: whether a file is a terminal, raw and cbreak modes with restore, the terminal's size and its changes, escape-sequence processing in the Windows console, how many colours to use, and reading a password without echo. |
| [`sys/term/lineedit`](../sys/term/lineedit) | reads a line from a terminal with editing, history and completion, as GNU readline does. |
| [`sys/term/progress`](../sys/term/progress) | shows progress bars and spinners that redraw in place on a terminal, and prints a plain line now and then otherwise. |
| [`sys/thumbnail`](../sys/thumbnail) | reads and writes the shared desktop thumbnail cache of the freedesktop.org Thumbnail Managing Standard, so a file manager, a photo viewer and a notes app reuse each other's thumbnails instead of making their own, and makes thumbnails of images. |
| [`sys/trash`](../sys/trash) | moves files and folders to the system's trash (the Trash on Linux, the BSDs and macOS, the Recycle Bin on Windows), so the user can restore them, instead of deleting them with os.Remove. |
| [`sys/tray`](../sys/tray) | puts an icon with a menu in the system tray (the notification area on Linux desktops and Windows, the menu bar's status items on macOS). |
| [`sys/volume`](../sys/volume) | lists the mounted file systems (volumes), reports how much space a path has left, mounts, unmounts and ejects removable drives, and tells a program when volumes come and go: for a file manager's sidebar, a downloader that checks for room before it starts, backup and media-import tools, and installers. |
| [`sys/win32`](../sys/win32) | calls the Windows API without cgo: the parts of user32, gdi32, kernel32, imm32, dwmapi, comdlg32, shell32 and advapi32 that a windowing toolkit or a desktop application needs. |
| [`sys/winname`](../sys/winname) | tells whether a name can be used as a file name on Windows. |
| [`text/ansi`](../text/ansi) | measures and cuts text that may hold terminal escape sequences, such as SGR colour codes and OSC 8 links. |
| [`text/buffer`](../text/buffer) | is a text buffer for editors: fast edits anywhere in large files, unlimited undo and redo, line and column lookups, marks that follow edits, and cheap snapshots for background work such as syntax highlighting, search or saving. |
| [`text/columns`](../text/columns) | lines up tab-separated cells into columns by display width, for the output of command-line programs. |
| [`text/diff`](../text/diff) | finds the differences between two versions of a text or of any sequence, writes them as a unified diff (the patch format of diff -u and git diff), reads such patches back, and applies them to a text, the way the patch tool does, even when the text has changed a little since the patch was made. |
| [`text/editorconfig`](../text/editorconfig) | finds the .editorconfig files that apply to a file and returns its EditorConfig settings (https://editorconfig.org): indent style and size, tab width, end of line, charset, trimming of trailing white space, final newline and maximum line length. |
| [`text/fts`](../text/fts) | is a full-text search index: add documents with named fields, search them with the query syntax people type into search boxes, get results ranked by relevance, and highlight what matched. |
| [`text/fuzzy`](../text/fuzzy) | finds and ranks the strings that match what a person is typing, the way pickers, command palettes, file finders and address-bar completion do: typing "fbr" finds "FooBar.go" and "src/foo_bar.go", the best matches come first, and the matched characters can be highlighted. |
| [`text/glob`](../text/glob) | matches file paths against glob patterns such as "src/**/*.go" or "*.{jpg,png}", finds the files in a directory tree that match one, and decides which paths of a tree are ignored by .gitignore files, the way git decides. |
| [`text/highlight`](../text/highlight) | is a syntax highlighter for TextMate grammars and VS Code colour themes: the same grammars (.tmLanguage.json or XML .tmLanguage) and themes (.json or .tmTheme) that VS Code, Sublime Text, Shiki and GitHub's Linguist use, so any language with a grammar works. |
| [`text/highlight/grammars`](../text/highlight/grammars) | bundles TextMate grammars for common languages, ready to use with text/highlight: Markdown, Go, JSON, JavaScript, JSX, TypeScript, TSX, Python, Rust, shell, YAML, TOML, HTML, CSS, C and diff. |
| [`text/highlight/themes`](../text/highlight/themes) | bundles color themes for text/highlight: VS Code's Dark+ and Light+ (its default themes), GitHub Dark and Light, and Solarized Dark and Light. |
| [`text/hyphen`](../text/hyphen) | finds the places where words may be hyphenated, using Liang's pattern algorithm: the same patterns and results as TeX, and as libhyphen, the hyphenation library of LibreOffice, Firefox and many other programs. |
| [`text/hyphen/patterns`](../text/hyphen/patterns) | bundles the TeX hyphenation patterns of 77 languages (the hyph-utf8 collection that TeX Live ships), so an application can hyphenate without depending on what dictionaries are installed: |
| [`text/intern`](../text/intern) | interns strings as small integers. |
| [`text/linkify`](../text/linkify) | finds the URLs, e-mail addresses and domain names in plain text, so that a chat view, terminal, log viewer or notes app can make them clickable. |
| [`text/ocr`](../text/ocr) | reads printed text from images. |
| [`text/regex`](../text/regex) | implements ECMAScript (JavaScript) regular expressions: the RegExp pattern syntax and matching semantics of ECMA-262, including Annex B web-compatibility syntax, named groups (with duplicates in different alternatives), lookbehind, modifiers such as (?i:...), the u and v flags with Unicode 18 property escapes, set operations, \q{} string literals and the emoji properties of strings (\p{RGI_Emoji}). |
| [`text/semver`](../text/semver) | parses, compares, formats and increments Semantic Versioning 2.0.0 version numbers (https://semver.org/spec/v2.0.0.html) and matches them against npm-style version ranges such as "^1.2.3". |
| [`text/spell`](../text/spell) | is a spell checker that reads Hunspell dictionaries, the .aff/.dic pairs used by LibreOffice, Firefox, Chromium and most Linux desktops (package hunspell-en and friends install them under /usr/share/hunspell). |
| [`text/textenc`](../text/textenc) | implements the WHATWG Encoding Standard: every encoding a web browser supports, looked up by label, with streaming decoders and encoders that behave exactly as the standard specifies (including its error handling and index data). |
| [`text/vt`](../text/vt) | implements a terminal emulator core: an escape sequence parser and a screen model that understands the subset of xterm a shell and common TUI programs need, with scrollback and reflow, selection and search, OSC 8 links, OSC 133 shell integration marks, kitty graphics and sixel images, and the kitty keyboard protocol's modes. |
| [`text/vt/keys`](../text/vt/keys) | turns Linux evdev keycodes into the bytes a terminal sends to the program running in it. |
| [`unicode/bidi`](../unicode/bidi) | implements the Unicode Bidirectional Algorithm (UAX #9): it resolves embedding levels for mixed left-to-right and right-to-left text and reorders lines for display. |
| [`unicode/emoji`](../unicode/emoji) | holds the Unicode emoji data an emoji picker, a search box or ":shortcode:" completion needs: every recommended (RGI) emoji in CLDR order with its group and subgroup, its skin tone variants, its CLDR short name and keywords for search, the gemoji shortcodes, and the UTS #51 character properties. |
| [`unicode/emoji/annotations`](../unicode/emoji/annotations) | holds CLDR's emoji names and search keywords for every CLDR locale that has them (about 160), for git.radon.win/radon/radgo/radlib/unicode/emoji. |
| [`unicode/linebreak`](../unicode/linebreak) | finds line break opportunities in UTF-8 text, following UAX #14 (Unicode Line Breaking Algorithm) with its default rules. |
| [`unicode/linebreak/dict`](../unicode/linebreak/dict) | finds word boundaries in Thai, Lao, Khmer and Myanmar (Burmese) text for line breaking, using the word lists and the dictionary break algorithm of ICU. |
| [`unicode/norm`](../unicode/norm) | implements the Unicode normalization forms NFC, NFD, NFKC and NFKD (UAX #15). |
| [`unicode/segment`](../unicode/segment) | finds grapheme cluster, word and sentence boundaries in UTF-8 text, following UAX #29 (Unicode Text Segmentation). |
| [`unicode/width`](../unicode/width) | tells how many terminal cells text takes. |
| [`video`](../video) | has the frames that video decoders give out, and draws them. |
| [`video/av1`](../video/av1) | is a pure-Go AV1 video decoder. |
| [`video/decode`](../video/decode) | decodes video with the decoder that comes with the system: VideoToolbox on macOS, Media Foundation on Windows, Vulkan Video on Linux. |
| [`video/mjpeg`](../video/mjpeg) | decodes Motion JPEG video: each packet is a JPEG image of its own. |
| [`video/mpeg2`](../video/mpeg2) | decodes MPEG-2 and MPEG-1 video, as on DVDs, in recordings of television and in older files. |
| [`video/mpeg4`](../video/mpeg4) | decodes MPEG-4 Part 2 video, which DivX and Xvid write. |
| [`video/theora`](../video/theora) | decodes Theora video, as in .ogv files. |
| [`video/vp8`](../video/vp8) | decodes VP8 video, as in older WebM files and video calls. |
| [`video/vp9`](../video/vp9) | decodes VP9 video: all four profiles, with 8, 10 and 12 bits and every kind of chroma subsampling. |
| [`web/css`](../web/css) | parses CSS following CSS Syntax Module Level 3 (Editor's Draft, December 2026), including CSS Nesting: blocks mix declarations and nested rules, and declarations that follow a nested rule are kept in order as NestedDeclarations rules. |
| [`web/css/cascade`](../web/css/cascade) | applies CSS style sheets to a document tree: it finds the declarations that apply to each element, resolves which one wins for every property, and produces the element's values. |
| [`web/css/media`](../web/css/media) | parses, evaluates and serializes CSS media queries (Media Queries Level 4, with the Level 5 features), as used by @media, @import, <link media>, <source media> and matchMedia(). |
| [`web/css/property`](../web/css/property) | knows the CSS properties: their value grammars, initial values, inheritance and shorthand longhands, and checks declarations against them. |
| [`web/css/selector`](../web/css/selector) | parses and matches CSS selectors (Selectors Level 4, with CSS Nesting and CSS Namespaces), as browsers do for style rules and querySelectorAll. |
| [`web/html`](../web/html) | parses HTML the way browsers do. |
| [`web/html/sanitize`](../web/html/sanitize) | reduces untrusted HTML to an allow-list of elements, attributes and URL schemes, for apps that store, export, forward or show HTML they did not write: feed content and podcast show notes, chat messages with HTML bodies, mail previews, pasted rich text and Markdown with raw HTML. |
| [`web/pagemeta`](../web/pagemeta) | reads the metadata in a web page's head that link previews, bookmarks and feed readers need: the title, description, canonical URL and site name, Open Graph and Twitter Card images and videos, oEmbed discovery links, the page's icons (with the best size picked for a given pixel size) and its feeds (RSS, Atom and JSON Feed autodiscovery). |
| [`web/sri`](../web/sri) | implements Subresource Integrity (W3C SRI): parsing integrity metadata such as "sha384-oqVu...", checking fetched bytes against it, and computing it for a file. |
