# Changelog

All notable changes to radgo, the one repo and one Go module `git.radon.win/radon/radgo` that holds RadLib (`radlib/`) and RadUI (`radui/`). New release notes are in `release/vX.Y.Z-notes.md`; old ones are in `release/archive/`. Versions follow semantic versioning; the tag is `vX.Y.Z`.

## Version map

radgo restarted at v0 when RadLib and RadUI were combined (Josh's decision). The old repos radlib-go and radui-go had the same version numbers; the old tags are kept as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.

| radgo | RadLib and RadUI (old repos) |
| --- | --- |
| 0.2.0 | 2.0.0 (no tag in radgo) |
| 0.2.1 | 2.0.1 fixes (first radgo tag) |
| 0.3 | 2.1 |
| 0.4 | 2.2 |

## Unreleased (0.4)

Branch `v0.4`.

### RadLib
- net/mailmsg: a header line that holds encoded words is at most 76 characters long, the limit of RFC 2047, not 78 (#85).
- text/columns (#62, new, Experimental): lines up tab-separated cells into columns by display width, as text/tabwriter does for plain text. Colour codes and links take no cells and never reach the padding, wide characters take two. Options align columns right, wrap or cut the last cell to a width, and remove escape sequences. Rows, bytes and output size are limited (`ErrTooLarge`).
- text/ansi: `Isolate` closes styling and links at the end of each piece of a split text and opens them again in the next, and `WrapSeq` yields the lines of `Wrap` one at a time, so a caller can stop at a limit (#62, both Experimental). `Wrap` no longer reopens several very long colour codes as one sequence that is too long to be read as one.
- sys/term/lineedit: the completion list is laid out with text/columns; it looks the same (#62).
- sys/service: `Config.Reload` installs a service that takes reload requests, and `Reload` sends one (#69, Experimental). On systemd the unit is Type=notify-reload (253 and later, with `Notify`) or gets an ExecReload line, so "systemctl reload" works too, and a service that is still starting is waited for; on macOS `Reload` sends SIGHUP through launchctl; on Windows it sends SERVICE_CONTROL_PARAMCHANGE. New errors: `ErrNoReload` and `ErrNotRunning`. `Config.Systemd` no longer accepts `ReloadSignal`.
- media/audio (#7, new, Experimental): the types audio code shares: `Format`, channel `Layout`, and the `Source` and `Decoder` interfaces. Samples are interleaved float32, or integers for lossless formats.
- media/wav (#7, new, Experimental): read and write WAVE files: PCM, floating point, A-law and mu-law (read only), RF64 and BW64, and files with missing or wrong sizes.
- media/flac (#7, new, Experimental): decode FLAC from .flac and Ogg files, and from tracks of media/matroska and media/mp4, with exact seeking. Damaged parts become silence and are reported.
- media/mp3 (#7, new, Experimental): decode MP3 (MPEG-1, MPEG-2 and MPEG-2.5 Layer III) from files and from tracks of media/matroska and media/mp4. Files from LAME play without gaps, seeking is exact to the sample, and damaged parts become silence and are reported.
- sys/sound (#7, new, Experimental): plays sound on Linux and the BSDs (PulseAudio and PipeWire), Windows and macOS, without cgo. `Play` runs any `audio.Source` with `Pause`, `SetVolume`, `SeekFrame`, `Position` and `Wait`; `Open` gives a `Stream` to write samples to. `Devices` and `WatchDevices` list the outputs, `SetDevice` moves a playing sound, and it follows the default device.
- media/matroska: fixed the rounding of `Track.CodecDelay`, which the reader and the writer rounded down, so a delay of 1,105 samples became 1,104 and MP3 tracks from FFmpeg began one sample early; very long delays no longer overflow. The delay of an Opus track always counts at 48 kHz, also when its source had another rate; it shrank with every copy before (#7).
- media/matroska: `Track.Duration` no longer counts the samples hidden at the start (`Track.CodecDelay`), as media.go says and as in the other containers; `Reader.Duration` is still the end of the last block (#148).
- media: the `Seek` of the ogg, matroska and mp4 readers takes a time less than 0, for the packets that a cut file has from before its start; it was taken as 0. media/flac and media/mp3 use it, so `SeekFrame` finds the start of such files (#141).
- media/ogg: in a cut file, the packets from before the start have times less than 0, as Opus packets had; Vorbis, FLAC and Theora packets were all given 0. The writer stores such times, too. The times of an Opus file of one page whose last packet is cut short begin at 0 (#141).
- media/ogg: after a `Seek`, Theora frames and Vorbis packets have the same times as before it, the headers of other tracks are no longer given as packets, and in a chained file whose groups have the same serial number a `Seek` stays in its group, once the next one was read (#141).
- media/ogg: the writer marks the page of a last packet that is cut short as the end also when that page is full, so the length is not lost (#141).
- media/audio/dsp (#20, new, Experimental): filters over any `audio.Source`: `Resampler` (any sample rate to any other), `Remix` (channels by speaker layout, such as 5.1 to stereo), `Gain` (dB, with a limiter that never passes full scale), `Tempo` (0.5x to 3x without a change of pitch) and `Mixer` (inputs come and go while it plays; `Close` releases them all). Gains and speed can change while another goroutine reads. After a seek, `Reset` of the last filter resets the whole chain.
- math/geom (#89, Experimental): `Polygon.Triangulate` splits a valid polygon with holes into triangles that cover it exactly, as indices into its own vertices. No points are added, and the result is the same on every platform.
- storage/filesync (#24, new, Experimental): keeps two local folders in step, in both directions. `Sync` brings over what is new, changed, renamed or deleted since the last sync; `Plan` shows it first and writes nothing. A file is replaced or deleted only after it was moved aside and found unchanged, and old versions stay in `.filesync-old` for 30 days. Different changes on both sides give a conflict copy. A sync that would delete many files, or whose one folder is suddenly empty, stops with a `DeleteError` until `Plan.AllowDeletes` is set. An interrupted sync is made good by the next one. SFTP and WebDAV are to follow.
- net/lsp (#64, Experimental): semantic tokens. `Document.SemanticTokens` asks for the whole document, `SemanticTokensDelta` gets only what changed from servers that can give that, and `SemanticTokensRange` asks for a part. Tokens carry byte spans, a type and modifiers. `DocumentOptions.OnSemanticTokensRefresh` tells when the server wants to be asked again. `Options.MaxSemanticTokens` (100,000) limits an answer; it no longer counts against `MaxItems`. Checked against gopls 0.25 and clangd 18.
- unicode/segment: `WordsOptions` finds words with a dictionary, so Thai, Lao, Khmer and Myanmar text splits into words instead of characters (#90, Experimental). It takes the same dictionary as unicode/linebreak, such as `linebreak/dict`, and gives ICU 78's words on about 24,000 lines, but never breaks inside a character, as ICU does in a few of them. `Words` is unchanged.
- text/buffer: `Snapshot.NextWordOptions`, `PrevWordOptions` and `WordAtOptions` take the same options (#90, Experimental).
- image/svg (#92, Experimental): colour emoji in text. COLR (versions 0 and 1), CBDT and sbix glyphs are drawn in colour, as new `Glyph` nodes in the render tree, with the opacity of the fill and stroke, in clip paths, masks and filters too. An emoji takes the platform's emoji font unless a family listed by name has it, a symbol such as ☀ is plain unless only a colour font has it, U+FE0F and U+FE0E ask for colour and text style, and a `FontSource` is asked for the family `emoji`. A `FontSet` now also opens fonts that have only bitmaps. A program that walks the tree with its own renderer must draw `Glyph` nodes. Not drawn in colour: SVG-in-OpenType glyphs.
- image/gfx/colorglyph (#92, new, Experimental): the colour glyph painter of RadUI's text, moved here: `Font.Draw`, `Bounds` and `Rasterize`, with the same limits on each glyph, and `Options` to bound the work of many.
- font/color: `PaintOptions.Walked` counts the paint tables a `Paint` visits (#92, Experimental).
- unicode/emoji: `Group.NameIn` gives an emoji group's name in about 130 languages, from CLDR's character labels (#94, Experimental). A program that uses it grows by about 20 KB, and by 150 KB if it did not use intl/locale before.
- image/tiff: reads CCITT fax pages, compressions 2, 3 and 4 (#91).
- doc/pdf: `Reader.DecodeImage` turns an image in a PDF into an `image.Image`: bit depths 1 to 16, grey, RGB, CMYK, Indexed, CalGray, CalRGB and ICCBased colours, Decode arrays, stencil masks, soft masks and colour keys, from Flate, LZW, CCITT fax and JPEG data (#91, Experimental). ICC profiles are not applied; `Reader.ImageICC` returns them. JPEG 2000 and JBIG2 give an error that matches `errors.ErrUnsupported`.
- doc/pdf: fixed the PNG predictors for pixels that do not fill whole bytes, such as three samples of 4 bits; `ReadStream` returned wrong data for them (#91).

### RadUI
- widget: double click, Ctrl+Left, Ctrl+Right, Ctrl+Backspace and Ctrl+Delete work on real words in Thai, Lao, Khmer and Myanmar text, in every text field and editor, and screen readers read the same words (#90). Before, each character was a word. With `-tags radui_nodict` it stays that way.
- text: `Layout.ClusterAt` finds the character drawn at a point (#145, Experimental).
- widget: a double click selects the word of the character under the pointer (#145). On the right half of a word's last letter it selected the space or word after it, and it went wrong where left-to-right and right-to-left text meet. A drag by words to the left takes in the whole word it reaches, and in a selectable `RichText` "don't" is one word.
- CodeEditor: `SetTokens` colours names by their meaning over the styler's colours and under decorations, and `Tokens` returns them (#64, Experimental). Tokens follow edits, and a word typed on keeps its colour. Only lines that look different are laid out again.
- widget/lspedit (#64, Experimental): names get the colour of what the language server says they are, on top of the syntax highlighter's colours. `Options.NoSemanticTokens` turns it off, `Options.SemanticStyle` gives other looks, and `ThemeStyle` makes one from a syntax theme.
- widget/emojipicker: the group names follow the locale of `Options.Annotations`. Names set in `Options.Strings` still win (#94).
- widget/terminal (#63, Experimental): box drawing characters, block elements, Braille patterns and the Powerline separators are drawn by the widget to the exact cell, so lines join across cells and rows at every scale. `Options.FontBoxDrawing` uses the font's glyphs as before.
- widget/terminal (#63): only the rows that changed are painted again, and scrolled rows are copied. In a grid of 200 by 60 cells, a frame after one changed line takes 0.15 ms instead of 9 ms, and after one line of scrolling 2 ms instead of 9 ms. The cursor blinks when the program asks for it. A row partly scrolled off no longer draws over what is above or below the terminal, and a glyph taller than its row is cut at the row's edge.
- widget: scrolling under the image of a drag no longer leaves copies of it behind, and a part of a scrolled view that is scrolled away, changed and scrolled back before the next frame is painted (#63).
- widget: `FindBar` takes a `RichEditor` (#93). A replacement keeps the formats and link of the text it replaces, Replace All is one undo step, and `SetMaxLength` and `SetReadOnly` are respected. In a TextArea, Next no longer stays at a match that ends inside a character made of several code points, Replace replaces such a match, and Replace All keeps a selection between two matches on its text.
- widget: `RichEditor` no longer drops the text after a `|` typed into a table row that has all its cells; it is written escaped (#93).
- widget: `RichEditor` formats Markdown as it is typed: `**bold**`, `*italic*`, `~~struck~~`, `` `code` ``, and `# `, `- `, `1. `, `[ ] `, `> ` and ` ``` ` at a paragraph's start (#66). It is **on by default**; set `Autoformat` to false to turn it off. Undo right after gives the typed text back.
- widget: `RichEditor` has `SetStyler`, `Styler`, `Restyle`, `IsCode` and `Replace`, so a `spellcheck.Checker` can mark its misspelled words, and it now uses the `ContextMenu` an app sets (#66, Experimental).
- widget/spellcheck: `MenuFor` and `AddWordTo` work with any `Target`: a `TextArea`, `RichEditor` or `CodeEditor` (#66, Experimental). In a read-only editor the menu's suggestions are disabled; they changed the text before.
- widget: text pasted into `RichEditor` from Word, Word Online and Google Docs keeps bold, italic, struck and typewriter text, nested and numbered lists and checklists (#66). Bold text from Google Docs came in plain, and Word's lists as paragraphs with a bullet character.
- window: on Windows a picture dragged from Edge or Chrome is offered as a picture, not only as its link and HTML (#65, Experimental). The browsers carry it as a virtual file (FileGroupDescriptorW and FileContents). A single virtual file with the name of a picture, from any source, is offered under the type its name stands for, such as `image/jpeg`, and a JPEG, GIF or WebP as `image/png` too, converted when the app takes that (up to 2^24 pixels). Other virtual files are still not offered, and files on disk are dropped as files, as before.

## Unreleased (0.3)

Branch `v0.3` (the old v2.1 line).

### RadLib
- sys/tray (Windows): the menu opens at the icon also in a program that declares no DPI awareness; with display scaling it opened in the corner of the screen (#113). The threads behind sys/tray, sys/notify, sys/hotkey, sys/idle, sys/power and sys/nowplaying are now per-monitor DPI aware, whatever the process declares.
- sys/assoc (Windows): `Unregister` also removes an extension's key under `HKCU\Software\Classes` when nothing else is left in it (#112).
- sys/elevate (#21, new, Experimental): run a helper with administrator rights through the system's own prompt, pkexec on Linux and UAC on Windows (macOS returns `ErrUnsupported`, planned for 0.4), and talk to it over a private framed channel. `Start` returns a `Helper` whose `Call` sends one command at a time with progress; the helper, usually the same program, calls `Serve` first in `main` with a fixed set of commands. `Start` refuses a helper that the user could change (`ErrInsecurePath`), so a per-user install cannot elevate itself. `Serve` refuses `GODEBUG`, sets a fixed environment, lifts the caller's resource limits (Linux), and ends when the caller goes away, after 2 minutes without a call or after its maximum lifetime. The real prompts have not run yet (0.3 smoke list). sys/win32 gains the shell, token, security, named pipe and process calls it needs.
- app/settings `Open`, app/logging `OpenFile`, app/crash `Init`, app/instance `Lock` and `Call` (**behaviour change**, #21): they return an error in a process that sys/elevate started as a helper (its first argument is `--radlib-elevated-helper`), so nothing with administrator rights writes to the user's folders. Other processes see no change.
- app/update: `Managed()`, and with it app/install's `ErrManaged`, no longer trusts `SNAP` and `FLATPAK_ID` inherited from a terminal that is itself a Snap or a Flatpak: the program's own executable must lie in the snap, or the process run inside a Flatpak sandbox (#81).
- sys/assoc (Linux, BSD): the temporary file for the desktop file, the MIME package and mimeapps.list has a random name and is always made new, so a link planted under the old fixed name (`<ID>.desktop.tmp`) is no longer written through (#82).
- app/install (#19, new, Experimental): per-user install without administrator rights. Linux: the AppImage this process runs from, or the program plus `Files`, goes to `~/.local/share/<ID>` with a desktop file, hicolor icons and an optional `~/.local/bin` link. Windows: `%LOCALAPPDATA%\Programs\<Name>`, Start Menu and Desktop shortcuts through `IShellLinkW` with the app ID as AppUserModelID, and an "Installed apps" entry under HKCU. macOS: the bundle moves to `/Applications` (or `~/Applications`). File types go through `sys/assoc`; a reinstall with the same types leaves the user's default apps alone. `Uninstall` removes only what the install record lists that still has the content Install wrote, and only folders Install created; it never runs elevated (`ErrElevated`). app/update: `Target()` uses `$APPIMAGE` only when this process runs from that AppImage (#74). sys/win32: `SHGetKnownFolderPath` and `RegSetDWORD`.
- doc/markdown: `RenderMarkdown` writes a `Node` tree back to Markdown that parses to the same tree, and `ErrInvalidTree` reports a tree it cannot write (#41, Experimental; nil options mean GFM).
- storage/kv: a file with a long free list no longer grows exponentially while a read transaction stays open beside many commits (#83).
- sys/fswatch: a directory renamed inside a recursive watch is no longer sometimes reported removed on Windows, and one deleted there is no longer sometimes missed on macOS.
- font/shape: Apple's `morx` table is read in fonts that have it and no `GSUB`. Apple Color Emoji now joins skin tones, flags, keycaps and families into one glyph, so text shows them and the emoji picker offers them on a Mac.
- sys/pty: the package doc says the tests have run on a Mac (Dec 18) and that ConPTY has run only on the GitHub Windows runners.
- sys/pty (Windows): closing the controller always ends the started program. The pseudo console is closed as before, and a program still running 5 s later (cmd.exe /k ignores the close) is ended with TerminateProcess, exit code 1, as a hangup ends it on Unix (#56).
- sys/fswatch (Windows): `Add` and `AddRecursive` no longer fail where 0.2 worked. Paths of MAX_PATH characters or more are opened in the `\\?\` form, and a watch whose directory handle cannot be opened for any reason (a folder the user may not list, a file system that cannot notify) is polled, as in 0.2, and opening it is tried again later (after 10 s, doubling up to 5 minutes). A watch on a removable drive (USB stick, memory card) or an optical drive is polled and holds no handle, so the drive can be ejected.
- sys/fswatch (Windows): the watcher lists directories with delete access shared, so a program that renames or deletes a directory while the watcher lists it no longer fails with "being used by another process" (this also applies to the polling backend). A change of only a file's other attributes (hidden, archive) or its creation time no longer gives a Write, and a further notification for a file already reported gives one only if the file's size or last-write time moved since.
- sys/power (Windows): setting the clock no longer sends `Resumed`. On every system, one wake no longer sends two `Resumed` events when the clock jump is seen before the system's resume message.
- storage/kv (Windows): `Close` no longer hangs when it races a read transaction that is reading the file. With Go 1.26, `os.File.Close` could wait forever for such a read; `Close` now waits for a read already in progress, and reads that start after it return `ErrClosed`.
- app/build: Builder.App now embeds Windows resources (icon, version information, manifest) in Windows programs by writing zz_appbuild_windows_ARCH.syso into the main package's directory; add it to .gitignore (an untracked file marks the build as modified in its VCS information), or set the new AppSpec.NoWindowsResources to keep the 0.2 behaviour. An AppSpec.Icon func is now also called at 20, 24 and 40 pixels (#495).
- storage/kv: a bucket that has used the new Bucket.NextSequence is stored in a form kv before 0.2.1 does not read (0.2.1 reads it, #538): 0.2.0 opens the file, but that bucket reports a CorruptError, DeleteBucket on it fails and DB.Check fails for the whole file. Files whose buckets never used NextSequence are unchanged (#499).
- net/lsp (#13, Experimental): a Language Server Protocol 3.17 client. `Start` runs a server (gopls, clangd) in its own process group and keeps the end of its standard error; `Client.Open` follows a `text/buffer` and sends its edits as UTF-16 changes, one version per edit call. Diagnostics, completion and resolve, hover, signature help, definition, declaration, type definition, implementation, references, rename, formatting and code actions answer through `Pending` and carry byte spans for the version they were asked at; `Document.MapOffset` and `Document.Apply` move them to the current text. `ApplyFile` edits files that are not open. Checked against gopls and clangd. Code actions that create, rename or delete files are listed as disabled, and such renames fail with `ErrUnsupported`, on Go 1.27 too. Semantic tokens wait for 0.4.
- net/jsonrpc: `Conn.Start` sends a request and returns a `Pending` at once, so a caller can queue requests in order without a goroutine each (#13, Experimental).
- text/buffer: `Buffer.WatchEdits` reports each edit call as one batch of changes, after the fact, for a client that must number versions (#13, Experimental).
- sys/term/lineedit (#15, Experimental): `Options.NeedMore` runs without the editor's lock and may call `Writer` and `SetPrompt`; it deadlocked `ReadLine` and `Close`. `Editor.Writer` holds a line written in pieces until its line break while `ReadLine` runs, as `progress.Display.Writer` does, instead of showing each `Write` as a line. A width-model query cut short by the context or `Close` is asked again by the next `ReadLine`.
- net/mailmsg (#18, new, Experimental): builds mail messages (RFC 5322 and MIME) with a text body, an HTML body or both, inline images (`cid:` links) and attachments. Non-ASCII names and subjects are written as RFC 2047 words, file names with RFC 2231 (and an RFC 2047 `name=` for Outlook), domains in IDNA form; bodies are 7-bit safe. `Envelope` gives the SMTP envelope; Bcc addresses are never written to the header. Header values with CR, LF or other control characters, and addresses that need quoting, are refused.
- net/mailsubmit (#18, new, Experimental): an SMTP submission client for ports 587 (required STARTTLS) and 465 (implicit TLS). The zero TLS mode is safe and there is no "STARTTLS if offered" mode. AUTH through `auth/sasl` (PLAIN, LOGIN, CRAM-MD5, XOAUTH2, OAUTHBEARER), with a fresh token from an `auth/oauth2` TokenSource at each Dial; PIPELINING, SIZE, 8BITMIME, SMTPUTF8 and enhanced status codes. `Send` is all or nothing: a refused recipient resets the transaction and returns a `RecipientError`. `SendMessage` and `SendMail` send a `net/mailmsg` message. EHLO says "localhost" unless `LocalName` is set. Checked against aiosmtpd and a fake server; XOAUTH2 and OAUTHBEARER are not yet tested against a real server.
- doc/markdown: with TaskLists, a list item starting with an escaped or entity-written bracket (`\[x] a`, `&#91;x] a`) is no longer read as a task item; it is text, as in cmark-gfm (#514).
- sys/screenshot (#23, new, Experimental): still screenshots as `*image.RGBA`. `Screen`, `Area`, `Window` and `Monitors` use X11 on X11 sessions, GDI on Windows (per monitor DPI aware for the call, `PrintWindow` for windows) and CoreGraphics on macOS (sRGB, the Screen Recording permission, own windows without it); on Wayland `Screen` uses the xdg Screenshot portal. `Pick` opens the desktop's own picker (the portal, `screencapture -i`). Image files written by other processes are size-checked before decoding (`Options.MaxPixels`).
- sys/portal: `Screenshot` and `PickColor` (#23, Experimental). `Screenshot` returns the path of the file the desktop wrote and accepts only a local `file:` URI.
- math/geom (#25, Experimental): polygon booleans (`Union`, `Intersection`, `Difference`, `Xor`, `Clean`), offsets for polygons and polylines, Minkowski sums and `Polygon.Validate`. Results are snapped to a power-of-two grid and are the same on every platform; input on the grid whose edges cross only at grid points (whole numbers with `Grid: 1`, say) is computed exactly; work and output size are bounded.
- sys/nowplaying (#22, new, Experimental): one API for the system's media controls and media keys. A Session reports the current track (title, artists, album, length, cover from a URL or image bytes), status, position, shuffle and repeat, and gets play, pause, toggle, stop, next, previous, seek, jump to a position, shuffle, repeat and raise through `On…` callbacks that run one at a time on one goroutine. MPRIS through sys/mpris on Linux and the BSDs, SystemMediaTransportControls on Windows, MPNowPlayingInfoCenter and MPRemoteCommandCenter on macOS. One Session per process. Windows and macOS have not run on a real machine yet.
- image/svg (#8, Experimental): filters and text. Every Filter Effects 1 primitive with filter and primitive units, regions, subregions, named results, `color-interpolation-filters` and href inheritance, plus the CSS filter functions and chains of them; 409 of resvg's 418 filter tests pass (was 88). Horizontal `<text>`, `<tspan>` and `<textPath>`, drawn as glyph outlines at Build time with fonts from the new `Options.Fonts` (`FontSource`; `FontSet` over font files, `SystemFonts` for the installed fonts; nil, the default, draws no text): bidi, per-character fallback, shaping with kerning and OpenType features, variable font axes, synthetic oblique, position and rotate lists, anchors, baselines, spacing, decorations and `textLength`; 369 of resvg's 416 text tests pass (was 16). `Options.MaxTextChars` bounds the text laid out, and `Group.Text` holds a text element's characters. Vertical text, colour glyphs, `@font-face` and synthetic bold are not supported yet (0.4). The `font`, `font-kerning` and `font-feature-settings` attributes are no longer read as presentation attributes (SVG 2 lists none of them); style sheets and `style` still set them. Filtered elements under a rotation or skew are filtered in an axis-aligned space and drawn rotated, as in Chrome. **API change:** `Filter` now holds a typed `filtergraph.Graph`, and the stringly `Primitive` type is removed (it was never filled in). The object bounding box of a curve now uses the curve's extremes, not its control points. All filters and offscreen content (masks, clip paths, pattern tiles) of a rendering share one work budget of 1024 units, about a microsecond, per pixel of the output with a margin of 256 pixels, so what a document may draw does not depend on the output size and the time does; filtered groups count as live layers. Filter functions never clip strokes, blurs or shadows, and a blur looks the same at every output size.
- image/gfx/filtergraph (#8, new, Experimental): SVG filter graphs on `gfx.Surface`, with limits on region pixels, nodes, live buffers and work (`ErrTooLarge`); a unit of work is about a nanosecond, and `Graph.Reach` tells how far around a visible part the source is needed. Blurs have no largest standard deviation: large ones run on a shrunk copy. The gfx blur core moved to an internal package to be shared; gfx behaviour is unchanged.

- unicode/linebreak (#10): `Options` with a `Dictionary`, and `NewBreakerOptions`, `SegmentsOptions` and `BreaksOptions` (Experimental, new in 0.3), add break opportunities inside runs of Thai, Lao, Khmer, Myanmar and other complex-context (SA) text at the word boundaries a dictionary reports. Without a dictionary nothing changes (LineBreakTest still passes in full); with one, the breaks are always a superset of the default ones.
- unicode/linebreak/dict (#10, new, Experimental): the Thai, Lao, Khmer and Myanmar word lists of ICU 78.3 (about 540 KB) and a port of ICU's dictionary break engines, as a `linebreak.Dictionary` (`Default`). Each list is built on first use (about 5 to 10 ms for Thai, 15 to 30 ms for Khmer). Checked against ICU 78 (Node's `Intl.Segmenter`) on about 24,000 lines: all match but 7 synthetic ones listed in its testdata.
- sys/mpris, sys/nowplaying (Linux): `Position` moves on by itself while the status is Playing, up to the track's length, as it does on Windows and macOS; it stood still between two reports, so `playerctl position` and widgets that poll it showed a frozen value. A setter called again after a failed `PropertiesChanged` sends the value. New `mpris.Options.OnSetVolume`, `OnSetShuffle` and `OnSetLoop` (Experimental) can refuse the desktop's change by returning an error (#80).
- sys/dbus: invalid UTF-8 in a string is sent as U+FFFD; the bus daemon disconnected the client. An object path that is not valid UTF-8 is an error from `Msg.Value` and the calls built on it (#79).
- net/ftp: a context that ends just as its call finishes no longer makes a later call on the same connection fail, and a cancel at the start or end of a `Retrieve` with a deadline is no longer lost (#71).
- net/webdav: `Quota` reads the values of a server that leaves out the status line, as the other calls do.
- net/webdav: `Options.LimitAuthToEndpoint` (off by default) sends credentials only to the endpoint's own path and below it. The package doc says what a redirect carries to another host (#70).
- net/webdav: `Client.Do` returns `ErrInsecureAuth` for a `user:password@` in the request's URL, or a credential field in its header, that would go over plain http to a host other than loopback without `Options.AllowInsecureAuth`; the credentials were sent. A `req.Host` naming a host that gets no credentials now stops them, URLs and redirects with a non-ASCII host get them as their Punycode form does, and error messages no longer show a password typed into a URL. After a redirect to a host that gets no credentials, a request with its own carries none any more. `Do` refuses a URL with `Opaque` set or a path without a leading `/` (#102).
- net/mailmsg: the ";" after a parameter and the "," after an address count towards the 78 characters of a header line; such a line could have 79 (#102).
- sys/service: a journald entry stays within `DefaultMaxLogEntry` however many large attributes a record has. Values are cut further so that the message keeps room; when there are too many attributes the last ones are left out and the entry has `TRUNCATED=1`.
- doc/markdown: `RenderMarkdown` no longer writes `&#32;` at a line's end; white space there is left out, or kept as it is before a hard break (#73). A backslash before a line ending inside text is escaped.
- doc/docx: the styles, numbering, footnotes and endnotes parts are each read once; a file that repeats a part's relationship many times had it parsed each time.
- image/tiff: the Deflate strips and tiles of a page share one decoder (40 KiB less allocated for each), and a page of hundreds of thousands of tiny Deflate, LZW or JPEG ones, whose fixed cost came to many seconds, is `ErrTooLarge` (#28).
- image/svg: an element that is referenced again (`<use>`, patterns, masks, clip paths, markers, gradients) counts one node of `Options.MaxNodes` per 256 bytes of its attributes and text, since they are read again: a few megabytes with one huge path or position list used 100,000 times took hours to parse. An SVG image shown again counts its nodes again, and dashes and the segments of shared clip paths count one node per 64.
- image/svg: a clip path used inside a mask or a pattern is applied there also when the same clip path is in force outside at the same transform.
- sys/fswatch: with the polling backend a rename made while a directory is being scanned is reported as a rename, not as a removal and a creation (#58).
- doc/markdown: `RenderMarkdown` returns `ErrTooLarge` for output over the new `Options.MaxMarkdownBytes` (Experimental; `DefaultMaxMarkdownBytes`, 32 MiB; negative for no limit). Nested quotes and lists with lazy lines, and reference links with a long address, made 134 MB of Markdown from 32 KB of source (#67).
- doc/xlsx: `Comments`, `Images`, `ConditionalFormats` and `Validations` return `ErrTooLarge` with what was read when a sheet is over a limit (65,536 of a kind), instead of a short list and no error. The shared strings and the styles are each read once; a file that repeats their relationship had them parsed each time.
- doc/docx: `FieldNames` is a function. Headers, footers and comments are written without comment markers and note references, which Word does not have there; negative right, left and gutter margins are written as 0; the properties of the `Quote` and `SourceCode` styles are in the order the file format's schema asks for.
- sys/notify, sys/power, sys/trash, sys/service, sys/autostart (Linux): a `SNAP` variable inherited from a terminal that is itself a Snap no longer makes them act as in a sandbox (portals instead of the desktop's services; sys/service refused to work): the program's own executable must lie in the snap. sys/nowplaying uses `FLATPAK_ID` only inside a Flatpak.
- sys/autostart (Linux, BSD): the temporary file for the autostart entry has a random name and is always made new, so a link planted under the old fixed name is no longer written through; `Disable` writes the same way.
- app/cli (#16, new, Experimental): a tree of commands on standard `flag.FlagSet`s, with generated help, environment variable fallbacks and shell completion.
- app/crash (radlib #498, new, Experimental): keeps what a desktop program printed when it crashed and returns it as a `Report` at the next start.
- app/cron (radlib #488, new, Experimental): parses cron schedules and runs jobs on them.
- app/logging (radlib #482, new, Experimental): a log file that rotates itself and a coloured terminal handler, for `log/slog`.
- app/settings (radlib #469, new, Experimental): keeps an app's settings in a Go struct and a TOML file in the user's configuration folder, and follows changes made outside the program.
- app/undo (radlib #472, new, Experimental): undo and redo history with merging, groups and a clean mark.
- app/update: `Checker` decides when to check for updates, remembers Skip and Later, and goes back to the previous version when a new one does not start (radlib #509).
- doc/docx, doc/xlsx, doc/odf: doc/docx reads and writes headers, footers, comments, text boxes and page fields; doc/xlsx reads and writes comments, images, conditional formats and validations; doc/odf writes .odt and .ods files (#9).
- doc/markdown: `FromHTML` converts HTML to Markdown (radlib #514).
- doc/pdf: `CCITTFaxDecode` (fax) streams are decoded.
- crypto/age (radlib #494, new, Experimental): encrypts and decrypts files in the age v1 format.
- crypto/argon2, crypto/bcrypt (radlib #341, new, Experimental): password hashes.
- encoding/feed (radlib #504, new, Experimental): reads RSS, Atom and JSON Feed, and reads and writes OPML.
- encoding/ics: recurring events are expanded (`Occurrences`, `Rule`) and VTIMEZONE rules are read (radlib #515).
- encoding/jsonc, encoding/msgpack (radlib #344, new, Experimental): JSON with comments and trailing commas; MessagePack.
- encoding/uuid (radlib #468, new, Experimental): UUID versions 4, 5 and 7.
- font/fontconfig (radlib #347, new, Experimental): reads fontconfig's configuration and the GNOME and KDE font settings. font/sysfont uses it on Linux and the BSDs: `SansSerif` and `Monospace` list the user's chosen fonts first, so RadUI apps use the desktop's font.
- image/bmp, image/ico, image/tiff (radlib #342, new, Experimental): read and write BMP, Windows icons and cursors, and TIFF.
- image/imghash (radlib #521, new, Experimental): hashes for finding similar images, BlurHash and dominant colours.
- intl/po (radlib #486, new, Experimental): reads and writes gettext PO and MO files and loads them into intl/message.
- math/geom (radlib #485, new, Experimental): 2D points, segments, polygons, curves and an R-tree.
- media/tags (radlib #477, #540, new, Experimental): reads and writes the tags and cover art of audio files.
- net/download (radlib #478, new, Experimental): downloads to a file that resume and are checked.
- net/jsonrpc (radlib #479, new, Experimental): JSON-RPC 2.0 over any byte stream.
- net/mdns: DNS-SD, `RegisterService`, `Browse` and `ResolveService` (radlib #516). A `Responder` sends unicast replies only to sources on a local link (radlib #555).
- net/retry (radlib #466, new, Experimental): retries with exponential backoff, and rate limits.
- net/ssh: TCP and Unix socket forwarding (`Client.Dial`, `Client.Listen`), jump hosts, and reading `ssh_config` (radlib #517).
- net/sysproxy (radlib #496, new, Experimental): picks a request's proxy from the desktop's settings.
- net/webdav, net/webdav/caldav, net/webdav/carddav (#17, new, Experimental): WebDAV, calendar and address book clients.
- storage/kv: `Backup`, `CompactTo`, `Stats` and `Bucket.NextSequence` (radlib #499).
- storage/kv/table (radlib #503, new, Experimental): typed records with secondary indexes in a storage/kv bucket.
- storage/lru (radlib #343, new, Experimental): bounded in-memory caches.
- sys/assoc: registers URL schemes and file types on Windows too (radlib #497), and lists and starts other handlers and shows files in the file manager (`Handlers`, `OpenWith`, `Reveal`, radlib #502).
- sys/atomicfile (radlib #464, new, Experimental): replaces a file so that a crash never leaves it half written.
- sys/flock (radlib #465, new, Experimental): file locks shared between processes.
- sys/fswatch: `Options.Debounce`, `Watcher.Ignore` and `Watcher.Suppress` (radlib #500).
- sys/icontheme (radlib #473, new, Experimental): finds icons by name in the desktop's icon theme.
- sys/keyring, sys/autostart, sys/idle, sys/power, sys/hotkey, sys/netmon, sys/fswatch: Windows backends (#12), run on GitHub runners only.
- sys/launcher (radui #243, new, Experimental): a count, a progress bar and an urgent flag on the app's own icon.
- sys/mimeinfo (radlib #470, new, Experimental): a file's type, description and icon names from the shared MIME database.
- sys/notify, sys/tray: Windows backends (radlib #340); sys/notify shows toasts through WinRT when `Options.DesktopEntry` is set (#6). Not yet run on a Windows desktop.
- sys/portal: `PreparePrint`, `Print` and `OpenDirectory` (radlib #543, Experimental).
- sys/proc (radlib #484, new, Experimental): lists processes and ends a program with everything it started.
- sys/pty: ConPTY on Windows (radlib #513).
- sys/recent (radlib #476, new, Experimental): the desktop's list of recently used files.
- sys/service (#14, new, Experimental): runs a program as a background service, and installs, starts, stops and queries services.
- sys/shellenv (radlib #512, new, Experimental): the environment the user's login shell would give.
- sys/sysinfo (radlib #507, new, Experimental): CPU, memory, disk and network numbers and the system's identity.
- sys/term (radlib #467, new, Experimental): raw mode, terminal size, colours and password input.
- sys/term/progress (#15, new, Experimental): progress bars and spinners for terminals.
- sys/thumbnail (radlib #474, new, Experimental): the desktop's shared thumbnail cache.
- sys/volume (radlib #475, new, Experimental): mounted volumes, free space, mount, unmount and eject.
- text/ansi (#15, new, Experimental): measures, cuts and wraps text with terminal escape sequences.
- text/diff (radlib #344, new, Experimental): finds differences, and writes, reads and applies unified diffs.
- text/editorconfig (radlib #480, new, Experimental): the EditorConfig settings of a file.
- text/glob (radlib #343, new, Experimental): file patterns with `**` and braces, and `.gitignore` rules.
- text/highlight: a line that takes too many regular expression steps is left unstyled from there on (radlib #535).
- text/linkify (radlib #510, new, Experimental): finds URLs, e-mail addresses and domain names in text.
- text/semver (radlib #343, new, Experimental): semantic versions and npm-style ranges.
- text/textenc: `Detect` guesses a text's encoding, and `CountLineEndings` (radlib #481).
- text/vt/keys: `Decoder` turns the bytes a terminal sends into keys, pastes and replies (#15, Experimental).
- unicode/emoji, unicode/emoji/annotations (radlib #483, new, Experimental): emoji data, and emoji names and keywords in about 160 locales.
- web/html/sanitize (radlib #505, new, Experimental): reduces untrusted HTML to an allow-list.
- web/pagemeta (radlib #511, new, Experimental): title, description, images, icons and feeds of a web page.
- app/install (macOS): Install with file types or URL schemes no longer fails with "not running from an app bundle" after it has moved the app: the app is registered with Launch Services in its new place and by its identifier. An app whose registration fails stays installed as Partial, and Uninstall removes it (#106).
- sys/screenshot: the doc of `Pick` says that it needs the Screen Recording permission on macOS, and the smoke kit asks for it (#106).
- font/color: a glyph that an sbix bitmap size has no image for is taken from the next larger size that has one. Apple Color Emoji of macOS 26 leaves about 150 emoji out of some sizes, and those were blank, in the emoji picker for one (#108).

### RadUI
- text (#10): Thai, Lao, Khmer and Myanmar wrap at word boundaries from radlib `unicode/linebreak/dict` (Experimental) instead of only at spaces, in every layout (labels, text areas, rich text). Programs grow by about 580 KB; build with `-tags radui_nodict` to leave the word lists out. Fallback fonts for Lao, Khmer and Myanmar (Noto Sans, the macOS Sangam MN fonts, Lao UI, Khmer UI, Myanmar Text). The widgets example has a "SEA text" page.
- widget/emojipicker (#44, new, Experimental): an emoji picker. `Picker` shows a search field (names and keywords in the app's locale), a category bar, a grid with a recent section, a preview line and a skin tone button; a right click, long press, Menu key or Shift+F10 opens an emoji's skin tone variants, including mixed tones. `ShowFor` opens it at a text widget's caret and inserts the pick, `ShowAt` only reports it (reactions). Shift keeps it open. Tone and recent list come and go through `Options` and callbacks, so the app saves them; a recent list read back is checked. Emoji the fonts cannot draw as one colour glyph are hidden (`CanDraw`, `Options.Show`). `Suggest` completes `:shortcodes` in a `TextField`.
- widget: `TextInserter`, `InsertText` and `InsertText` methods on `TextField`, `TextArea` and `CodeEditor` put text at the caret as one undo step, refused whole when it would pass `MaxLength`, fail the `Filter` or meet a read-only widget (#44, Experimental). `RichEditor` is a `TextInserter` too.
- widget: `GridView.ClickActivates`, `OnHover`, `OnCursor`, `OnScroll`, `CursorTile` and `TopSection`, for pickers and launchers (#44, Experimental).
- widget: `Base.ShowPopoverNear` shows a popover at a rectangle, such as a caret, that still takes the widget's theme and direction (#44, Experimental).
- widget: a paste or typed text cut at `MaxLength` now ends at a whole character (grapheme cluster), so an emoji sequence, a flag or a letter with its accents goes in whole or not at all; it could leave half of a family emoji. When nothing fits, a selection is kept instead of deleted. A Tab or Shift+Tab over several lines in a `TextArea` that would pass `MaxLength` is refused whole; it was cut, losing the end of the lines (#44).
- widget: `RichEditor` (#41, Experimental), a styled text editor for mail and chat composers: bold, italic, strikethrough, code, links and pictures in paragraphs, headings, bulleted, numbered and task lists, quotes and code blocks. It reads and writes Markdown, `Block`s and HTML, copies Markdown, HTML and plain text, pastes them (pasted HTML and Markdown lose raw HTML and unsafe addresses), and keeps Markdown it cannot show as formats (tables, raw HTML, footnotes) as source. `FormatActions` gives its commands with shortcuts and icons; `TextFormat`, `ParagraphFormat` and `MaxRichIndent` go with it. New `Strings` entries in every shipped language; `examples/composer` shows it. Markdown typed as you go, spell checking in the editor and paste from Google Docs and Word are planned for 0.4.
- widget: `RichEditor` fixes. Tab on several selected code lines no longer panics when `MaxLength` leaves no room; it does nothing then. Spaces at the ends of bold, italic and struck text are written outside the Markdown delimiters, and the `<strong>`, `<em>` and `<del>` tags written for emphasis Markdown cannot delimit (bold `(b)` in `a(b)`) are read back as formats instead of tag text, on load and on paste. A paste cut at `MaxLength` puts in a picture's text instead of a stray U+FFFC. A picture joined onto a kept table line is written as Markdown. What an edit leaves of an inline HTML tag is plain text, and a link leaves a partly selected tag alone.
- widget: `RichEditor` keeps footnote definitions that were edited or that nothing refers to; they were dropped from the Markdown (#67), as was a reference in a table when the table was edited. `HTML` now holds footnote references in ordinary paragraphs too.
- widget: the undo history of `TextField`, `TextArea` and `RichEditor` is also limited to about 64 MB, so a long rich document keeps fewer than 500 steps; a step no longer keeps the whole old text in memory (#67).
- widget: `InsertText` and `emojipicker.Picker.ShowFor` refuse a disabled widget, and `InsertText` into a `RichEditor` no longer deletes the selection when nothing is left to insert.
- widget: the tooltip follows the pointer when it moves from a widget to the one around it; the inner widget's tooltip stayed and the outer one's did not come. Enter, Leave and PointerCancel handlers may close or open layers, hide or remove widgets: `Root.Pop` called from a handler that `Pop` itself runs no longer panics or removes another layer (#72).
- widget/chart: `LineChart` and `Sparkline` stop watching their series when they leave the tree (`Detached`, Experimental); a series that did not change any more kept every chart that had shown it.
- widget/terminal: `View.OnPixels` and `View.PixelSize` (Experimental) give the grid's size in device pixels, for a caller of `Attach` that forwards sizes, such as an SSH window change (#60).
- widget/icon: `Strikethrough`, `NumberedList`, `Checklist` and `Quote` (#41).
- widget/terminal (#43, new, Experimental): `Output`, a read-only view of ANSI-coloured output with follow and scroll lock, writers for any goroutine with a bounded queue, selection, copy, OSC 8 links and FindBar search; and `View`, an interactive terminal on a `sys/pty` program (`Start`) or any stream (`Attach`) with keys through `vt/keys`, mouse reports, IME, bracketed paste, focus reports and OSC 52 set only through `OnClipboard` (reading the clipboard is never allowed). Images and shell-integration UI are not drawn (0.4). Example: `go run ./radui/examples/terminal`.
- widget/chart (#40, new, Experimental): charts for dashboards and reports. `LineChart` (numbers or times on x, several series, gaps for NaN, an optional area fill, a live window with `Axis.Span`), `Sparkline`, `BarChart` (grouped, stacked or horizontal), `Gauge` (arc or ring, threshold levels) and `Donut` (up to 8 slices, the rest folded into "Other"). Data lives in `Series`, a bounded ring buffer (10,000 points by default) that redraws its charts when appended to. Ticks are placed at round steps and at calendar steps for times (DST-safe), labels follow `Root.Locale`, long lines are thinned per pixel column, and hover shows a tooltip. Each chart has a spoken summary, arrow-key stepping with announcements, and "Copy data" (tab-separated). Colours come from `Palette` (light and dark), slot 0 is the theme's accent. Known gaps: the words charts make up themselves (the spoken summary, "Other", "Copy data") are English, and apps replace them through `SetDescription`, `SetOtherLabel`, `PointLabel` and `Base.ContextMenu`; on macOS and Windows numbers and dates are en-US unless the app calls `Root.SetLocale`; painting 8 lines of 10,000 points at 1200 by 400 and scale 2 takes about 40 ms. Checked with headless and golden tests only. Example: `go run ./radui/examples/charts`.
- widget/dock (#42, new, Experimental): dock panels for IDE-style editors and CAD apps. Tab groups and splits around an optional center widget; the user drags a tab or a group's grip onto a tab strip, a group's side, the center's sides or the window's edge, or uses the group's menu, and F6 moves between groups. A panel dragged out of every window, or floated from the menu, opens in a tool window of its own and docks again when dragged back. `Layout` is plain data (toml and json tags) for the app's settings, with each floating window's size and place; `SetLayout` checks a saved or hand-edited one against depth, node and window limits. Example: `radui/examples/dock`. Not yet checked on real desktops.
- window: tool windows (#42, Experimental): `Options.ToolWindow` for an owned window that is not modal and stays out of the task bar (X11 utility type, Windows `WS_EX_TOOLWINDOW`, macOS floating level without a child window, Wayland `set_parent` without xdg-dialog), and `Options.ScreenX`, `ScreenY` and `Positioned` to open a window at a desktop position (not on Wayland). `DragEndEvent` gains `Kind` (`DragEndDropped`, `DragEndCancelled`, `DragEndUnknown`) and the end point where the platform gives one.
- widget: `Root.OpenToolWindow` and `ToolWindowOptions` (#42, Experimental) show a widget in a tool window driven by the owner Root, with unused keys going to the owner's shortcuts and Actions; `ErrNoToolWindow` where the host is not a window. `TabBar.OnDragOut` and `TabBar.TabRect` let a tab be dragged out of its bar, and `Drag.DroppedOutside` and `Drag.DropPoint` tell whether a drag ended outside every window of the app, and where.
- window (macOS): a drag that carries only the app's own private types, such as a dock panel, is no longer handed to AppKit. AppKit held up the app until the button was released and did not show the drag to the app's windows, so a floating panel could not be dragged back into the main window by its tab. The app now goes on running during such a drag, the window under the pointer shows where the panel would go and takes it, and `DragEndEvent` says for certain whether it was dropped or cancelled. `RADUI_COCOA_DEBUG=1` prints the steps (#107).
- widget (Windows): a drag that left a window of the app and is dropped on one of them is no longer ignored when Windows hands its data over padded with zero bytes (#107).
- widget/terminal: cells fall on whole device pixels at any UI scale (`Root.SetUIScale`, `ZoomKeys`, `FollowTextScale`), not only at the window's scale, so column edges and background runs stay sharp when zoomed; the pixel sizes given to programs (the pty's window size, the cell size reports, SGR-pixel mouse reports) are device pixels with the zoom included.
- widget: `NewFindBar` also takes a `*terminal.Output` or `*terminal.View`; over a View it opens on Primary+Shift+F too.
- widget: `TextField.Replace` / `TextArea.Replace` (and FindBar replace, `IndentLines`, `ToggleLinePrefix`, `WrapSelection`, `InsertLink`) no longer run `OnChange` and bound `Value` subscribers with `MaxLength` 0 and `ReadOnly` false: they read the real values, a nested `Replace` from them is refused when it does not fit the max length, and `SetMaxLength` / `SetReadOnly` called from them are kept (#334).
- a11y: on Windows, `Busy` hides the UI Automation RangeValue pattern only of a progress bar (an indeterminate one), as on Linux and macOS and as the package doc says; a busy slider, spin button or split pane kept no RangeValue, so screen readers could not read or set its value (#335).
- widget: a `TitleBar` moved from one Root to another keeps its title bar areas when the old Root next lays out; it lost them, so a layer popped from over the bar in the new window stayed a client area there and that part of the bar did not drag the window (#336).
- window, widget: the 0.3 size calls follow the #330 cap: `Window.SetSize`, `SetMinSize` and `SetMaxSize` cap at 16384 logical units (on Wayland `SetSize` also keeps the buffer within 16384 device pixels a side), and `MaxSavedWindowSide` is now 16384, so a `StateKeeper` no longer restores a saved size the window would cap (#330).
- widget/lspedit (#13, Experimental): language-server features for `CodeEditor` over `net/lsp`: diagnostics as gutter marks and wavy underlines, completion with imports, hover text and diagnostics in one box, signature help, Ctrl+click (Command+click) to a definition, and Actions for Go to Definition (F12), Find References (Shift+F12), Rename Symbol (F2), Format Document (Shift+Alt+F) and Quick Fix (Primary+.). `Workspace` runs one server for many editors and restarts it after a crash. Files that are not open change only inside `EditFolders`. `go run ./examples/lspedit file.go` tries it.
- widget/lspedit: Rename Symbol maps the caret from the version it was asked at, so text typed before the caret while a full-sync or slow server catches up no longer moves the rename to another symbol. Long toasts and hover text are cut at a character boundary, not inside a UTF-8 character.
- widget: `CodeEditor` hooks for language servers (#13, Experimental): `OffsetAt`, `OffsetRect`, `OnRest`, `OnTyped`, `OnTextClick`, `ShowInfo` and `CloseInfo`. Completion answers that come after the text changed are moved through the edits, or dropped when they no longer fit (#49).
- widget: radui's built-in text (dialog buttons, context menus, accessible names) now follows the locale (#268): tables for de, es, fr, it, ja, nl, pl, pt, ru and zh-Hans (`StringsFor`). Until the app calls `Root.SetLocale` it follows the environment's messages locale (`LANGUAGE`, `LC_ALL`, `LC_MESSAGES`, `LANG`), so a desktop in another language no longer shows English buttons; dates and numbers still follow `LC_TIME`. On Windows and macOS these are usually unset: call `SetLocale` with the user's language. Apps whose tests compare built-in text should pin the locale.
- widget: `Root.SetStrings(Strings{})` now returns to the locale's table instead of English; pass `StringsFor` of an English tag for a whole English table (#268).
- widget: pushing an `Overlay` layer (a toast, the `widget/inspect` overlay) no longer closes an open tooltip.
- widget: `NavView` (#276, Experimental), a sidebar of destinations (icon, label, badge, sections) that switches the page and collapses to icons (`NavRail`) or a drawer (`NavDrawer`) when narrow; `PageStack`, drill-down pages under a back button and title (Alt+Left, Command+[ on macOS, mouse back); `Wizard` on PageStack with Back, Next/Finish and Cancel, a step list, per-page validation gating Next, branching (`WizardPage.Next`), background `Work` with progress and Retry, `OnEnter` for a summary page, full-window or `Root.ShowWizard`. New `Strings` fields `Back`, `Next`, `Finish`, `Retry`, `Steps`, `Navigation`, `ToggleNavigation`.
- widget: `DocumentController` (#242, Experimental) for document-based apps: path and modified state in the window title (or `SetUndoStack` to follow an `app/undo` clean mark), "Save changes?" on close (`Root.OnClose = doc.MayClose`) and before New/Open (`ConfirmClose`), `Open`/`Save`/`SaveAs` through `Root.ShowFileDialog`, the app's `recent.MRU` and the desktop's recent list, `HandleArgs` for files from a second launch (`assoc.Targets`), and `Actions` (New, Open, Save, Save As with their shortcuts). New `Strings` fields `Untitled`, `SaveChanges`, `UnsavedChangesLost`, `DontSave`, `Save`, `SaveAs`, `NewDocument`, `OpenDocument`, `CouldNotOpen`, `CouldNotSave`.
- docs: `docs/mvvm.md` and `examples/mvvm` (#293) show a simple model / view-model / view built on `Value`, the `Bind...` methods and `Action`, tested headlessly with `widgettest`. No new API.
- a11y: Windows screen-reader support (#51, Experimental): `Open` on Windows serves the tree to UI Automation (Narrator, NVDA) through a provider written in Go without cgo. Needs `Options.Native` (the HWND). Not yet checked on a Windows PC; the checks are on #51.
- window: owned and modal windows (#38, Experimental): `Options.Owner` and `Options.Modal`, `Window.Owner`, `Window.Modal` and `ErrBadOwner`. An owned window closes and hides with its owner, and a modal one holds back its owner's input. Native hints on every platform: Wayland `xdg_toplevel.set_parent` and xdg-dialog-v1, X11 `WM_TRANSIENT_FOR` and the dialog type and modal state, Windows an owner HWND with the owner disabled while modal, macOS a child window. Not yet checked on real desktops.
- widget: dialogs in windows of their own (#38, Experimental): `Root.ShowDialogWindow`, `Dialog.Window` and `ErrNoDialogWindow`, and `Root.DialogWindows` to show every dialog (Alert, Confirm, Prompt, wizards, DocumentController) that way. A dialog window can be moved off the main window and be bigger than it. In-window dialogs stay the default. Where no window can open (offscreen hosts, fullscreen windows), the dialog shows in the window as before.
- a11y: a modal window root is served as a dialog: AT-SPI role dialog, UI Automation IsDialog, macOS subrole AXDialog (#38).
- window: a modal window no longer holds back the end of a composition its owner had shown (on X11 the input method commits it when the owner loses the focus to the modal window), so the composed text is inserted instead of lost; updates and new compositions are still held back.
- widget: a dialog window no longer grows past its monitor's work area when its content is taller (the button row went off-screen on Wayland and macOS), and no longer sets its old height back each frame after the user resizes it: it keeps a minimum size instead, and asks for a taller window only when the content grows.
- window: richer drag and drop on Windows (#36, Experimental there), on one MIME-to-format table shared with the clipboard (#39). `DropEvent.Mimes` now lists every type the source offers that maps to a MIME type: `text/uri-list` (files and web links, first), `text/plain;charset=utf-8`, `text/html` ("HTML Format"), `image/png` ("PNG", CF_DIBV5 or CF_DIB), `text/rtf` ("Rich Text Format") and formats registered under a MIME type's name; before, it listed only files, links and text. Only the accepted type is read. A drop is refused when the source's block or the decoded data is over 64 MiB, also when a DIB re-encoded as PNG grows past it. `Window.StartDrag` offers every type it is given, written as `SetClipboardData` writes it. Explorer's drag image shows over the window. Not yet: virtual files (mail attachments) and a drag image for drags out (0.4).
- window: on Windows the clipboard maps "Rich Text Format" to and from `text/rtf`, and an app type with the name of one of the table's own formats ("HTML Format", "PNG", "Rich Text Format") no longer replaces the converted data under that name (#36).
- a11y: on Windows a menu, dropdown list or tooltip that package widget shows in a native popup window is served to UI Automation from that window, as a fragment root of its own (#36, Experimental). Pointing at an open menu finds its items, a popup no longer shows as an extra empty window, and its bounds follow the popup's own monitor and scale. Up to 64 popup windows per window are served this way; more stay in the window's own tree.
- widget: `Root.AccessTree` clips a native popup layer to its own window instead of the top-level window, so items of a menu or combo list that reach past the window edge are no longer marked `Offscreen`. This shows on every platform: AT-SPI, macOS and UI Automation (#36).
- text, widget: text in one colour is drawn with gamma-correct coverage, and below 18 device pixels with slightly darker stems (not on macOS). `Theme.NoTextGamma` and `NoStemDarkening` give the 0.2 pixels (radui #192).
- text: variable fonts with TrueType outlines are drawn at the weight asked for, not at their default one (radlib #162). `Font.Instance` picks other axes.
- widget/print (radui #248, new, Experimental): prints widgets or a PDF through the system print dialog on Linux, and widgets on Windows (not yet run there).
- widget/tray (radui #243, new, Experimental): a tray icon, its menu, notifications and the app icon's badge, with callbacks on the UI goroutine.
- widget/updateprompt (radui #278, new, Experimental): dialogs or a banner for updates found by app/update.
- widget/inspect (radui #280, new, Experimental): a debugging overlay for layout, focus, accessibility and repaints.
- widget/widgettest (radui #223, new, Experimental): drives a widget tree in tests without a display.
- widget: data binding (radui #251, Experimental): `Value`, `Bind` and the `Bind...` methods of the input widgets.
- widget: `Action`, one command shown in menus, toolbars, buttons and the command palette; `Keymap` and `ShortcutEditor` let the user change shortcuts.
- widget: form validation with `Validate`, `Check` and `SetError` on input fields.
- widget: `Banner`, a message bar inside a pane; `EmptyState`, for a view with nothing to show.
- widget: `Badge`, `Chip` and `Avatar`.
- widget: `Breadcrumb`, a path bar that can be typed in.
- widget: `ComboBox`, a text field with a list to choose from; `TextField.Suggest` offers completions.
- widget: `DiffView`, two versions of a text in one column or side by side.
- widget: `FindBar`, find and replace for editors and documents.
- widget: `GridView`, a grid of tiles for millions of items.
- widget: `TreeTable`, a table whose rows are a tree; `Table` gains cell editing and columns that can be moved and hidden, and `Tree` check boxes.
- widget: `List` rows of different heights, section headers, inline rename, and drag and drop between lists, tables, trees and grids (`Drag`).
- widget: `CodeEditor` completion list, decorations and gutter marks.
- widget: `MenuButton`, `SplitButton` and `SegmentedControl`.
- widget: `TimePicker`, a field for a time of day in the locale's order.
- widget: `Panes`, any number of panes with movable dividers; `ScrollSync`, an editor and its Markdown preview scrolled together.
- widget: `SeekBar`, `VolumeControl` and `TransportControls` for media players.
- widget: `SettingsView`, a preferences page with categories and search.
- widget: `Wizard`, a series of pages with a step list (radui #276).
- widget: `ZoomView`, a picture or canvas to zoom and pan.
- widget: `TitleBar`, a title bar the app draws itself (radui #282).
- widget: `Root.Go`, `Task` and `TaskView`, background work with progress and Cancel.
- widget: `AsyncImage` and `ImageCache` load pictures in the background; `Image` plays animated pictures and can zoom.
- widget: `RunApp` serves several windows (`App.OpenWindow`) and can keep one running copy (`AppOptions.SingleInstance`); `StateKeeper` saves window and widget state.
- widget: `Root.Tween` and `Root.Transitions` (off by default) animate; the desktop's reduce-motion setting is followed (radui #287).
- widget: `Root.SetUIScale`, `ZoomIn`, `ZoomOut` and `FollowTextScale` zoom the whole interface.
- widget: the Menu key and Shift+F10 open the focused widget's context menu.
- widget, a11y: `Root.Announce` has screen readers say a message; `Invalid` and `Busy` states; `a11y.Check` finds controls without a name.
- window: menus, dropdowns and tooltips are native popups on Windows (radui #49); `Root.NativePopups = false` draws them inside the window. Not yet run on a Windows desktop.
- window: drag and drop and inline input method composition on Windows (radui #52, #50). Not yet run on a Windows desktop.
- window: touch, pen and touchpad gestures (`TouchEvent`, `PenEvent`, `GestureEvent`), not on X11.
- window: any data type on the clipboard (`SetClipboardData`, radui #186), `LockPointer` (radui #279) and cursors from pictures.
- window: monitors, desktop position (radui #286), size limits, icon, keep above, hide and show, and `RequestAttention`.
- window, widget: clicks no longer stop working after a window was resized on macOS (#104). The outer points of the content belong to the window's resize border too, and AppKit keeps the mouse-up of a press there, so the button counted as held for good and the widget clicked next (a text area, say) got every later click. A press that AppKit takes for a resize, or for the traffic lights of a custom title bar, is no longer reported (a click on the border is reported when the button goes up, as macOS 27 decides only at the first drag); a press whose mouse-up got lost another way, or that became a drag and drop, is released; and on every platform a new press of a button that a `Root` still counts as held ends the old press.
- window (macOS): a change of light and dark, the accent colour, Increase contrast or Reduce motion in System Settings is reported at once as an `AppearanceEvent`; it was noticed only when another window got the keyboard. The charts example's Dark switch, the widgets example's one on the Theme page and Notes' Dark Mode item show the current look, also after the system changed it (#109).
- window (macOS): Cmd+Q while a modal window (a dialog in its own window) is open asks every window to close, as the Quit item in the application menu does. It did nothing when the app had a menu item of its own with that key (#111).
- window (macOS): when a dialog or tool window that has the keyboard closes or is hidden, its owner gets the keyboard back. After a dialog no window had it, so keys did nothing until a click (#111).

## Unreleased (0.2.2)

### RadLib

- `text/regex`: Oniguruma `\b` and `\B` take about half the time.

- `storage/kv`: a file with a long free list no longer grows exponentially while a read transaction stays open beside many commits (#83).

- `storage/kv`: opening a database for writing now makes its newest version durable first. Before, a program that died in the middle of a commit (or whose sync failed), followed by a power cut during the first commit after the next `Open`, could leave the file corrupt (#84).

- `sys/fswatch`: a directory deleted inside a recursive watch is no longer sometimes missed on macOS.

- `media/ogg`: the header packets and unfinished packets of the streams that play together are bounded in all, at 16 times `MaxPacket` (256 MiB by default, never under 16 MiB); more is `ErrTooLarge`. Each packet was bounded but their sum was not, so a small file could take gigabytes. A packet spread over many small pages is no longer copied whole for every page (#103).

- `media/ogg`: a `Seek` to the start no longer sets `Reader.MaxPacket` back to the default, no longer adds the later tracks of a chained file a second time, and goes to where the source stood when the Reader was made (#103).

- `media/mp4`: the samples that tables list are bounded over all tracks together, and `MaxHeader` counts every moov box of the file. Reading a stream no longer keeps the largest fragment of every track (#103).

- `media/matroska`: the names, languages and codec IDs of all tracks together are bounded by `MaxHeader`, and the packets `Seek` reads ahead are bounded by their bytes too (#103).

## 0.2.1 (2026-12-20)

Moved to one module `git.radon.win/radon/radgo`. RadLib imports are now `git.radon.win/radon/radgo/radlib/...` and RadUI imports are `git.radon.win/radon/radgo/radui/...`. There is no `/v2` suffix.

**Untested on real machines:** no re-smoke was run for 0.2.1 (Josh, Dec 20, 2026). The fixes #563, #564 (RadLib) and #322, #324, #326 (RadUI) are not confirmed on real machines and their issues stay open. See [release/v0.2.1-notes.md](release/v0.2.1-notes.md).

### RadLib

- `storage/kv`: a file written by kv 0.3 opens again: 0.2.x reads the 16-byte catalog entry of a bucket that used `NextSequence` (root page and sequence) and keeps the sequence when it rewrites the entry, so the file goes back to 0.3 intact (#538).

- `sys/fswatch`: on macOS and the BSDs (kqueue), a directory renamed or moved below an `AddRecursive` root no longer stays watched under its old name: the watches of the old name and of everything below it end (no descriptor leak, no later REMOVE under the old name or from outside the tree) and the new name is watched afresh. A deleted directory is still reported with what was in it (#564).

- `sys/fswatch`: on Windows, opening a directory that fails for a moment with a sharing violation (a virus scanner or the indexer holding a just-renamed directory) or access denied (a directory being deleted) is tried again for about 150 ms before it is reported on `Errors`, on both the native and the polling backend (#563).

- `sys/fileop`: the Windows rule for an absolute link target no longer asks the host's `filepath.VolumeName`, so a target such as `1:foo` (no drive is named "1:") is relative on Windows as everywhere else, and TestIssue455RootTarget passes on Windows (#562).

### RadUI

- Tests: the Wayland end-to-end tests run again with the README command (`WAYLAND_DISPLAY=wayland-1` under `IsolatedMain`), and the sway-only checks ask the compositor behind the socket instead of matching the name `wayland-1` (#288).
- `widget`: a right click on a `List`, `Table`, `Tree` or `ListOf` row selects the row and opens the widget's `ContextMenu` again; the List took every press, so only the Menu key and Shift+F10 opened it (#289).
- `gfx/pdfcanvas`: glyphs of a font doc/pdf cannot embed yet (CFF2 outlines or a variable font's instance, such as Fedora's Noto Sans CJK, the default CJK fallback there) are drawn as vector paths with their text kept in an invisible text layer; they were bitmaps with no text, so PDF export lost copy, search and screen-reader text for CJK on Fedora (#320).
- `text`: `SystemFonts` and `Catalog` fall back to the stock Windows fonts for scripts Segoe UI lacks: Microsoft YaHei UI, Yu Gothic UI and Microsoft JhengHei UI (CJK, Simplified Chinese first as on Linux and macOS), Malgun Gothic (Korean), Nirmala UI (Indic), Leelawadee UI (Thai), Segoe UI Symbol and Segoe UI Historic. CJK drew as boxes on Windows (#322).
- Tests: `gfx/pdfcanvas` `TestDrawGlyphsMixedFontText` accepts a run drawn wholly by one fallback font, as on macOS, where Arial Unicode MS draws both the Hebrew and the CJK of the rtl-hebrew-cjk case; with `RADUI_REQUIRE_FONTS=1` it failed there as a missing font (#325).
- `window`: window sizes are capped so a framebuffer fits the platform's sizes: `Options` `Width`, `Height` and the size limits at 16384 logical units, and on Wayland the whole buffer at 16384 device pixels on a side (about 8192 logical at scale 2). A window over about 23170 by 23170 device pixels wrapped the int32 size of `wl_shm.create_pool` and the compositor disconnected the app; the buffer size is now counted in int64 and a size that does not fit is an error from `Framebuffer`. On 386 the X11 buffer size no longer wraps `int` (#330).
- Tests: `TestPyatspi` names the push button role by its value, so it passes with newer at-spi2 (Fedora 45), which calls it "button" instead of "push button" (#321).
- Tests: under `IsolatedMain` with the end-to-end tests opted in, a relative `WAYLAND_DISPLAY` is joined to the runtime directory as a Unix path, so the `internal/testutil` session tests pass on Windows, where it had backslashes (#323).
- Tests: under `-v`, `IsolatedMain` and `IsolatedRun` print the exit code of `m.Run` and any error removing their runtime directory to stderr, so a test binary that dies after its last test can be told from one that failed (diagnostic for #324; the windows/386 `window` failure itself is not fixed).
- Notes app: after Quit, each shutdown step that does not save files is bounded to 3 seconds; one that overruns is named in the log and the process ends, so Notes no longer stays alive after Quit from the macOS menu-bar icon. `RADUI_NOTES_DEBUG_QUIT=1` logs the steps and, on an overrun, the goroutine stacks. The step that hung on the Mac is not yet known (#326).
- `widget`: during `TextField.Replace` / `TextArea.Replace` on a read-only field, `OnChange` no longer runs with the field made writable, and `SetReadOnly` called from `OnChange` is kept; it was undone when Replace finished (#334).

## RadLib history

Entries below are the old radlib-go changelog, unchanged except for fixed links and the radgo version in the 0.2.0 heading. Version numbers in the entries are the old radlib-go numbers (see the version map).

### 0.2.0 (old v2.0.0, 2026-12-18)

New major version: the module path is `git.radon.win/radon/radlib-go/v2`, so every import changes. Locked API breaks (listed in [api-breaks.txt](api-breaks.txt)): `sys/notify` and `sys/tray` `New(ctx, *Options)` (#192), `text/atom` renamed `text/intern` (#195), `RecommendedCallTimeout` renamed `DefaultCallTimeout` with a 25 s default bound (#222); apicompat against v1.3.0 reports 0 failing. Also: 10 new experimental packages (net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo, text/vt, text/vt/keys, encoding/ics, sys/trash), the 2.0 bug-hunt fixes (#329-#463) and the Dec 18 bug dive fixes (#522-#533, #536), and behaviour changes listed in the notes. See [release/v2.0.0-notes.md](release/archive/radlib/v2.0.0-notes.md). The real-machine smoke kit passed on macOS arm64 and Windows 11 x64 (Dec 17); Windows 11 arm64, Fedora KDE Wayland and Raspberry Pi 5 were not run before the tag (Josh) and are untested. Fixes go out as 2.0.x.

### v1.3.0 (2026-12-16)

Formerly planned as v1.2.1; renamed because the release adds API on the radui-go side. radlib-go itself adds no exported API: bug hunt 3 (#229-#296) and bug hunt 4 (#299-#327) fixes, the LZMA encoder fix (#328, high severity), hardening limits and a few behaviour changes. See [release/v1.3.0-notes.md](release/archive/radlib/v1.3.0-notes.md). Real-machine checks #185, #50, #49 were not run (Josh: assume good) and are untested. #51 and #15 were moved off v1.3.0.

### v1.2.0 (2026-12-14)

Rollback point before 1.2.1. Includes the former v1.1.1 checks (no v1.1.1 tag). New API, fixes and behaviour changes: see [release/v1.2.0-notes.md](release/archive/radlib/v1.2.0-notes.md). Real-machine checks still open (#185, #50, #49, #51, #15) moved to v1.2.1.

### v1.1.0 (2026-12-13)

See [release/v1.1.0-notes.md](release/archive/radlib/v1.1.0-notes.md).

### v1.0.1, v1.0.0 and earlier

See the `release/` notes and the closed milestones.

## RadUI history

Entries below are the old radui-go changelog, unchanged except for fixed links and the radgo version in the 0.2.0 heading. Version numbers in the entries are the old radui-go numbers (see the version map).

### 0.2.0 (old v2.0.0, 2026-12-18)

Module path is now `git.radon.win/radon/radui-go/v2`. Requires `git.radon.win/radon/radlib-go/v2` v2.0.0. Locked API breaks: #97 (`Tree.Label` removed, use `RowLabel`), #119 (radlib-go/v2 types), #120 (`Grid.Grow` renamed `ColGrow`), #121 (`NewDialog` takes no buttons). Adds `widget.CommandPalette` (#118), `TabBar` drag reorder (#117) and `SpinBox` locale input (#123); includes everything in v1.2.0 and v1.3.0, the 2.0 bug hunts and the Dec 18 bug dive (#253-#266). Smoke kit passed on Windows 11 x86_64 and macOS arm64; Windows 11 arm64, Fedora KDE and Raspberry Pi 5 were not run before the tag (Josh's call), and fixes ship as 2.0.x. See [release/v2.0.0-notes.md](release/archive/radui/v2.0.0-notes.md).

### v1.3.0 (2026-12-16)

Requires radlib-go v1.3.0. Adds `CodeEditor.Find`, `ReplaceAll` and `a11y.TextLine.XStart`; CodeEditor big-file support (#115); bug hunt 3 fixes (#137-#170, #157 only partly fixed) and bug hunt 4 fixes (#168, #172-#178). Real-machine checks still open: #94, #61, #81, #109, #85. See [release/v1.3.0-notes.md](release/archive/radui/v1.3.0-notes.md).

### v1.2.0 (2026-12-14)

Rollback point before 1.2.1. Requires radlib-go v1.2.0. Includes the former v1.1.1 checks (no v1.1.1 tag). See [release/v1.2.0-notes.md](release/archive/radui/v1.2.0-notes.md). Real-machine checks still open (#94, #61, #81, #109, #85) moved to v1.2.1.

### v1.1.0 (2026-12-13)

See [release/v1.1.0-notes.md](release/archive/radui/v1.1.0-notes.md).

### v1.0.1, v1.0.0 and earlier

See the `release/` notes and the closed milestones.
