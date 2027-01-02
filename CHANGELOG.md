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
| 0.5 and later | none |

## Unreleased (1.6.0)

See the [release notes](release/v1.6.0-notes.md).

### RadLib

- text/vt (Experimental): lines of double width and height (DECDWL, DECDHL), with Options.LineSizes and Screen.LineSize (#832).
- text/vt (Experimental): Screen.SetBidi and Screen.Order give the order in which right-to-left text is drawn, and programs can set it (BDSM, SCP, mode 2501) (#834).
- text/vt: lines that a background job prints while the window is dragged stay when bash or zsh is at its prompt. Most were lost (#839).
- text/vt (Experimental): RowOrder.FromRight says that a row's paragraph goes from right to left.
- font/shape (Experimental): Joins says whether two letters are joined side by side, as Arabic ones are.
- media/hls (Experimental, breaking): live streams seek within what the server still lists (Reader.Window, Begin), and Interrupt ends a wait. The times of a live stream count from the oldest segment listed when it was opened.
- media/audio/dsp (Experimental): NewPCM16 gives a source as 16 bit samples, as net/airplay takes them.
- media (Experimental): CodecSpeex and CodecWavPack. media/matroska calls WavPack tracks "wavpack"; 1.5.0 said "A_WAVPACK4".
- media/matroska: MPEG-4 video from AVI files is written with the times of showing. The Writer holds a picture until it knows its time.
- encoding/yaml: a key of over 1000 characters in a flow mapping is written with "? ", so that it reads back.

### RadUI

- widget/terminal (Experimental): lines of double width and height are drawn large and sharp; Options.NoLineSizes turns that off. Options.Bidi draws right-to-left text in the order it is read in, with Arabic letters joined; pointer, selection, links, find and cursor follow. A selection by block takes what is drawn in it (#841).
- widget (Experimental): InnerWindow.NoClose reads what SetNoClose set.
- text: text stretched one way is as sharp as other text. A full repaint of a terminal takes about 20 percent less time.
- gfx/pdfcanvas: stretched text stays text in the PDF.

## 1.5.0 (2027-01-02)

### RadLib

- Stable now: image/svg (reading and drawing), image/jbig2 and sys/fileop, and about 30 single names that apps rely on, such as proc.CleanEnviron, atomicfile.RenameNoReplace and vt's sized text. Still marked in image/svg: the render tree, the element tree, FromHTML, Options.Load, Parent and ClassColors.
- net/mdns (Experimental, breaking): NewResponder takes *Options, and NewResponderWith is gone. Resolve takes *Options, nil for the defaults.
- net/ftp (Experimental, breaking): Conn.List is ListLines. net/webdav: Conditions.IfNoneMatch is MustNotExist. text/ansi: Cut is Rows.
- net/lsp (Experimental, breaking): CompletionItem.Kind and InsertTextFormat have types with constants, Diagnostic.CodeDesc is CodeDescription, and Document.CodeActions takes a CodeActionContext.
- net/netrc (breaking, was Experimental): Find also returns an error for a broken file, and Options.Path naming a missing file is an error.
- image/jxl (new, Experimental): reads JPEG XL: stills, animations, lossy, lossless, HDR, and packed JPEGs byte for byte. It passes all 40 official conformance files. image/meta reads its EXIF and XMP.
- video/theora (new, Experimental): decodes Theora, with the same samples as libtheora.
- video/mjpeg (new, Experimental): decodes Motion JPEG, interlaced and QuickTime's A and B kinds too, with the same samples as FFmpeg.
- video/decode, media/player: play Theora and Motion JPEG. The player opens Ogg files with Theora.
- media (Experimental): CodecMJPEG, CodecTeletext, CodecCEA608 and CodecCEA708. media/avi, media/mp4 and media/matroska name Motion JPEG in all its usual forms. media/mp4 names caption tracks "eia_608" and "eia_708", where it gave "c608" and "c708".
- media/mp4: tracks that an edit list starts late are no longer played early: Reader gives their packets, chapters and Seek the later times. Reader.Duration (Experimental) counts the delay.
- media/ogg: Seek in Theora lands on a key frame, no longer between two.
- media/wavpack (new, Experimental): decodes WavPack, lossless and hybrid, with its correction file, also from Matroska tracks.
- media (Experimental): Packet.Additional holds what Matroska stores beside a packet (BlockAdditional), such as WavPack's correction. The writer keeps it.
- media/speex (new, Experimental): decodes Speex, from .spx and FLV files.
- media/wav, media/aiff: decode G.722 and G.726 telephone recordings.
- media/wav: reads IMA, Microsoft and QuickTime ADPCM, also for the tracks of AIFF, CAF, MOV, AVI and Matroska files. media/mp4 reads Microsoft ADPCM in packets of one byte right.
- media/ogg reads and times Speex streams. Tracks lists them, where it left them out. media/player plays WavPack, Speex, ADPCM and G.711.
- media/dash (new, Experimental): plays MPEG-DASH streams, static and live, in MP4 and WebM, and changes the picture's size by the measured speed. It falls back to other servers, goes back in live streams, and plays on through a change of codec. Where the codec or its setup changes, ReadPacket returns a *media.FormatChange: a program with its own read loop opens a new decoder then. Reader.Interrupt ends a wait with media.ErrInterrupted.
- media/player (Experimental): captions stay after a seek back in a long film. A seek to where a file leaves pictures out shows the one before. media/avi: sound keeps its place to the sample after a seek. media/flv: mu-law is named "ulaw", as elsewhere, and plays.
- media/player/remote (Experimental): plays .mpd addresses, with WebVTT subtitles for films, see Options.DASH. Player.Window (Experimental) says how far back and forward Seek can go in a live stream.
- media/subtitle/ass (new, Experimental): draws ASS and SSA subtitles as their authors styled them, as libass does, with limits for hostile files. media/subtitle gives their events (Cue.ASS), and an event that only draws a shape is now a Cue with an empty Text. media/matroska and media/demux give the files inside a film, such as fonts (Attachments). media/player: SubtitleFonts and CuesAt. font/sfnt: Outline.Work.
- media/subtitle (Experimental): reads TTML. media.CodecTTML is its track in MP4.
- media/subtitle (Experimental): reads CEA-608 and CEA-708 closed captions and teletext subtitles, Arabic too. media/mpegts lists teletext subtitle pages as tracks, and media/player shows both.
- video/av1: plays files whose pictures are larger than the stream announces, as SVT-AV1 1.7 writes them.
- video/mpeg2: a packet with more than 4 pictures that together exceed 64 million pixels is refused.
- video/decode: on Linux, H.264, H.265, VP9 and AV1 are decoded through VA-API where Vulkan Video isn't there, as on Intel and older AMD graphics. With KeepOnCard the pictures stay on the card.
- media/hls: subtitles in more than 50,000 segments are refused before any is asked for.
- image/jpx: a JPEG 2000 file with too many tiles is refused before memory is taken for them.
- video/av1: decodes 1.5 to 2.1 times as fast on four cores. Push reads the symbols of several frames at once, so it may report damage some calls later than before.
- video/vp9: decodes 1.2 to 1.7 times as fast on four cores.
- video: without a graphics card, drawing a frame takes about a fifth of the processor time (AVX2, NEON), HDR a quarter or less, and as few cores as it needs (#736).
- net/dlna (new, Experimental): finds media servers and TVs in the home network, browses and searches a server, and plays on a TV.
- net/mdns: on Windows Browse and ResolveService work, through Windows' own mDNS service, which needs no firewall rule. The Responder and Resolve work there too, through sockets. On every system it sends on all network interfaces, not only on the one the system picks.
- net/mdns: ResolveService drops the addresses of a host that another one replaced.
- net/airplay: Browse finds speakers on Windows.
- media/tags: writing tags keeps MP4's saio and iloc offsets and Ogg Skeleton's offsets right when data moves.
- text/buffer: a string of 1 MB or more is used where it is, not copied. text/highlight: a Highlighter keeps the tokens of 4096 lines and makes the others again.
- intl: only the languages that a program uses are read. text/highlight: grammars are parsed when first used.
- sys/fswatch: Debounce reports a new file saved through a temporary name as Create, and keeps a swap of two files as Renames and Creates.
- sys/launcher: several Entries with one DesktopID share the Unity launcher's icon; closing one keeps what the others set.
- sys/launcher: on Windows the count and progress bar come back when a hidden window is shown again or Explorer restarts.
- sys/proc: on Windows an open Group keeps the head's process ID, so CTRL_BREAK can't reach another process.
- net/dlna: All goes on correctly behind an entry without a usable ID, and Page.Next says where the next page starts.
- text/vt, unicode/width (#830, Experimental): `Screen.SetAmbiguousWide` gives characters of East Asian Ambiguous width two cells, and `width.Ambiguous` says which they are.
- text/vt (#831): the VT420's rectangle operations (DECCRA, DECFRA, DECERA, DECSERA, DECCARA, DECRARA, DECSACE), and DA1 says 28 for them.
- media/tags: a short file that ends in an APEv2 tag is no longer also read as ID3v1.
- video/decode: on Linux, AV1 films with odd sizes, as SVT-AV1 writes them, and with film grain from libaom are decoded on the graphics card too.
- sys/fswatch: on Linux, two files exchanged in one step (mv --exchange) are both reported, and exchanged folders stay watched. A file renamed twice keeps its first name in From.

### RadUI

- Stable now: widget/tray and widget/terminal/keymap, and in window and widget: layer surfaces, SetOptionAsAlt, TitleButtons, GridView.SetSelected, List.SetSelected, Root.SetDialogOwner, Table.EditOnF2 and TitleBar.Buttons. Still marked in widget/tray: the badge, NotifyEvents, Status, the attention icon and OnScroll.
- widget (Experimental, breaking): CodeCursorLimit, new in 1.4, is MaxCodeCursors.
- widget/lspedit (Experimental, breaking): the callbacks of ServersOptions get the server's *lsp.ServerConfig in place of its command. These are Allow, Configure and OnStatus.
- widget/terminal (Experimental, breaking): Options.NoPictures replaces Options.Pictures and PictureMode. View.Send and View.Paste report whether the program will get the text.
- Apps start faster: the first picture comes 24 to 69 percent sooner than with 1.3.4, since fonts load while the window opens. Apps that show no currencies, units or zone names are about 2.3 MB smaller. A translated text of widget.Strings that holds a date, currency or unit pattern falls back to English.
- widget (Experimental): Checkbox.SetState and State show a partly checked box. Dropdown.Placeholder shows while nothing is chosen. Drawing shows what a function paints.
- widget (Experimental): Tabs.Side puts tabs at a side or at the bottom. DocTabs are document tabs with their pages, and TabBar.OnNew gives a + button. DateField takes a typed date. Card, upright sliders (Slider.Axis), ProgressBar.ShowPercent, Help under a form's field, and Desk with InnerWindow for windows inside a window.
- widget (Experimental): Centered. Root.TweenRepeat, Repeat and RepeatForever repeat and reverse an animation.
- widget: a Form's label stays beside the box of a ComboBox that shows a message. widget/emojipicker: with no colour emoji font the picker says so (Strings.NoFont).
- widget/icon (Experimental): 31 new icons, such as Cut, Paste, Save and Print.
- widget/videoview: without a graphics card a picture is drawn straight into the window.
- widget/videoview, widget/playerview: ASS subtitles are drawn with all their styling, in the fonts of the file. StyledSubtitler (Experimental) gives them to a View from a source of your own.
- widget/videoview: a film of 60 pictures a second no longer loses one in eight on X11.
- widget/playerview: a screen reader hears the player's name and the film's title, what a key changed (position, volume, mute, subtitles) and why a film can't play, and no longer the seek bar's time again and again. Keyboard focus that moves into faded controls brings them back.
- widget: lists, tables, trees, grids and CodeEditor draw only the rows and cells that scrolled into view. List.PaintRow is called only for rows in the part that is painted.
- widget: CodeEditor opens a file of 200 MB in 0.25 s, where it took 2.5 s, with half the memory. Dragging its scroll bar no longer waits for syntax colours.
- text: a label that is cut is laid out about three times as fast.
- a11y: Orca says a table's name and size and can get its cells and column names, says "expanded" when a tree row opens, and a slider's parts of one (3.1).
- widget: a screen reader hears "Maximized" or "Restored" when Enter is pressed on an inner window's frame (Strings.Maximized, Restored, Experimental). Shift+Alt+Up and Down add a cursor in CodeEditor too, since Narrator takes Ctrl+Alt with arrows.
- a11y: Narrator reads a slider's own text, such as a seek bar's time, not a percentage. Value.Quiet (Experimental) is for a value that changes by itself.
- widget/effectview, widget/videoview: a view with a Label is a picture to screen readers.
- gfx/gpu: draws the pictures of VA-API without a copy. No crash when the Vulkan driver refuses memory for a decoded picture.
- gfx/gpu: on macOS a graphics driver that stops answering no longer freezes a window when the driver runs in the app, and a card that gives up an effect in the middle of a frame is always noticed (#508).
- gfx/effect (Experimental): an effect that suddenly asks far too much no longer loses the graphics card; it stands still until it asks for less (#709). An effect with long loops is drawn by the processor until the card's speed is known. Loops that begin with "if (i >= n) break" are faster on the card, 18 percent on an Apple M5. After a lost card only the effect that caused it goes to the processor.
- gfx/effect: an effect gets its full size back if the graphics card was busy with something else when its speed was measured. After a lost card an effect that stands still no longer keeps the others on the processor.
- widget (Experimental): DocView and MarkdownView zoom their text with a pinch when Zoomable is set. Zoom and SetZoom read and set it.
- widget/print: on Windows a printer name over 31 characters is cut into DEVMODE instead of left out.
- docs/tour (new): a tour of RadUI, from a first window to a packaged app, with a tested program for each chapter in examples/tour.
- examples/gallery (new): a program that shows every widget with the code that makes it, with switches for theme, size and direction.
- widget: RichEditor writes lists with a blank quote between them as one list, as they read back.

## 1.4.1 (2027-01-02)

See the [release notes](release/v1.4.1-notes.md).

### RadLib

- video/av1, video/vp9, video/mpeg2, video/mpeg4: pictures that a damaged packet shows before its fault come out with the error. They piled up in memory. An AV1 or VP9 frame no longer ends while it is still being read.
- video/mpeg2: a packet with more than 4 pictures that together exceed 64 million pixels is refused.
- video/decode: H.264 and H.265 slices without data or with a quantizer out of range are refused before they reach the graphics driver.
- media/player, media/matroska: what is read ahead stays under 48 MB also for files with millions of empty packets.
- media/player: turning on or changing the sound track while a file was being read could leave the sound playing from the wrong place from then on.
- media/subtitle, media/hls: subtitles and HLS playlists made to fill the memory no longer do. Cues whose times run backwards are put in order at once.
- net/mdns: Browse asks at most once a second, whatever lifetimes the answers have.
- app/install: on Windows an install or uninstall no longer fails when a file or the install record is open for a moment.

### RadUI

- widget: the title that List and GridView keep at the top, GridView's selection frame and the mark of a drop no longer leave a copy among the rows while scrolling.

## 1.4.0 (2027-01-01)

See the [release notes](release/v1.4.0-notes.md).

### RadLib

- video/mpeg4 (new, Experimental): decodes MPEG-4 Part 2, the video of DivX and Xvid files. video/decode plays it on every system (#734).
- media (Experimental): CodecMPEG4 and CodecDVBSub. media/avi, media/matroska, media/mp4 and media/mpegts name MPEG-4 Part 2 tracks and give their headers, where media/matroska and media/mp4 gave the file's own names, such as "V_MPEG4/ISO/ASP" and "mp4v"; media/mpegts marks only real key pictures of it as Key (#734).
- media/subtitle: PictureDecoder reads DVB subtitles (ETSI EN 300 743). media/matroska maps S_DVBSUB. media/mpegts has one track per subtitle service, with its page IDs in CodecPrivate, and gives the packets without the PES header bytes and end marker (#728).
- net/airplay (new, Experimental): plays sound on AirPlay 2 speakers, one or several in step, with pause, jump, volume and reconnecting. The delay is 300 ms by default and can be set from 100 ms to 2 s. Checked by ear on one HomePod mini only (#708).
- sys/sound (Experimental): CaptureProgram takes the sound that one program plays, on Linux (PulseAudio, PipeWire) and macOS 14.2 or later away from the speakers, and as a copy on Windows (#723).
- video/decode (Windows): with KeepOnCard up to 32 frames stay on the card at once, twice as many as before (#735).
- video (Experimental): interlaced frames are drawn with their missing lines filled in, where they showed combs. Frame.Interlaced and TopFirst say what a frame is, Later draws its second picture, and Split parts the two fields (#726).
- video/decode: says which MPEG-2, MPEG-4 Part 2, H.264 and H.265 frames are interlaced. H.265 with one field in each picture plays in full height (#726).
- media/player: interlaced films show both pictures of a frame, so they move smoothly. Options.HalfRate shows one. Frames stay on the graphics card by default (#726, #721).
- media/player: AddLoaded adds subtitle files while a film plays, those with pictures too (#721).
- video/av1: warped motion is filtered in AVX2 and NEON, about 5 to 7 times as fast. A clip that uses it much decodes about a quarter faster (#734).
- video/decode: the last frames of a stream show also when a damaged frame is among them. They were lost without an error.
- video/decode: on macOS a VideoToolbox session that stalls (OSStatus -19092) no longer fails the rest of the video. The next key frame begins a new one.
- app/build (Experimental): Dir builds, vets, tests and generates a module below the project (#729). Run.Foreground and Builder.Foreground run a program with the terminal (#732). Builder.Install installs under a prefix with DestDir (#731). Builder.FlatpakManifest bundles a hand-written manifest (#733).
- app/build, app/pack (Experimental): AppImageFromDir makes an AppImage of a ready AppDir (#730), App.InstallTree writes the Linux install layout (#731), Flatpak has Base and BaseVersion (#733).
- app/build (Experimental): Program.OS ships a program for one system only. CodeSignOptions.Inherit signs programs that a sandboxed app starts (#587).
- app/build: a step that is given no App panics with a message that says so.
- app/update: Forge and NewForgeChecker are no longer Experimental.
- text/buffer (Experimental): PosUnits and OffsetUnits count columns in grapheme clusters with the unit Graphemes (#739). Buffer.SetClean and IsClean mark the saved text and follow undo and redo (#744).
- text/vt (#784): the first row of a two-line bash prompt no longer disappears after a resize when the next row starts with the same text. Broken in 1.3.4.
- sys/term/lineedit (Experimental): Options.LiveResize draws the prompt while the window is dragged, off by default. In Apple Terminal the prompt still waits for the end of the drag (#118).
- Damaged and hostile input, found by fuzzing: archive/sevenzip no longer panics on a damaged header, and font/shape bounds the text that several lookups of a font make longer one after the other. text/diff writes no carriage return into a hunk line, intl/po's WriteMO returns an error for a NUL in a translation, where it wrote a file that could not be read, sys/term/lineedit's history keeps a carriage return at the end of an entry, and net/download's SafeName gives the same name for a name it has already cut.
- text/vt/keys: a terminal's window size report is an Input.Reply (#118).
- text/fts: an example that puts an exact symbol name first, then pages (#758).

### RadUI

- widget (Experimental): CodeEditor has several cursors: Ctrl+D (Cmd+D) for the next match, Ctrl+Shift+L for all, Ctrl+Alt+Up and Down, Alt+click, Shift+Alt+drag for columns (#35).
- widget (Experimental): Table.ScrollSideways scrolls a table sideways, header included, when its columns are wider than it. ScrollToColumn shows a column (#742).
- widget (Experimental): TableOf sorts and filters its items and keeps the selection on them (#741).
- widget (Experimental): LatestTask keeps only the newest of a run of background requests (#743).
- widget (Experimental): CodeEditor, TextArea and RichEditor have MarkSaved, Modified and WatchModified, and DocumentController.SetEditor follows them (#744).
- widget: ImageCache loads the newest request first. New options (Experimental) bound the queue, set how many load at once, try again after temporary failures, rest failed sources and keep downloads on disk (#711).
- examples/player: the graphics card draws the video, where the processor converted and scaled each picture (#736). widget/playerview, widget/videoview: the docs say what a window without a gpu renderer costs.
- widget: typing over a selection in a CodeEditor is one undo step. The first undo left the first letter.
- widget: a finger drags the scroll bar thumb of a Tree, TreeTable or ListOf.
- a11y: on macOS VoiceOver says the prompt's row of a terminal that the focus comes to and then stops, also between two terminals of one window and after a palette closes (#700).
- gfx/gpu: in Apple's App Sandbox the graphics driver runs in a helper too, if the app ships the program radui/gfx/gpu/gpuhelper (new, Experimental). On macOS the helper is reached without a registered name (#587).
- gfx/gpu: with Direct3D 12 (`RADUI_GPU=d3d12`), large frames give their memory back when the app comes to rest (#659).
- examples/miniedit (#740): a small text editor made of ready-made parts. examples/tables: sorting, filtering and sideways scrolling.
- gfx/effect (Experimental): the graphics card draws effects in windows with a gpu renderer (Vulkan, Direct3D 11, Metal), and the processor draws them elsewhere. Effect.Release gives their memory back (#709).
- gfx/effect: an effect that is too much for the processor stands still and tries again. It could stop the app for a minute.
- widget/effectview (new, Experimental): View shows an effect at the display's pace, rests while it can't be seen and respects reduced motion (#709).
- widget: Root.Now (Experimental) gives the time that After and Animate count from, in tests too (#709).
- examples/visualizer: draws music, also with your own GLSL file (#709).

### Project

- A cookbook from tasks to packages and examples, checked by tests, and pages on app conventions, on what belongs in radgo and on API consistency (#738, #780, #781, #786, #790, #793).
- Cookbook rows and examples for AirPlay, capture, effects, interlaced video, several cursors, sortable tables, the saved mark, LiveResize and the sandbox helper.
- A generated API index (llms.txt, docs/api) with a search: `go run ./internal/apiindex -q "play sound"` (#785, #788).
- apicompat checks type parameters of generic aliases, embedded field names through aliases, and linux/arm64 (#789). Every Go file is checked for outside imports and production cgo, and tests also run without cgo (#783). CI builds and vets one list of targets, now with linux/arm; SUPPORT.md has each platform's limits (#792).
- Consumer apps in testdata and scripts/downstream.sh check apps and real consumer repositories against the candidate (#787). Benchmarks compare base and head in the same job, with allocations as the strict gate (#791).
- Offline test fixtures and preflight checks are documented (#757).

## 1.3.4 (2027-01-01)

See the [release notes](release/v1.3.4-notes.md).

- text/vt (#784): dragging a window no longer leaves copies of the prompt or blank rows when redraws of zsh or bash, bash 5.3 included, for several sizes overlap. The output of jobs stays.
- text/vt (#784): a shell that draws for another width no longer goes up over the output above its prompt.
- text/vt (#784): zsh clearing the rows that a wider window leaves over no longer counts as output.
- text/vt (#784): bash 5.3 clears the screen when its line is taller than the window. Cut copies of the line no longer stay after that, and output is no longer cleared away with them.

## 1.3.3 (2026-12-30)

See the [release notes](release/v1.3.3-notes.md).

- RadLib fixes AV1 color corruption on NVIDIA (#800) and incorrect 10-bit VP9 frames on AMD RADV (#801).
- RadLib checks VP9 MP4 dimensions and profile before choosing a Vulkan decoder (#706).
- RadUI uploads frames decoded on a different GPU while preserving direct sharing on the drawing GPU (#707).

## 1.3.2 (2026-12-30)

See the [release notes](release/v1.3.2-notes.md).

### RadLib

- text/vt (#784) preserves a saved cursor column beyond trailing text when the terminal shrinks and grows again between writes.
- text/buffer (#816) clamps extreme byte columns before adding the line start to prevent negative offsets.
- video/internal/vkvideo (#823) reports which planes differ in hardware tests and checks P010 padding separately.

## 1.3.1 (2026-12-30)

See the [release notes](release/v1.3.1-notes.md).

### RadLib

- text/vt (#784) keeps wrapped and multiline shell input intact across repeated resizes, handles late prompt redraws, and restores saved cursor positions at the right edge.
- text/vt moves alternate-screen images and tracked positions with their rows when the screen shrinks.
- text/vt (#791) allocates a smaller first block for short scrollback histories.
- image/qr (#745) rejects oversized input before segmentation.
- storage/kv/table (#754) leaves decoding the next page to the next request.
- text/fts (#756, #764, #765) bounds ranking memory for small windows, respects Unicode word boundaries in queries and keeps the last selected highlight.
- doc/xlsx (#769) combines paired UTF-16 escapes.
- media (#772–774) fixes WAV timing, large time bases and adjacent WebVTT cues.
- video (#768, #775, #795, #799) checks plane sizes on 32-bit systems, skips failed draws, isolates simulated decoding on Lavapipe and supports small H.264 pictures on NVIDIA.

### RadUI

- widget (#755) pauses pending SearchField callbacks while detached.
- widget/print (#737) isolates the cancellation test from desktop settings.

## 1.3.0 (2026-12-28)

Release notes: [release/v1.3.0-notes.md](release/v1.3.0-notes.md).

### RadLib

#### Added

- sys/nowplaying (Experimental): `Options.ArtHeader` is sent with a cover that the Session downloads on macOS, so that servers that refuse Go's User-Agent give it (#710).
- sys/dbusapp (new, Experimental): the desktop starts a program, opens files with it and runs its actions over D-Bus, with the activation token that a window needs to come to the front on Wayland (#691).
- image/svg (Experimental): `Options.ClassColors` draws KDE's one-colour icons in the text colour (#692).
- app/update (Experimental): `Updater.Elevate` and `Updater.ServeHelper` update a program that only an administrator can replace, such as one in Program Files or /opt, with the system's own prompt (#77). The manifest needs `file_size` and `file_sha256` for that.
- sys/elevate (Experimental): `CheckPath` tells beforehand whether a program may be started with administrator rights (#77).
- video/av1 (Experimental): `Decoder.Push` and `Drain` decode for playback. They don't wait for the frame, give 8-bit samples as bytes (`Frame.Planes`, `Strides`, `Tag`), and `Frame.Release` gives the memory back. `Decoder.Threads` limits the goroutines (#705).
- font/outlinetext: Recognizer.Advance, Recognizer.Outlines and Outline, ArialAdvance, Bundled and Run.Width; bundled DejaVu Sans Condensed faces, by which an importing program grows by about 190 KB (#627).
- image/jpx (Experimental): New package, a JPEG 2000 (ITU-T T.800) decoder for JP2 files and bare codestreams: part 1 at up to 16 bits, with palettes, opacity, gray, RGB, sYCC and CMYK, and limits for pixels, memory and time (#620).
- doc/pdf: Reader.DecodeImage decodes JPXDecode images, with the PDF's colour space or their own, SMaskInData, soft and stencil masks and colour keys (#620).
- video/vp9 (Experimental): New package, a VP9 decoder in Go for all profiles, bit for bit that of libvpx, 1080p at 180 to 275 frames a second on four cores (#713).
- media/aiff (Experimental): New package for AIFF and AIFF-C files (#716).
- media/caf (Experimental): New package for Apple's Core Audio Format container (#716).
- media/mp3: Plays MPEG audio Layers I and II, as .mp1 and .mp2 files and as tracks (#716).
- media/wav: NewTrackReader (Experimental) plays uncompressed, A-law and mu-law tracks of MOV, MP4, Matroska and CAF; media.PCMFormat.Signed (Experimental) (#716).
- video/vp8 (Experimental): New package, a VP8 decoder in Go, bit for bit that of libvpx, for older WebM files and video calls (#713).
- app/build, app/install (Experimental): WindowsInstallerOptions.AllUsers makes a setup program that installs in Program Files for everybody, with administrator rights, and updates, repairs and uninstalls; install.InstallAllUsers, UninstallAllUsers, FindAllUsers and ErrNotElevated, setup.MainAllUsers and MainAllUsersUninstall (#76).
- sys/assoc, sys/elevate, sys/win32 (Experimental): assoc.RegisterAllUsers, UnregisterAllUsers and CheckAllUsers; elevate.CheckFolder; win32.FOLDERID_ProgramFiles, FOLDERID_CommonPrograms and FOLDERID_ProgramData (#76).
- media/audio/dsp (Experimental): Equalizer, a graphic or parametric equalizer that can change while playing (#712).
- media/audio/dsp (Experimental): Tap, Spectrum and Levels for level meters and visualizers that match what is heard (#712).
- media/alac (Experimental): New package, an Apple Lossless decoder: 16 to 32 bits, 1 to 8 channels, exact seeks. media.CodecALAC, and Track.ExactEnd (Experimental), which says that Duration is exact to the sample (#717).
- media/mp4, media/matroska, media/caf: Apple Lossless tracks, which mp4 also writes; mp4 reads files with their index in front from a plain io.Reader (#717).
- media/subtitle (Experimental): SRT, WebVTT and ASS/SSA subtitles, from files and from tracks of video files, as timed cues (#720).
- media: Chapter, Track.Forced and the codec names CodecAC3, CodecEAC3 and CodecASS (Experimental, #720).
- media/mp4, media/matroska: Chapters gives a file's chapters; media/mp4 also has the movie's Title (Experimental, #720).
- media/mpegts (Experimental): MPEG transport streams (.ts, .m2ts and the segments of HTTP live streams), with seeking (#720).
- media/aac (Experimental): AAC sound: AAC-LC, HE-AAC and HE-AAC v2, mono to 7.1, from .m4a, .mp4, .caf and .aac files and from the tracks of videos, with exact seeks (#718).
- media/player (Experimental): plays video and sound files in a few lines: it decodes ahead, plays the sound and gives the picture that belongs to the moment, with exact and fast seeking, single steps, speed, volume and choice of tracks (#721). It opens what media/demux does and sound files, gives the subtitles of a file or of a script beside it (Cues, AddSubtitles) and its title and chapters.
- media/player/remote (Experimental): plays a file or an HTTP Live Streaming stream from a web address (#721).
- media/player: Options.ReadAhead and Buffered for slow sources, Options.Closer, and seeks forward that stay within what was read take no new reading (#721).
- media/avi: new (Experimental), reads AVI files, those over 2 GB included, and seeks in them with or without an index.
- media/demux: new (Experimental), opens MP4, Matroska, WebM, Ogg, MPEG transport streams and AVI by what is in the file, and gives title, chapters and duration.
- media: CodecMPEG1 and CodecMPEG2, used by the MP4, Matroska, transport stream and AVI readers. MP4 files called such a track "mp4v" before, Matroska files "V_MPEG1" or "V_MPEG2".
- net/download: ReaderOptions.ReadAhead (Experimental) fetches ahead while reads go forward, so that a player reading a web address doesn't wait at every block.
- video: new (Experimental), video frames with their colours, drawn without a graphics card, HDR included (#706).
- video/decode: new (Experimental), decodes video with the system's decoder: H.264, H.265, VP9 and AV1 with VideoToolbox on macOS, Media Foundation and Direct3D 11 on Windows (H.265, VP9 and AV1 need the video extensions from the Microsoft Store) and Vulkan Video on Linux (Vulkan 1.3). Without one, VP9, VP8 and AV1 are decoded by video/vp9, vp8 and av1 (#706).
- video/decode: on Linux, H.264 without a decoder in the graphics card plays through the OpenH264 library that the user has installed, if the app allows it (Components, Options.Allow). An app has to show Cisco's credit, a switch and the licence's text (#713).
- media/hls: new (Experimental), plays HTTP Live Streaming: transport stream, fragmented MP4 and sound-only segments, the variant and the language an app picks, WebVTT subtitles, live streams, seeking, AES-128. Streams with DRM are refused.
- video/mpeg2: new (Experimental), decodes MPEG-2 and MPEG-1 video, as on DVDs, in television recordings and older files, interlaced too. With AVX2 or NEON about 620 frames a second of 1920x1080 interlaced on four 2.1 GHz cores (#725).
- video/decode: plays MPEG-2 and MPEG-1 (DVDs, television recordings, older files) on every system (#725).
- media/subtitle: the picture subtitles of Blu-ray discs (PGS) and DVDs (VobSub), from tracks, .sup files and .idx/.sub pairs: PictureDecoder, Screen, Picture, SUPReader, VobSub (Experimental) (#720).
- media/player: SetNext plays one file after another without a gap in the sound, for albums (Experimental) (#721).
- media/player: the picture follows the times that the file gives its sound, so that long recordings, whose clocks differ, stay together; gaps in the sound that a decoder leaves out are silent (#721).
- media/player: after the sound device was gone, a video has its sound back once there is a device; a file with sound only becomes Failed and goes on with Play (#721).
- media/subtitle: Find lists the subtitle files that lie beside a video, with the language their names say, and Sidecar.Load reads them (Experimental) (#720).
- media/ac3 (new, Experimental): decodes AC-3 (Dolby Digital) and E-AC-3 (Dolby Digital Plus), mono to 7.1, from .ac3, .eac3, .mp4 and .mov files and from tracks of MP4, Matroska, AVI and transport streams; media/player plays them (#724).
- media/player, widget/videoview: show the picture subtitles of Blu-ray discs and DVDs (Player.Pictures, PictureSubtitler) (#721, #720).
- gfx: FromImage takes an *image.NRGBA at least three times as fast.
- media/mpegps (new, Experimental): reads MPEG program streams, the .mpg and .vob files of DVDs and Video CDs: MPEG-1 and MPEG-2 video, MPEG, AC-3, DTS and PCM sound, subtitle pictures, seeking; encrypted discs are refused. media/demux opens them.
- media/mp4: reads the delay and the padding that iTunes writes for AAC, so that albums play without gaps (#718).
- media, media/matroska: Packet.Padding, how much of the end of a packet is to be left out (Experimental).
- media/aac: the build tag radgo_no_heaac builds a program without the code of HE-AAC; such files then play by their AAC-LC core (#718).
- media/flv (new, Experimental): reads FLV files, those of Flash and with the newer codecs of enhanced RTMP: H.264, H.265, AV1, VP9, VP8, AAC, MP3, AC-3, E-AC-3, Opus, FLAC and PCM, and seeking. Flash's older codecs are listed, not decoded. media/demux opens them.
- media: CodecDTS names DTS sound in MP4, Matroska, AVI and transport stream files; there is no decoder for it (Experimental).
- video, video/decode: with decode.Options.KeepOnCard, frames of the system's decoder stay on the graphics card and radui draws them without a copy; Frame.Load brings their samples when something else needs them, Frame.OnLoad is for who makes such frames (Experimental) (#707).
- video/decode: Options.MaxPixels limits the size of pictures, 8192 x 8192 if it's zero, and ErrTooLarge says so, since a few bytes can ask for the largest picture there is (Experimental) (#706).

#### Changed

- text/vt: `ImageView.Col` is the column of a picture in the view asked for, and `Screen.Images` gives a placement the same pointer in every call, so a front end can keep what it scaled by it (#697).
- app/update: when a swap on Windows fails and cannot be undone, the error says where the old program is now.
- video/av1: decodes 14 to 26 times as fast: on all cores, several frames at once, with AVX2 and NEON code. 1080p runs at 44 to 114 frames a second on four 2.1 GHz cores (3 to 4 before). The build tag `purego` leaves the vector code out (#705).
- video/av1: the deblocking filter uses AVX2 and NEON, which saves 5 to 7 percent of the processor time.
- font/outlinetext: Lettering in a typeface unlike the templates is now mostly left as drawn, and words with a lost sign are left out (#627).
- font/outlinetext: Better reading of dots and accents, underscores, percent signs, narrow and wide lettering, short lines, cut letters and decimal points (#627).
- media/mp3, media/flac, media/vorbis, media/opus: Faster with the same output: MP3 1.5 to 1.6 times, FLAC 1.3 to 1.6 times, Vorbis up to 1.3 times, Opus 1.1 to 1.3 times (#715).
- media/mp4: Uncompressed tracks have the codec "pcm" with Track.PCM set, no longer the file's own names "sowt", "twos" and so on, and their packets hold up to 1,024 frames, so long ones open and read far faster (#716).
- image/gfx: DrawImage on a Surface is much faster, with the same pixels: an opaque 1080p copy takes 0.2 ms instead of 6.7, a 1080p to 4K draw 7 ms instead of 217 on four cores (#714).
- media/audio/dsp: Resampler is about 6 times as fast (#712).
- media/mp4: Track.Default says what the file says, where it was always true; track titles, language tags such as "pt-BR" and the languages of QuickTime files are read; chapter tracks are data tracks, no longer subtitles; TTML tracks are no longer called "text" (#720).
- media/matroska: ASS, AC-3 and E-AC-3 tracks have the codec names "ass", "ac3" and "eac3", where they had Matroska's own IDs; the forced flag is read and written (#720).
- net/download: a Reader's request that gets no byte for a minute is given up and tried again; before, it waited for ever. ReaderOptions.IdleTimeout (Experimental) sets the time.
- media/matroska, media/mp4: PGS and VobSub tracks have the codecs "pgs" and "vobsub"; Matroska gave their IDs in the file, MP4 gave them as data tracks (#720).
- media/mpegts: MPEG-1 and MPEG-2 pictures that are split over PES packets come as one packet; the track has the display size and the frame rate.

#### Fixed

- video/av1: intra-only frames that take their probabilities from an earlier frame used the default ones for the luma mode (#705).
- font/outlinetext: Repeated polygon tags were mixed up, and a panic in a worker did not reach the caller; input with too many polygon pairs gives ErrTooLarge (#627).
- media/matroska: The writer refuses signed 8-bit PCM, which Matroska does not have (#716).
- sys/assoc: IsDefault on Windows sees a scheme that is registered for all users (#76).
- media/mp4: Track.Duration of sound with an edit list is exact, not rounded to the time base of the file (#717).
- media/matroska: copying a timed text track from MP4 or QuickTime writes plain text, without the length and styles around it.
- media/mp4: fragmented files give their tracks' durations.
- sys/dbusapp: the program's name is free when Close returns, so that another copy can start at once.
- media/matroska: sound packets are Key even when the file doesn't mark them, as GStreamer's files don't.
- media/mp3: NewTrackReader takes the tracks "mp2" and "mp1" of transport streams.
- media/mp3, media/opus, media/vorbis: a track in a container ends where the container says, to the sample. media/matroska, media/mp4: the length of packets and the sample rate of HE-AAC.
- media/mp4: reading from a stream, a sample no longer takes the memory it claims before its bytes are there.
- media/flac: FLAC in Matroska and MP4 with missing packets keeps its times: silence takes the place of what is missing.
- media/wav: silence for gaps in a track has a limit, so that a small file can't play for days; Length works for sound over 4.6 hours.
- video/av1: a limit on how many frames one packet can show, as 326 bytes could ask for over a gigabyte of memory: frames that are shown again count against MaxPixels. A sequence header inside a frame is an error.

### RadUI

#### Added

- window (Experimental): `Options.Corners` and `Window.SetCorners` make a window's corners square or round, where the system can (#701).
- widget (Experimental): `TitleBar.SetWindowButtons` and `WindowButtons` give the title bar the app's own window buttons, or its own three in another order (#704).
- gfx/effect (Experimental): New package: moving pictures from small programs in the language of WebGL and Shadertoy (a part of GLSL ES 3.00), for music visualizers and animated backgrounds. Layers can read their own last picture; uniforms, rows of data such as a spectrum, and pictures come from the app. The processor draws them for now, in fewer pixels when a frame would take too long (#709).
- window: App.TitleButtons and TitleButtonsEvent say which buttons the desktop's title bars have, and where (Experimental, #722).
- widget: TitleBar.ButtonSide and TitleBar.Buttons choose the side and the buttons of a title bar in one line each (Experimental, #722).
- widget/videoview (Experimental): View, a widget that shows a player's video, or pictures of the app's own, at the pace of the display, and keeps the screen on meanwhile; subtitles show over it (#721).
- widget/playerview (Experimental): PlayerView, a whole video player: the picture with a seek bar, play, volume, subtitles, speed, sound track, chapters and full screen over it, which fade away while it plays; examples/player is a program made of it (#721).
- widget: SeekBar.SetMarks shows where chapters begin (Experimental), and Strings has the words of a video player's controls, in all built-in languages (#721).
- widget/icon: FullScreen, LeaveFullScreen and Subtitles (#721).
- gfx/gpu: video frames are drawn by the graphics card, the conversion of their colours included, with Vulkan, Direct3D 11 and Metal (#707).

#### Changed

- window: a window whose title bar the app draws, or that has none, gets round corners where the desktop's own windows have them: on Windows 11, and on Wayland under GNOME and under KDE Plasma with Breeze (#701). `Options.Corners` keeps them square.
- widget: `TitleBar` keeps its window buttons at the end of the bar without a Spacer too (#701).
- widget: TitleBar's window buttons follow the desktop's setting on KDE and GNOME. GNOME, left as it comes, has a close button only (#722).

#### Fixed

- widget/terminal: after very fast size jumps the prompt no longer reads "<" for up to two seconds, in a window with no room for it or when bash misses a new size (#160).
- a11y: Narrator no longer says "link" a second time when scan mode comes up to a link on Windows (#316).
- a11y: VoiceOver says the row with the cursor when it comes back to a terminal from another program, and no longer reads all of the terminal from the top (PR 699).
- a11y: VoiceOver says all that is erased from a command line after the Tab key completed a name (PR 698).

## 1.2.0 (2026-12-26)

Release notes: [release/v1.2.0-notes.md](release/v1.2.0-notes.md).

### RadLib

#### Added

- auth/homekit (new, Experimental, #675): pairs with HomeKit accessories and AirPlay 2 receivers, with a PIN or without one (AirPlay's transient pairing), checks a stored pairing, and encrypts the connection after it. In pure Go, over any transport.
- app/update (Experimental, #668): `Forge.Check`'s errors match `ErrUnavailable` when the server is the trouble and `ErrNoRelease` when there is no release.
- text/vt, widget/terminal (#610): pictures that a program places relative to another picture (kitty graphics `P=`, `Q=`, `H=`, `V=`), also to one shown through Unicode placeholders. They were refused with ENOTSUP. For a front end of its own: `Placement.Col` can be negative for these.
- crypto/ocsp (Experimental, #5): `Response.CheckFresh` and `ErrStale` tell whether a response is current, with an allowance for clocks that are off.
- cad/dwg (Experimental, #621): `Options.Mend` writes what cad/dxf would write of a drawing, leaving out or mending what a DWG file can't hold; `Options.TextHeight` goes with it. In cad/dwg and cad/dxf `Skipped` in the write options says how many entities were left out, by type.
- image/vectorize (Experimental): `StrokeWidth` measures the stroke width of a picture as `Trace` does, also where `Trace` gives up (#626).
- doc/docx, doc/xlsx, doc/odf (Experimental, #634): `Options.MaxTotalSize` limits what all the parts of a file may decompress to together. Off by default.
- image/docscan (Experimental, #625): `FindBrightPage` runs only the first step of `FindPage`, the bright region, for callers with finders of their own for the rest.

#### Changed

- cad/cleanup (#622): `MergeCollinear` allocates 330 bytes a piece instead of 5,100 and is four times as fast; `Join` 500 instead of 830.

#### Fixed

- text/vt: the last line of a command's output was lost if it had no line break at its end (`printf hello`) and the prompt of zsh or fish came while the window was dragged wider (#687).
- text/vt: on Windows, output printed right after a new size is no longer lost in windows of one or two rows, and fewer lines are there twice (#693).
- text/vt: bash no longer leaves old copies of its typed line above the prompt after a window was dragged to fewer rows than the line has, also with bash 5.3 (#667).

### RadUI

#### Added

- widget (Experimental, #690): `Root.ShowMenu` opens a popup menu whose items can change while it is open.
- widget: GridView.SetSelected selects several tiles, as List.SetSelected does for rows (#679). Experimental.
- widget: Table.EditOnF2: Enter and a double click open the row, and only F2 edits the cell, as in a file manager (#681). Experimental.
- widget: Root.SetDialogOwner names the window that the dialogs of a Root without a window belong to (#682). Experimental.
- widget/tray: Options.WaitForHost and OnReady wait for the panel after login without holding up the app (#683). Experimental.

#### Fixed

- window (Wayland, #676): on KDE Plasma 5.27 at a fractional scale, a partial redraw that reaches the right or bottom edge no longer leaves the old content on the screen.
- a11y (Windows, #436): Narrator said the name of a picture at the end of a line twice.
- gfx/gpu (Windows): an app that comes to rest after a frame with very many shapes gives those buffers, up to a few MB, back after 10 to 20 seconds, too.
- widget (#686): a list, grid or tab bar moved to another window while a drop waited for its data showed the drop's place there.
- widget (#686): a `Tree` could select another node with the same label when a move put one in a closed folder and opened a different one.
- window (Wayland, #577): on GNOME, a click outside the app no longer ends it when a popup without `Grab`, such as a field's suggestions, is open over a menu or popover.
- widget: List, GridView, Table and Tree leave keys pressed with Alt to the app's shortcuts. On macOS, Option+Up and Option+Down go to the first and the last item (#680).
- widget: Run and RunApp draw Roots without a window last, so a dialog of theirs asked for at the start no longer opens behind a window made at the start (#682).
- gfx/gpu: on Linux, a graphics card that can't be found for a while after it failed is used again once it is back. Before, the app drew with the CPU until it was restarted (#508).
- a11y: on macOS, VoiceOver no longer says "selection replaced space" as a terminal's shell starts, and says the window's name before the prompt (PR 685).
- a11y: on Windows, Narrator no longer goes silent about a terminal's output, and about what an app announces, after another program had the keyboard (#544).
- a11y: on Windows, Narrator says a new Description of the field or button that has the focus, such as a palette's first match; a text field's once the typing pauses (#657).
- a11y: on macOS and Windows, a terminal's row that only got another one below it is not said again, as the "~" above the command row when you type ":" in vim (PR 695).
- gfx/gpu: on Linux with NVIDIA's driver, the graphics helper no longer grows without end (about 7 MB an hour at 60 frames a second). After 50 MB a new helper takes over at a moment when no window draws (#650).

## 1.1.1 (2026-12-26)

Release notes: [release/v1.1.1-notes.md](release/v1.1.1-notes.md).

Fixes only: no name of the API is new, changed or gone.

### RadLib

#### Fixed

- text/vt (Windows, #671): a line no longer shows twice when a program prints while the window is resized.
- text/vt, widget/terminal (Windows, #670): lines no longer show twice after the window changed its size while a full-screen program ran.

## 1.1.0 (2026-12-26)

Release notes: [release/v1.1.0-notes.md](release/v1.1.0-notes.md).

### RadLib

#### Fixed

- text/vt (#664): dragging a window quickly by its corner no longer leaves half prompts and blank rows above a zsh prompt. In a window too low for the whole prompt this needs a prompt marked with OSC 133, and a row can still stay.
- text/vt (#646): bash no longer erases the last line of a command's output when a very small window changes its size several times quickly and the prompt is marked with `redraw=0`.
- image/vectorize (#660): in a drawing of wider strokes, `Trace` draws thin strokes that are 1 px wide only in places, such as the letters and small symbols of a scan, whole instead of in pieces. A sheet with many curved specks can give more stray shapes.
- app/pack (#672): an AppImage's desktop entry has `X-AppImage-Version`, so Gear Lever and similar tools show its version.
- image/jbig2 (#669): the picture of data that is cut short no longer ends in noise. The missing rows stay white, and the letters before the end of a text region and the rows of a region of unknown length are kept. The error is the same as before.

### RadUI

#### Added

- window (Experimental, #661): `Options.Layer` opens a layer surface on Wayland compositors with zwlr_layer_shell_v1, for launchers, panels and other parts of the desktop. `NewWindow` returns `ErrNoLayerShell` where there is none, such as on GNOME, X11, Windows and macOS.
- platform/wayland/staging (Experimental, #661): bindings for wlr-layer-shell-unstable-v1, version 4.

#### Fixed

- window (Wayland, #673): a menu on a layer surface (`Options.Layer`) stays open when its submenu opens. The whole menu closed.
- gfx/gpu (#658): an app that stops drawing after frames with large pictures gives the memory for sending them to the graphics card back after 10 to 20 seconds. It kept it until 100 more frames were drawn.
- a11y (Windows, #613): for a letter of a password typed in a terminal that shows stars, Narrator is told the star too. It still says the letter first.
- a11y (macOS, #653): VoiceOver says the `Description` of a row in a list, tree or table with its name, such as a command's keys or a setting's value. It says a new `Description` of the node with the focus: a row's at once, a text field's when the typing pauses.
- a11y (Windows, #657): Narrator reads the `Description` of a row in a list, tree or table, and a new one of the row with the focus. The row's UI Automation Name includes it.
- a11y (Linux, #651): Orca reads a field that gets the focus and changes its text in the same update, such as a palette's search field when typing goes back to it from the list. It said nothing.
- a11y (Linux, #652): Orca says how many items a long list has, not how many are near the view. Such a list has the AT-SPI role list, not list box; a multi-select one is as before.
- widget (#654): a dialog taller than its window again makes a `ScrollView` or other scrolling child with `Shrink` lower, as it does one with `Grow`, instead of scrolling its whole body. It had changed in 0.5.2.
- window (Windows, #656): no `PointerMove` comes for a mouse that has not moved, so a menu keeps the highlight that the arrow keys set while Narrator or another program draws over it.

## 1.0.0 (2026-12-26)

Release notes: [release/v1.0.0-notes.md](release/v1.0.0-notes.md).

What is marked Stable changes only in compatible ways from here on ([API.md](API.md#compatibility-and-deprecation)). "Breaking" and "behaviour" below are against 0.7.

### RadLib

#### Changed

- image/svg (Experimental, breaking): elements are edited with `SetAttrib`, `AppendChild`, `Remove` and others; `Children` and `Content` are iterators and `Attr` is gone. With `Options.Parent` an SVG inside a web page inherits from the page. `Render` no longer uses the canvas's opacity and blend mode, and documents over 256 MB give `ErrTooLarge`.
- image/gfx (#522, breaking): drawing on a `Surface`, `Set` and `CopyFrom` end the promise of `Freeze` by themselves; only writes to `Pix` stay with the caller. `Surface.Frozen` is gone, only the renderer needed it.
- image/svg (Experimental, behaviour): with `Options.Parent`, rules such as `a:link svg` match, values the page's cascade computes are taken over, `color-scheme` and `light-dark()` count, and thousands of custom properties no longer take seconds. An SVG without size and viewBox is 300 by 150, not 100 by 100.
- web/css/property (behaviour): `stroke-width`, `stroke-dashoffset` and `stroke-dasharray` take bare numbers; negative widths and dashes are invalid.
- image/svg stays Experimental for 1.0: its API was rebuilt after 0.7 and no app uses it yet. The docs of `Options.Load` warn that the document chooses the address, and `Options.MaxNodes` says that what is past the limit is left out without an error.
- image/exif (behaviour): `Orient` keeps an `*image.Gray` and `*image.Gray16` as they are, where it returned an `*image.NRGBA` (#623).
- doc/pdf (behaviour): ASCII85 data and the rows of a PNG predictor count against `MaxStreamSize` and give `ErrTooLarge`. A file of 17 KB could take more than 7 GB, and on 32-bit systems it made `ReadStreamInfo` panic.
- image/gfx: `Surface.Freeze` is Stable (#522).
- auth/oauth2 (breaking): a token, device, revocation or introspection endpoint over plain http on another host is refused with `ErrInsecureAuth` before anything is sent, unless `Config.AllowInsecureAuth` is set. Loopback hosts stay allowed.
- auth/oauth2 (behaviour): `Config.RequireIssuer` and `LoopbackOptions.RequireIssuer` refuse a redirect without `iss` (RFC 9207). `ServerMetadata.Config` sets it when the server's metadata promises one.
- auth/oidc (breaking): `Provider.UserInfo` refuses an endpoint over plain http on another host with `oauth2.ErrInsecureAuth` before anything is sent, unless the new `Provider.AllowInsecureAuth` is set, which `OAuth2Config` copies to the `Config`. Loopback hosts stay allowed.
- auth/oidc, auth/oauth2 (behaviour): `UserInfo`, `Discover`, `RemoteKeySet` and `oauth2.FetchMetadata` refuse a redirect from https to plain http, where someone on the way could take the token or supply keys of their own.
- net/ftp (breaking): `Dial` with a `User` or an `Options.Account` over plain FTP to another machine, or through `Options.Dial`, fails with `ErrInsecureAuth` unless `Options.AllowInsecureAuth` is set. Anonymous logins without an `Account` and loopback addresses stay as they were.
- net/ftp (behaviour): after a call that made the `Conn` unusable, later calls match `ErrClosed`, and no longer the earlier call's `context.Canceled`. A deadline that ends a call always matches `context.DeadlineExceeded`; at times it was a plain network timeout.
- storage/kv/table (Experimental, behaviour): `New` returns `ErrNewerSchema` for a layout or a kind of index that it does not know, and for a unique index that the schema does not declare as unique, which it dropped before; also on a read-only DB, which gave `kv.ErrReadOnly`.
- storage/kv/table (Experimental, behaviour): a `Query.After` from another index, or from before the index was built again, gives the new `ErrAfter`; it gave page 1 or nothing. An empty `After` is the first page.
- sys/serial (breaking): on Linux and macOS `Read` at a lost port returns an error that matches both `ErrPortLost` and `io.EOF`, where it was `io.EOF` itself. `io.ReadAll` and `io.Copy` now report the lost port.
- sys/pty (but for `Pty.File`), text/vt (but for the names marked Experimental) and text/vt/keys are Stable; `NoCtty`'s documentation says what macOS drops when a program exits.
- sys/winname (Experimental, breaking): `MaxPath` is no longer exported.
- sys/appctl (Experimental, breaking): `AskQuit` and `BringToFront` take a `proc.Process` instead of a PID.
- sys/mpris is Stable (breaking against 0.7): `OnVolume`, `OnShuffle` and `OnLoop` return an error that refuses the change, `OnSetVolume`, `OnSetShuffle` and `OnSetLoop` are gone, `TrackNumber` and `DiscNumber` are `int`, and `New` refuses a `Bus` that already has a player. A NUL in a tag no longer makes the player vanish.
- sys/idle and sys/launcher are Stable.
- sys/mimeinfo is Stable (breaking against 0.7): `CheckInterval` is no longer exported.
- sys/sysinfo is Stable, but for the sensors (`ReadSensors`, `Sensor`, `SensorKind`).
- sys/volume is Stable, but for `Eject` and `Watch`. `Unmount` and `Eject` now unmount every mount of a file system, and `Eject` returns `ErrBusy` when swap, LVM or RAID uses the drive or the system says it is busy, instead of saying it may be unplugged. A cancelled `Mount`, `Unmount` or `Eject` matches only the context's error; it matched `ErrUnsupported` too.
- sys/power is Stable, but for `Sleeping`, `Resumed` and `Event.Slept` (behaviour): `Watch` no longer takes a stall of a few seconds for a sleep, without logind `Inhibit` returns `ErrUnsupported`, on unsupported systems `Read` returns `ErrUnsupported` instead of an empty status, and `State.String` no longer panics for a value out of range. The release function of `Inhibit` waits at most 2 seconds for a service that has stopped answering; it could hang for ever.
- sys/notify is Stable, but for the backends `Portal` and `Balloon`, `Options.StartOnClick`, `IsActivation` and `ActivationArg` (behaviour): after `Close`, `Withdraw` and `Capabilities` return `ErrClosed`, as `Send` does.
- sys/thumbnail is Stable: thumbnails made by KDE and by Xfce's Tumbler are found, and a named pipe or unreadable entry in the cache no longer hangs or fails `Thumbnail`.
- sys/icontheme is Stable and picks files as GTK and KDE do: a missing size shrinks a larger icon, `UserTheme` is right on KDE and on unchanged desktops, themes installed later are found, and `Theme.MaxFileSize` is new. `CheckInterval` is no longer exported (breaking against 0.7), and on Windows `/usr/share/pixmaps` is not searched any more.
- text/vt: `SetShellEditing`, `PtySized`, `CachedHistory` and `PromptMark.Out` are marked Experimental, as the package was in 0.7.
- text/vt (behaviour): `Screen.CellText` gives "" for the right half of a wide character; it gave "\x00".
- API.md lists what the compatibility promise leaves out.

#### Added

- app/update (Experimental): `Forge` finds the newest release of a repository on GitHub, Forgejo or Gitea for a program that only says a newer version is out, and `NewForgeChecker` runs it on the Checker's schedule with Skip and Later. Nothing is signed or installed; the release's page must be on the server's host. A tag with a suffix (v0.4.0-2) is offered only to a running version that has a suffix too. `radui/widget/updateprompt` offers "Open release page" instead of "Install" for a release with no download.
- image/gfx/filtergraph (Experimental): `Image` has a field `Content` for the caller.
- doc/pdf: `Reader.ReadStreamInfo` returns what `ReadStream` does, the stored length, what each filter read and wrote, and whether its data was cut short, damaged or failed its checksum (#617, #618); its `ReadOptions.MaxStreamSize` and `ImageOptions.MaxStreamSize` set a stream limit for one call (#619).
- image/tiff: `Page` has `Orientation`, `Reduced`, `Mask`, `HasSubIFDs`, `DNG` and, Experimental, `Camera` (#624).
- sys/serial (#631): `Options.RS485` (Experimental) makes RTS the transmit enable of an RS-485 adapter.
- image/jbig2 (new, Experimental): decodes JBIG2, the coding of many black and white scans in PDFs. doc/pdf: `Reader.DecodeImage` decodes JBIG2Decode images with it; it returned `*UnsupportedFilterError` for them.
- text/vt/keys (#594): `Code.Main` gives the main block's key for one of the keypad that navigates.
- doc/docx: `PageSetup.ZeroMargins`, `ZeroHeader` and `ZeroFooter` say that 0 means none.
- text/vt: `Options.NoPictures` (Experimental), for front ends that draw no pictures: programs that ask are told so. `Placement.Compare` (Experimental) gives the order in which pictures are drawn.
- text/vt: `Screen.DroppedImageBytes` (Experimental) counts the bytes of the pictures that the screen has let go of, so that an idle program knows when it is worth giving memory back.

#### Fixed

- text/vt (#633): making the window smaller while a program prints no longer cuts off or overwrites the end of a line.
- cad/cleanup: `ArcsFromSegments` no longer makes wide false arcs out of long lines beside a small bend, such as the sides of a rectangle with rounded corners or a hairpin.
- image/vectorize: `Trace` keeps small bent strokes 1 px wide in a drawing of wider ones, such as small circles and digits, when they have no open end or are long enough along the stroke.
- sys/launcher (macOS, #648): a later `SetProgress` now shows on the Dock tile; the Dock kept showing the first value.
- sys/elevate: a program accepts a helper built with a later version that says more in its first message, and `Start` returns the new `ErrVersion` when the two speak different versions of the channel.

### RadUI

#### Changed

- Windows and macOS (Apple silicon) are supported platforms of RadUI; [radui/README.md](radui/README.md) lists the parts that are Experimental or untried there.
- gfx/gpu is Stable, but for `Renderer.WindowRenderer`, which is for package window and returns an internal type. `RADUI_GPU=off` and `RADUI_GPU_HELPER=off` stay, `RADUI_GPU=d3d12` is outside the promise.
- widget/terminal/keymap (Experimental, breaking, #594): `Key` takes the text that the key has typed and uses it; pass "" for none. `Text` need not be set afterwards.
- widget: `Banner` draws the `BorderColor` and `BorderWidth` that it gets through `Flex`.

#### Added

- widget: `TextField.OnSuggestion` says which suggestion was picked and can leave the field's text alone (#628). `SegmentedControl.SetSegmentDisabled` and `SegmentDisabled` disable single segments (#629). `Flex` has `BorderColor` and `BorderWidth` (#630).
- widget/terminal/keymap (Experimental, #594): `WindowKey` gives the `window.Key` for a `keys.Code`.
- gfx/gpu (Windows, #510, Experimental): a Direct3D 12 renderer, off unless asked for; see gfx/gpu/DESIGN.md.

#### Fixed

- window (macOS, #647): after the screen was locked with Control-Command-Q, clicks work again at once; they counted as Control-clicks, which buttons ignore, until the next key press.
- window, gfx/gpu: a window whose graphics card failed five times in a row tries it again every ten minutes. Before, it stayed with the CPU until it was closed.
- widget/terminal: while pictures are switched off, programs that ask are told that there are none, and one sent without asking leaves no blank space.

## 0.7.3 (2026-12-25)

Release notes: [release/v0.7.3-notes.md](release/v0.7.3-notes.md).

Fixes only: no name of the API is new, changed or gone.

### RadLib

#### Fixed

- sys/proc (Windows): a list of processes uses 64 KiB less memory for each process.
- app/update, app/install/setup: a build that `git describe` names between tags (1.2.0-3-g1a2b3c4, 1.2.0-dirty) sorts after 1.2.0, not before it, so it is no longer offered that release again, or pre-releases.
- app/update: the error of a refused request holds Go's status text, not the server's own words.
- net/retry, net/download, net/doh, net/websocket, app/build (behaviour): errors no longer repeat the server's own status words; they hold the status code and Go's text for it. Code that compared these texts should check `StatusCode` instead.

### RadUI

#### Fixed

- a11y (macOS, #643): a closed window no longer stays in memory after VoiceOver has asked where a letter of its text is.
- window (macOS, #641): a window that the app had placed with `SetScreenPosition` could stay in memory after it was closed.

## 0.7.2 (2026-12-25)

Release notes: [release/v0.7.2-notes.md](release/v0.7.2-notes.md).

Fixes only: no name of the API is new, changed or gone.

### RadLib

#### Fixed

- web/css/cascade: a `Compute` function that asks for the font size for a registered custom property gets the element's own; it got the parent's, and the element kept it.

### RadUI

#### Fixed

- a11y (macOS, #639): a program with several windows no longer crashes now and then after one of them is closed.
- window (macOS, #640): closed windows, dialogs, menus and tooltips no longer stay in memory, each with a few Mach ports, until the program ends.
- widget/terminal: when the computer stalls for more than two seconds while the window is resized, a long line typed at the prompt no longer appears twice.
- gfx/gpu: pictures that weren't drawn for 30 seconds give the card's memory back, except for the last ones, and a series of large pictures of one size uses the same memory again.
- gfx/gpu (Linux): a graphics card is no longer taken for hung when a fence comes late after a rest, and a window at rest with large pictures no longer wakes the program.

## 0.7.1 (2026-12-25)

Release notes: [release/v0.7.1-notes.md](release/v0.7.1-notes.md).

Fixes only: no name of the API is new, changed or gone.

### RadLib

#### Fixed

- sys/notify (macOS, #563): clicks on a notification and on its buttons now arrive in `Events`, for a program in an .app bundle. A program that has set its own notification delegate keeps it, and gets no buttons or clicks here.
- sys/notify (macOS): `Send` no longer says that macOS does not allow notifications while macOS's question to the user is still open, and its error names the cause when the app lies in a temporary folder, such as /tmp, where macOS allows no notifications.
- sys/trash (behaviour): in a Flatpak or Snap, `Move` with a ctx that ended returns an error that matches ctx's and no longer `ErrNoTrash`.
- sys/sandbox (Experimental): `Any` is false for a classic snap, which isn't confined.
- text/vt: `DCS $ q` answers for DECSCA and DECSCL; a kitty image command with both `i=` and `I=` is refused with `EINVAL`, and one that is placed relative to another (`P=`) with `ENOTSUP`, instead of being shown in a wrong place.
- text/vt: pictures with the same z are drawn in the order in which their images were first sent, as in kitty, not in the order they were placed.
- text/vt (#605): `CSI 2 J`, `CSI 3 J` and entering the alternate screen let go of images that nothing shows any more, as in kitty, also of those with an id. A program that wants to place such an image again has to send it again.
- sys/assoc: default programs agree with GIO: choices under a type's alias and programs in subfolders count, hidden or uninstalled programs are skipped, the user's programs come first and gnome-mimeapps.list adds no associations.
- sys/mimeinfo: file types agree with GIO for text with control bytes, dangling links, several name patterns and Office macro files.
- sys/sysinfo (Linux): cores and threads are counted rightly on POWER, ARM and s390x.
- sys/volume: btrfs and encrypted volumes on removable drives are `Removable`, `Mount`, `Unmount` and `Eject` follow links to devices, and on macOS `Containing` returns the volume a file is really on (#598).
- sys/power: `OnBattery` is right with USB-C and weak chargers, and `InhibitSleep` stops GNOME from sleeping when idle.
- image/gfx (Experimental): drawing on a `Surface`, `Set` and `CopyFrom` end the promise of `Freeze` by themselves; only writes to `Pix` stay with the caller.
- image/svg: checked against the public suites; masks, clips, filters, gradients, text spaces, markers and nested images are drawn as in Chrome.
- image/gfx: round joins no longer show past the end of a line, and curves are drawn as thin as they should be, so icons, chart lines and curly underlines are slightly lighter (#611). Dashes join where a closed path starts (#608).
- sys/fswatch (#612): a file or directory renamed while the watcher was looking at it is no longer, now and then, reported as removed, it or what was in it.
- net/download (behaviour): a download cut short is continued from a URL with another query only when the server gives a strong ETag. With only a date it starts over; before, two files of one path could be joined without an error.
- storage/lru: a panic in `Options.Cost` or `Options.Now`, or a key that cannot be hashed, no longer leaves the cache locked for ever.
- sys/tray: on Linux `SetImage` shows the picture also when the item has an `Icon`; panels went on showing the icon.
- web/pagemeta (behaviour): a user name and password in the page's URL are no longer in the `Page`'s URL and links, nor the password in `StatusError.URL`. A manifest on the same origin is still fetched with them.
- app/crash: on Windows a home folder path with doubled backslashes, as in a quoted log line, is replaced by `~` in a Report too.
- image/svg (#607): line widths, dashes and dash offsets without a unit in style sheets and style attributes work, as Illustrator, matplotlib and others write them.
- image/svg (#609): a path with a comma between the sets of numbers of a command is no longer cut off there; about half of the OpenMoji drawings lost parts of their outlines.
- doc/xlsx, doc/docx, doc/odf: a negative `MaxPartSize` lifts the fixed totals too.
- sys/pty (#606): `SetReadDeadline` after `Close` gives an error that matches `os.ErrClosed`.
- text/vt/keys (#594): Ctrl with a keypad key that types sends what it types, as in xterm. Ctrl and the 4 sent ^\, which ends the running program.
- text/vt: an animation could stand still when `Animate` was called less often than all of its frames take.
- sys/hotkey (macOS, #596): global shortcuts arrive on `Events` by themselves in a program with radui windows, which never got them before, and registering keys that the program holds already gives `ErrInUse`.
- app/update: on Linux and macOS, `Restart` no longer leaves the graphics card's ended helper as a zombie process of the new program.
- sys/idle: `Watch` reports idle under Plasma and other Wayland desktops, where `Time` now gives `ErrUnsupported` instead of 0; KDE on X11 reports the right time and no false unlock.
- sys/netmon: a pulled cable reports offline without NetworkManager, Local and Limited mean what NetworkManager means, and `Connectivity.String` no longer panics for a value out of range.
- sys/portal, sys/screenshot: missing appearance settings are not errors, requests no longer hang when the portal restarts, and closing GNOME's picker gives `ErrCancelled`.
- sys/recent: KDE programs and this package no longer lose each other's entries.
- sys/proc (Windows): `Find` and `List` no longer return a process that has just ended, which Windows can still list for a moment. sys/appctl then said `ErrNoApp` instead of `proc.ErrNotFound`.
- text/vt: after a plain `Resize`, bash and zsh no longer erase lines of output above their prompt when they go up too far to draw it again, as zsh does after a window only one or two rows high (#635).
- text/vt: a stray "%" no longer stays at the top of a new terminal window when the window gets its size while zsh is still starting.
- sys/serial (Linux, macOS, #637): a virtual port (a pseudo-terminal, as socat makes them) can be opened again after `Close`; the exclusive use lasted until its other end was closed.

### RadUI

#### Fixed

- window (macOS): `SystemButtons` is empty in full screen, so `TitleBar` no longer leaves room for buttons that are not there.
- widget (touch screens): lists, tables, trees, tabs, sliders and the like no longer act as the finger lands, but when it lifts or drags, so a swipe that scrolls selects and changes nothing.
- window (macOS, #600): Command-grave and Command-Shift-grave go to the app's next and previous window.
- widget: a closed fold in a `CodeEditor` shows the errors, warnings and notes of the lines it hides: on its first line's gutter, in the colour of its "…" and in their tooltips (#501).
- widget (right to left): `SettingsView`'s sidebar no longer draws Hebrew or Arabic page titles at the far edge, and on macOS a `TitleBar` no longer puts its end items under the close, minimize and zoom buttons.
- widget (right to left): tooltips, table badges, drag labels, suggestion details, chart legends and gauges, wrapped Labels and popovers are as wide as their Hebrew or Arabic text.
- widget (touch screens): long menus, drop-down lists, suggestions, `DiffView`, a full `TabBar` and the terminal scroll with the finger, and a swipe up or down over a sideways strip scrolls the page around it. Sliders, seek bars, dividers, column edges and text selection can be dragged inside a view that scrolls, also after the finger has rested on them. Double taps register, holding a spin arrow repeats, tapping a gliding list only stops it, a tap that jitters is not taken for a drag, and tabs can be dragged out of a tab bar that scrolls.
- widget (touch screens): swiping or tapping outside an open menu closes it, a tap near the bottom of a menu title no longer picks the first item, and a tap right after a flick to a list's end is no longer lost.
- widget: a widget that opens a menu on a press gets a `PointerCancel` when the release picks from the menu.
- widget (#595): a change that is scrolled out of view no longer repaints the whole window, and an animation that shows nothing no longer keeps the processor busy.
- window (Wayland): menus and lists opened by touch grab with the touch's serial, so the compositor no longer has cause to close them at once.
- a11y (macOS, #550): `Options.OnActive` is called when VoiceOver or Switch Control starts or stops while the app waits for events; before, a window stayed empty for it until another event came.
- widget/lspedit: a language server may not change `.jj`, or a git repository under another name, either.
- widget/terminal: animations and many pictures upon each other could keep the window busy.
- gfx/gpu (Windows, macOS): the app takes at most 1 MiB per message from its graphics helper instead of 256 MiB.
- widget/print (Linux): a chosen page range prints only those pages, and KDE prints are no longer reported as cancelled; a job the print system refuses is an error.
- gfx/gpu (Windows): the graphics driver's helper of a program built for the console no longer has a hidden console, which was one more process beside it.
- gfx/gpu (macOS, #632): the graphics helper process costs much less: scrolling took 9 to 58% less energy on an M5, because the helper no longer waits for the card at every frame. Windows has the same change, not measured there.

## 0.7.0 (2026-12-25)

Release notes: [release/v0.7.0-notes.md](release/v0.7.0-notes.md).

### RadLib
- **Became Stable:** crypto/age, text/editorconfig, sys/trash, sys/term, sys/serial, sys/sound, app/settings, app/logging, app/crash, encoding/terminfo, media/audio, media/wav, media/flac, media/mp3, media/vorbis, media/opus, sys/proc, sys/tray, image/tiff, image/xcursor, encoding/urilist, intl/po, storage/lru, net/netrc, net/retry, auth/sasl, text/ansi (not `Cut`), text/columns, encoding/feed (not `Item.Key` and the `Explicit` fields), encoding/vcard, text/fuzzy, web/html/sanitize, web/pagemeta, net/socks, net/webdav, net/ftp, net/download, auth/oauth2 and auth/oidc. Single names in some of them are still marked. In packages that were Stable, most names marked Experimental lost the mark (app/pack, app/instance, sys/assoc, text/buffer, font/sfnt, font/sysfont, image/gfx, unicode/emoji, unicode/segment). 50 missing doc comments are written.
- cad/dxf, font/woff, image/gifanim, image/jpegmeta, sys/assoc (and widget and platform/wayland/staging in RadUI) (breaking): the 13 deprecated names are gone; the upgrade guide has what to write instead.
- text/vt/keys (#546, breaking; the package is Experimental): `Encode` takes a whole key event, a `Key` with the `Code`, what it types on the layout in use, its text and its modifiers, and does the work of `EncodeKitty`, `EncodeKeypad`, `EncodeModifyOther` and `EncodeRune`, which are gone. A key is a `keys.Code` everywhere, never an X11 keysym, with a constant for every key. `USKey` makes a `Key` of a US layout, and `vt.Modes.Keys` fills the modes. Without the kitty protocol, Ctrl+Shift with 3, 4, 5, 7, 8, `` ` `` and / sends what xterm sends, other bytes than in 0.6.3.
- text/vt, text/vt/keys (#547, breaking): names that were there twice are there once: `vt.Modes.MouseEncoding` is a `keys.MouseFormat`, `vt.Modes.MouseSGR` is gone, the kitty keyboard flags are a `keys.KittyFlags` and `vt.Modes.KeyFlags` is `vt.Modes.KittyFlags`, and `ColorOverrides.HasCur` is `HasCursor`.
- text/vt/keys (breaking): `EncodeMouse(Mouse, MouseFormat)` takes a struct with the button, modifiers, motion, release, cell and pixel, in place of `EncodeMouse` and `EncodeMouseAs`; `MouseButton` is a type, and `MouseShift`, `MouseAlt`, `MouseCtrl` and `MouseMotion` are gone. Positions left of or above the screen give no report.
- text/vt (#548, breaking): `Screen.SetShell(ShellBash | ShellZsh | ShellOther)` says which shell is at the prompt, in place of `SetEraseStartsPrompt` and `SetRedrawSign`.
- sys/portal (Experimental, breaking): `Open` takes a context and `OpenContext` is gone; option structs are passed by pointer; `OpenFile`'s `multiple` is now `FileOptions.Multiple`; `Screenshot`'s parent is now `ScreenshotOptions.Parent`.
- sys/elevate (Experimental, breaking): `ErrCanceled` is `ErrCancelled`.
- sys/hotkey (Experimental, breaking): `Register` takes `*Options`; nil means all defaults.
- script/js/ast, web/fetch, web/origin (Experimental, breaking): no longer public; sketches under radlib/internal/sketch.
- text/ocr (Experimental, breaking): removed `NewBuiltin`, `Builtin`, `ErrModel` and `Options.MinConfidence` until there is a model.
- encoding/uuid (breaking): `Nil`, `Max` and the four `Namespace` values are functions; the package is now Stable.
- sys/ffi (breaking, macOS): `RTLD_DEFAULT` is a `Library`, as on Linux.
- sys/dirs (breaking): `Compare` returns the new `Unknown`, `Relation`'s zero value, with an error, and `Apart`, `Same`, `Inside` and `Holds` each moved up by one, so stored numbers change; `Compare` and `Relation` are Stable.
- sys/pty (Experimental, breaking): `Open` and `Start` return a `*Pty`, and `SetSize`, `Size`, `ForegroundPgrp` and `Canonical` are its methods; `Read` ends with `io.EOF` on every system. New: `SetReadDeadline`. On Windows an empty `Write` does nothing (it ended the console and the program), and `SetSize` and `Size` return `os.ErrClosed` after `Close`.
- auth/oauth2 (breaking): `NewLoopback` and `Config.AuthorizeLoopback` take a `*LoopbackOptions`. `Introspection` has `Expiry`, `IssuedAt`, `NotBefore`, `Subject`, `Audience`, `Issuer` and `ID`; `DeviceAuth.Interval` is a `time.Duration`.
- auth/oidc (breaking): `IDToken.CheckNonce` is `VerifyNonce`, and `Provider.EndSessionURL` takes a `*EndSessionOptions`.
- net/webdav (breaking): `Resource.Status` and `Prop.Status` are `StatusCode`, `Resource.Length` is `Size`, and `PropPatch` takes a `*Conditions`.
- net/download (breaking): `DefaultMaxDispositionLength` is `MaxDispositionLength`.
- auth/sasl (breaking): `Client` is a struct and `NewClient` returns a `*Client`. `Choose` takes `encrypted`, and without it picks only CRAM-MD5.
- sys/assoc (breaking): `RegisterContext` and `UnregisterContext` are `Register` and `Unregister`.
- net/ssh (breaking): `DefaultHostKeyAlgorithms` is a function. net/hpack, net/qpack (breaking): the static and Huffman tables are no longer exported.
- app/crash: the JSON of a `Report` has no `uptime`; it is `time` minus `start`.
- doc/docx: `TextBox.NoOutline` replaces `Outline: "none"`, which now draws a black border.
- text/fuzzy (breaking): `WithinDistance` and `DefaultMaxDistanceCells`, which were never implemented, are gone.
- encoding/ics (Experimental, breaking): `Time` has a `Time` field in place of an embedded `time.Time`, and `Rule.WeekStart` is a `WeekStart` whose zero is Monday.
- sys/proc (#518, #515, #412, Experimental): `Ancestors` lists what a process descends from. `End` ends a process only if it is still the one the caller saw. `CleanEnviron` is the environment without what the AppImage runtime set for this program, for programs it starts. `Holders` tells which of your processes have a file open, their working folder or a mapped file below a folder (Linux, macOS).
- sys/proc (macOS, #398): `Find` and `List` give the parent, group, user, start time, executable and name of other users' processes and of setuid programs such as top, and mark zombies. `EndTree` and `Group.Stop` on a tree with a process that you may not signal now wait the grace period and return `fs.ErrPermission`.
- sys/proc: `WaitExit` no longer returns early, and `List` and `EndTree` no longer miss processes, when the program is out of file descriptors; on macOS `WaitExit` waits for a child that nobody has collected.
- sys/proc (macOS): listing processes, and with it starting and ending a `Group`, no longer takes hundreds of megabytes for a moment.
- sys/tray: a second Flatpak app's icon shows, the icon comes back after a slow restart of the panel, and on macOS `Passive` at `New` works and a setter after `Close` no longer crashes.
- sys/pty (macOS): output is no longer lost when a program started with `Options.NoCtty` ends before it is read.
- app/cli: Tab completes after ":" and "=", inside quotes and on programs typed as ~/name, and PowerShell completes paths in --flag=value. A grouped short flag's value may hold "=" (-Dkey=value).
- image/tiff: tiled pages listed under strip tags, a missing Photometric, more JPEG colour spaces and fax pages with empty runs read as in libtiff. image/xcursor: `Theme` reads `Inherits` as libXcursor does.
- intl/po: lines wrap and MO headers are written as GNU gettext does; `ReadMO` reads system-dependent strings, and `WriteMO` returns `ErrUnsupported` for `<PRI...>` macros. encoding/urilist: `FilePath` refuses "%2F". storage/lru: `PolicyARC` hits more often on some workloads.
- net/netrc: files are read as curl 8.23 reads them: a `default` that stands first wins over the machines after it, entries without a login and password are skipped, and keywords count in any case. A quoted value without its end quote gives the new `ErrSyntax`. Host names are compared as ASCII, so a look-alike Unicode name no longer gets another host's password.
- encoding/ics: a time in a daylight saving gap or repeat is read as RFC 5545 says (02:30 on a spring-forward night is 03:30, not 01:30), and written so that it reads back the same; `Occurrences` adds a duration's days as calendar days; an empty RDATE or EXDATE no longer hides an event; a huge `Interval` is an error, not a panic; a read error between calendars is no longer lost; calendars with very many time zones expand much faster (one of 4 MB in 2 s instead of 36 s).
- net/retry: a `Limiter` wait that was cancelled no longer lets later callers exceed the rate, and a burst of `math.MaxInt` no longer panics. auth/sasl: OAUTHBEARER refuses a NUL in a name. text/ansi: BEL ends only an OSC sequence, and `Wrap` closes a line that holds only escape sequences. text/columns: huge `Padding`, `MinWidth` or `MaxWidth` no longer panic.
- sys/atomicfile (#517, Experimental): `RenameNoReplace` renames a file or folder and never overwrites.
- sys/tray (#516, Experimental): `Options.WaitForHost` makes `New` wait for the panel or taskbar to appear, as at login, on Linux and Windows.
- sys/msix (#413, new, Experimental): for Windows packaged apps: `PackageIdentity`, `AppDataRedirected`, `FindPackage`.
- sys/appctl (#411, new, Experimental): `AskQuit` asks another running program to quit (macOS, Windows), `BringToFront` brings its window to the front (macOS, KDE Plasma).
- sys/shellenv (#414, Experimental): `SessionEnviron` returns the graphical session's variables to a program started over ssh or by a service (Linux).
- sys/winname, sys/sandbox (#519, new, Experimental): check file names for Windows, and tell whether the program is a Flatpak or Snap app.
- text/vt (#449, Experimental): with `Options.OnResume` a large picture is decoded beside the terminal instead of holding up `Write` (`Screen.Resume`, `Waiting`, `CancelWait`).
- text/vt (#386, #389, Experimental): `Screen.MainText` is the main screen's text while a full-screen program shows. `Screen.SetTracer` reports what the screen reads, for an inspector.
- text/vt (#570, Experimental): `Screen.SetLineEditorWidth` gives the widths that the shell's line editor counts with, where they differ from the terminal's, as in zsh on macOS with flags.
- text/vt: coloured text, cursor movement and Unicode text take 25 to 50% less time.
- sys/fileop (macOS, #597): on a drive formatted as HFS+, two sources whose names differ only in how their accents are written no longer replace one another; a `Move` lost the first file.
- sys/fileop (Windows): a `Move` between drives keeps a source that was replaced during the copy by a file of the same size and time (`ErrSourceChanged`).
- sys/proc (Windows, documentation): `EndTree` and `Group.Stop` can close a console window, which ends every program in it; the package now says so. `End` leaves consoles open.
- text/vt: from public terminal test suites: tab stops that a program has set survive a new size of the window; a tab after a full row no longer has the next character replace the row's last one; pictures in a scroll region are cut at its edge; pictures can be deleted by a range of ids, and chunks encoded one by one need no padding; the alternate screen keeps its content with mode 47, as in xterm.
- auth/oauth2: tried against Keycloak and Dex. A server that wants its secret in one way no longer locks token requests out, a refresh token is not lost when a request is cancelled, the secret is not sent again on a redirect, a redirect without state is refused, device sign-in goes on after a poll that timed out, and requests refused together refresh once.
- auth/oidc: tried against Keycloak and Dex. Tokens are no longer refused for a minute after the provider changed its keys (`MinRefresh` is 10 seconds by default), `email_verified` may be a string, and access and logout tokens are refused as ID tokens. New: `Verifier.AuthorizedParties`.
- net/webdav, net/webdav/caldav, net/webdav/carddav: faults found with Apache, nginx, Cyrus, Radicale, Xandikos and SabreDAV: names with "?", locked files, missing collections, files that changed, members that a sync left out. An answer that the server cut short is reported as `webdav.ErrTruncated`.
- net/ftp: faults found with real servers: uploads over TLS 1.3 that were cut short, and hangs or replies out of step after a download was closed early. New: `Options.ListHidden`.
- net/download: a resumed download can no longer join two versions of a file or publish a part of one as the whole, and a complete partial file is taken as such. A download that the server gives no validator for leaves no ".part" file.
- net/mailsubmit: `SendMail` succeeds once the server accepted the message, and signing in with a long OAuth token works on Dovecot.
- net/socks: `DialContext` no longer hangs past its context on a proxy connection that cannot set deadlines, a time limit always matches `context.DeadlineExceeded`, and an address literal of the wrong family for "tcp4" or "tcp6" is refused. `Server` answers refused commands and slow dials cleanly.
- net/sysproxy: GNOME's settings are read as GNOME reads them, and bypass lists match an IP address however it is written.
- storage/filesync: files on FUSE drives such as exFAT with exfat-fuse are synced instead of failing with `ErrChanged`; names that differ only in case are reported as `ErrNameClash` or renamed.
- storage/kv: `Update` rolls back when its function ends the goroutine, as `t.Fatal` does; `Close` and the next `Update` hung before. storage/kv/table keeps a `time.Time` to the nanosecond with its offset, so that a record is found by its time; years outside 0 to 9999 are refused.
- text/fuzzy: `Options.Extended` works: fzf's extended search syntax. Scoring follows fzf 0.76.0, so the order of hits can change a little.
- encoding/feed: namespaced and channel-less RSS, authors written "Name (address)", Dublin Core fields and more date forms are read, and an empty content:encoded no longer empties `Item.Content`. Two-digit years 50 to 99 are 19xx, and ET, CT, MT, PT and AT are no longer read as UTC.
- encoding/vcard: doubled CR, quoted parameter lists and base64 data: URIs are read, and version 2.1 is written as old readers expect it. `Text` keeps the backslash of an unknown escape, and a line break in 2.1 reads as "\n".
- encoding/ics: `Occurrences` applies RANGE=THISANDFUTURE to the later instances, gives an RDATE period its own end and lists to-dos that only have a DUE. A date or floating time built outside UTC means the reading it shows there.
- web/html/sanitize: much faster on input with many removed elements; `javascript:` and `vbscript:` URLs never pass; relative URLs resolve against `BaseURL` as browsers resolve them; newlines at the start of `pre` are kept.
- web/pagemeta: URLs resolve and are written as browsers do it, several og:image tags are no longer merged, manifests are read as leniently as browsers read them, `data:` URLs are kept only for icons and images, and a page with a huge base URL no longer takes minutes. web/html: white space after ignored text in a template's column group is kept.
- sys/term/lineedit, sys/term/progress: Ctrl+Z draws the line again after fg; kill, yank, history edits, undo and Ctrl+R behave as in GNU readline; typed-ahead input is drawn once. Huge totals no longer panic.
- sys/atomicfile: with `Options.Backup`, a link that another user puts in the file's place in a shared folder is no longer followed. On Windows `RenameNoReplace` gives up after 10 seconds when its context has no deadline.
- sys/assoc (Windows): `Open` refuses more forms of `file:` URLs for which Windows would start a program beside the file. text/vt (Windows): `/??/UNC/...` is no working directory, like other network shares.
- sys/shellenv: `SessionEnviron` no longer names the Wayland display of an earlier session in an X11 one.
- image/sixel: a picture whose commands have millions of parameters no longer takes gigabytes.
- image/vectorize (#601, Experimental): a short stroke between two others no longer shrinks to a point, a nick or flat crossing no longer leaves a stroke in bent pieces, and thin lines in a drawing of wider ones, such as dimension lines and hatching, are traced.
- text/vt (#528): fish no longer loses lines of output above its prompt when a window is resized slowly. The first part was found and fixed by RadTerm.
- net/download: `Options.Integrity` with no known hash, such as a misspelled one, is an error; it accepted any file.
- net/retry: a negative `MaxRetryAfter` means no limit, as in `MaxAttempts`; it meant the default.
- sys/notify on macOS (#447): in an .app bundle, `Send` returns an error matching `ErrUnavailable`, and also `fs.ErrPermission` when the user has refused, where it returned nil and nothing showed.
- text/vt (#504): `Screen.SetCellPixels` scales the images on the screen with the cells, so that after a change of the font or the scale they still cover the same text. Front ends that scaled them on their own have to stop.
- internal/apicompat: a change to a name marked Experimental no longer fails the release check; marking a released name does. A new unmarked name of a Stable package fails until api-new.txt lists it.
- app/pack (#514): `App.AdHocSign` signs a macOS .app ad hoc on any system.
- cad/drawing (538): `Text.Backwards` and `Text.UpsideDown` for mirrored text. cad/dxf and cad/dwg read and write them, and cad/render draws them. Code that makes a `Text` without field names must change.
- sys/elevate (Windows): the helper serves only pipes that belong to the user who called `Start`, also when that program has ended while the prompt was open. The app and its helper must both be built with 0.7 or later: with only one of them, `Start` fails after the prompt. Restart an app after updating it in place.
- sys/atomicfile: `Create`, `WriteFile` and `Rename` no longer follow a symbolic link that another user put in a shared folder such as /tmp; the error matches `fs.ErrPermission`. Your own links are followed as before.
- sys/service (macOS, documentation): a program or log folder that the admin group can write can be changed without a password; the package now says so and names the stricter places.
- app/pack: two `Programs` with one file name are an error; one overwrote the other.
- app/settings: an empty map entry is kept.
- media/opus: a seek to before the start is an error.
- media/ogg: a file that is cut in a page header ends with `io.EOF`.
- sys/objc: `%#v` of an `ID` can't crash the program (new method `ID.Format`).
- image/docscan (579, Experimental): `FindPage` and `Process` no longer end the sheet at a long line drawn on it, such as a border or the rule above a title block, in scans, screenshots and photos that the paper fills.
- image/vectorize (532): `Trace` takes about a third of the time on dense sheets, with the same result.
- doc/docx, doc/xlsx, doc/odf, doc/pdf: the names marked Experimental are now Stable, but for the two new ones of #585 below.
- doc/docx (breaking): `Section.Break` is a `SectionBreak` (`BreakContinuous` and so on); `TextWith` and `MarkdownWith` take `*TextOptions`.
- doc/docx, doc/odf, doc/rtf: edits of `Section.Page` on a document that was read are no longer lost on writing, and neither are zero or uneven margins and header distances of an ODT file.
- doc/xlsx: `Rule.Priority` is honoured when writing, so copied conditional formats keep which rule wins; a refused format no longer uses up rule numbers.
- doc/odf (#503): `Sheet.Rows` has the cells with a look and no content too, such as coloured empty ones, so rewriting a spreadsheet keeps them. Rows can be longer, and there can be more of them. `Sheet.Strings` ends each row at its last cell with content, as before.
- doc/pdf (558): a fax image whose `Rows` is less than its `Height` is read to its last row. Found and fixed by RadTrace. Errors from broken Flate data say what is wrong with it and wrap the cause (574).
- doc/xlsx (#585): `Validation.NoErrorMessage` and `NoInputMessage` (Experimental) say that a cell's message is switched off, and `AddValidation` writes them.
- doc/xlsx: `Validations` reads lists whose items hold commas; `Threads` keeps replies with their comment; `_xHHHH_` escapes in validation texts and authors are read and written; errors for a part that is too large match `ErrTooLarge` too.
- doc/docx: margins and header distances of 0 are kept, and a text box no longer gets an alignment of the other axis. doc/odf: a style can set alignment and colour back to automatic. doc/pdf: errors for damaged Flate data match `ErrMalformed`.
- cad/dxf, cad/dwg (549): a text style whose font file ends in .ttc or .otf stores its family name and its bold and italic flags, as one of a .ttf font does.

#### Damaged and hostile files
Small files made to cost a program minutes or gigabytes no longer do; no file was found that crashes a reader.
- doc/xlsx, doc/docx, doc/odf: more bounds that a large file can meet. xlsx `ReadAll` stops past 256 MiB of formatted text and `Rows` past 512 MiB of shared formulas, and `Comments`, `Threads` and `Images` return `ErrTooLarge` for further sheets once shared parts pass 64 MiB; odt text boxes are read 8 deep; link targets repeating past 64 MiB are refused (docx `ErrFormat`, odf `ErrTooLarge`); docx Markdown leaves the address of a repeated picture empty past 64 MiB; a validation from a file without showErrorMessage or showInputMessage reads with `NoErrorMessage` or `NoInputMessage` true.
- doc/docx, doc/xlsx, doc/odf (#583): limits on what a small file can unpack or repeat. Files whose zip entries overlap are refused with `ErrFormat`, a second sheet that names the same worksheet part is left out, repeated spreadsheet cells may hold 128 MiB of text in all, and all images of a document count together against `Options.MaxPartSize`.
- cad/dxf, cad/dwg, cad/render (#582): long names and texts that many entities share no longer make reading, writing or drawing take hours. After about 8 MiB of long texts in one drawing the rest of them show as grey bars.
- media/ogg, media/opus, media/vorbis, media/matroska, media/mp4 (#581): chains of very many streams, damaged pages and repeated headers are read in time that grows with the file. A small mp4 whose tables name the same data again and again is refused with `ErrTooLarge`. Sound made up for a long loss in Opus ends in silence after 2 s.
- cad/dxf, cad/dwg: with `Expand` a small file can't stand for hundreds of MB of entities any more; set `MaxEntities` and `MaxVertices` to read one that does.
- cad/render: a drawing that would take minutes to paint is drawn in part, with an error that wraps `ErrTooLarge`; huge dashed circles and very wide lines are drawn quickly.
- media/mp4: a file whose tables claim millions of samples, such as PCM audio, no longer takes 56 bytes of memory for each, and opening and seeking it are much faster. The decode time of a track no longer passes the presentation time when only its first sample has a negative offset.
- media/opus, media/vorbis: a small file whose times jump again and again no longer gives days of silence: past a limit that grows with the size of the file, a read reports `ErrTooLarge` and `audio.ErrDamaged` and goes on behind the jump.
- doc/docx, doc/odf, doc/xlsx, doc/epub: a small file of millions of XML elements, or of many parts that decompress far past their size, is refused with `ErrTooLarge` (docx: `ErrFormat`). doc/epub: `Text` returns it for a document that it reads only in part. doc/xlsx: a picture shown on many sheets is read once.
- text/vt (#555): a few KB of REP (`CSI b`) no longer keep `Write` busy for seconds. Found by RadTerm.

### RadUI
- **Became Stable:** most names marked Experimental in window, widget, a11y, text, widget/spellcheck, gfx and platform/wayland. Still Experimental in window: window sessions, `Options.Sheet` (and widget's `Root.DialogSheets`), drops taken as a move, a drop's modifier keys, pointer lock and custom cursors, Option as Alt, `NewAppWithOptions` with `AppOptions`, and `RendererInfo.NoHelper`; in widget also `DocumentOptions.Recent` and `SystemRecent`, `List.SetSelected` and `Tree.SetExpandedNodes`; in a11y `Text.Runs` and `Text.Typed`.
- widget/tray (Experimental, breaking): `Status` is sys/tray's `Status`, a string.
- window (breaking): `Mods` is a `uint32`.
- a11y (breaking): `State` and `RequestKinds` are a `uint64`; `Node.Row` and `Rows` are `Pos` and `SetSize`.
- widget (breaking): `TextFormat` is a `uint32`; `TextRenderingHost.TextRendering` returns a `TextRendering` struct; `ToolWindowOptions.X` and `Y` are `ScreenX` and `ScreenY`.
- widget/print (Experimental, breaking): `Setup` has typed fields (`Printer`, `Copies`, `Paper` and so on) instead of the portal's two maps; the portal's other settings are in `Setup.Portal`. A `Setup` that an older version saved as JSON reads as empty. Windows keeps the chosen page ranges.
- widget (breaking): `SnippetStop.Ranges` is a `[]SnippetRange`; the snippet names are Stable.
- widget/terminal/keymap (#546, new, Experimental): turns window's key events into the `keys.Key` that radlib/text/vt/keys encodes.
- widget/terminal: `View` sends the Alt too for Alt with a digit of the keypad that types without Num Lock, and a held key of that kind repeats for programs that ask for repeats.
- window: pointer lock and custom cursors (`Window.LockPointer`, `App.NewCursor` and what belongs to them) are marked Experimental by name; the package's documentation has said so all along.
- widget/terminal (#504, #99, Experimental): `View` and `Output` draw the pictures that programs show with kitty's graphics protocol, sixel or iTerm2's inline images, with kitty's layers, animations and Unicode placeholders. Set `Options.Pictures` to `PicturesHidden` to leave their place blank, as before.
- widget/terminal (#504, Experimental): the copies made of pictures stay within 128 MiB together, and a picture shown much narrower and taller than it is no longer holds up the window. A picture for which there is no room is not drawn.
- widget/terminal (#99, Experimental): in a shell with integration, from prompt to prompt, select all output of a command, and marks in the scroll bar (`Options.PromptMarks`, off by default).
- widget/terminal (macOS): Option with an arrow, Backspace or Enter is sent as Alt, so that Option+Left goes back a word and Option+Backspace deletes one. Option was dropped with these keys.
- widget/terminal (#449): `View` and `Output` go on drawing and taking keys while a large picture in the output is decoded.
- widget/lspedit: a language server's rename, quick fix or edit that names a file in a .git, .hg or .svn folder is refused as a whole.
- pdfcanvas: text masks made for LCD screens are drawn.
- gfx/gpu (#509): on Windows and macOS the graphics driver runs in a process of its own, as on Linux, so an app survives a driver that crashes or hangs. `RendererInfo.NoHelper` says why it doesn't, if so. A driver that has failed in it is never run inside the app afterwards; `RADUI_GPU_HELPER=off` turns the process off.
- window, gfx/gpu (#509, #512): a lost graphics card is tried again after 5, 10, 20 and 40 seconds. One that fails on the last frame before an app goes idle is noticed, and on Windows a frame under way when the computer went to sleep no longer counts as hung.
- image/gfx, gfx/gpu (#522, Experimental): `Surface.Freeze` promises that the pixels of a picture no longer change, so that a window drawn by the graphics card does not read them in every frame: about 1 ms less for a background picture in a 4K window.
- text (#580): after scrolling at a scale such as 150%, a line of text no longer sits a pixel higher than after a repaint.
- a11y (macOS, #467): VoiceOver finds the links in paragraphs and list items of a MarkdownView, and lists them without extra stops.
- window (#507, Windows): a window opened with `Options.Translucent` is see-through from the start, not white until its first frame.
- window (Windows, #432): signing out, restarting or shutting down, and an installer that asks the program to close, send a `QuitEvent` and a `CloseEvent` per window. A window that stays open holds up the sign-out until the user decides; a program that shows none has 4 seconds to end.
- window (Windows, #566): a key's text comes right behind its key press, also when the app was busy; `KeyEvent` and `TextEvent` promise that order on every system.
- window (Wayland): a press, scroll or gesture is no longer lost after `SetTitleBarAreas` took an area from under a still pointer (#466). On KDE, hiding a window or menu with a mouse button held no longer loses the button's release, a drag dropped where a menu or window had just closed ends, and a window hidden under a drag no longer gets the drop.
- window (macOS, #564, Experimental): `Window.SetOptionAsAlt` makes the left, the right or both Option keys act as Alt, or both only on a US layout, so that Option+E and the other dead keys arrive as keys. widget/terminal and keymap send Alt for them.
- window (macOS, #494): the Eisu and Kana keys of Japanese keyboards switch the input mode in text fields. Not yet tried with a Japanese input source.
- window, widget (macOS, #399, Experimental): `window.NewAppWithOptions` and `widget.AppOptions.App` can turn off the system's window tab items and its own "Enter Full Screen" menu item.
- window (macOS, #273): a drop from another application that is let go right after the pointer came from a part of the window that takes nothing, such as a toolbar, onto one that takes it is no longer lost. The first time in a drag that the pointer comes onto a widget that can take drops but refuses this one, it may show the copy sign for about a frame. It holds for windows built with package widget, and not within one widget that refuses the drag at one place and takes it at another.
- platform/darwin, window (#586): apps start in the macOS App Sandbox, which the App Store requires; before, they ended at once.
- window (Windows, #592): an app goes on when a drag begins and the mouse is held still; it stood still until the mouse moved or the button went up.
- window (Windows, macOS, #572): `Minimize`, `SetMaximized` and `SetFullscreen` leave a hidden window hidden until `Show`, as on Linux, and on macOS one hidden during the full screen animation stays hidden. Hiding or minimizing a window with a mouse button held gives the release and a leave.
- window (macOS, #599): a window at its largest size is no longer reported as maximized, and `SetSize` can make it smaller again.
- window (Wayland, #590): a window that leaves fullscreen and has its title bar turned off or on at once gets its earlier size back instead of keeping the screen's.
- window (X11, #591): a window that is uncovered while it draws is no longer sent twice, and leaves nothing in memory.
- gfx/gpu (Windows, macOS): fixed a data race when a window opens while the graphics helper is asked whether it is still needed.
- a11y, widget/terminal (macOS, #544, #545): VoiceOver says what the program in a terminal prints, and reads the letter at its cursor. On Windows the app tells Narrator too, which says it only at times; #544 stays open. An app that announced output itself should stop. `Text.Typed` and `TypedKeys` (Experimental) let a terminal tell how much was typed, so that a name completed with Tab is read.
- a11y (#436, Experimental): `TextRun.Image` says where a picture is in a text; RichEditor tells screen readers where its pictures with alternative text are.
- a11y (Linux, #436): selecting across a picture in a text no longer crashes Orca.
- a11y (Linux, #468): Orca reads a link once in flat review and says it as a link. widget: a DocView task's check box is named after its task.
- widget (#432, documentation): a press that calls `Layer.Dismiss` is used up, also over an `Overlay`, and Escape never calls an `Overlay`'s `Dismiss`.
- apps/notes (#492): a new note's name follows its first line, instead of its first letter.

#### Editors, docking and screen readers
From a bug hunt.
- Find Next no longer sticks on a match inside a character cluster (a decomposed é, a skin-tone emoji) in CodeEditor, and Replace replaces it.
- Replace All and a formatter's many edits in a very long line no longer freeze the app when a language server is attached.
- One undo takes back a completion together with the import it added.
- Completion lists follow the language server's order and preselection, so Enter takes the item it meant.
- A slow Go to Definition, Find References, Rename or Quick Fix no longer acts on what you type or go to meanwhile.
- A late completion list or signature help no longer pops up after the keyboard has left the editor.
- Format Document with a formatter that reindents or changes line ends no longer throws the caret to the end of the block or opens closed folds.
- FromHTML keeps <br> and block boundaries inside <pre> and <code> as line breaks, so code lines are no longer joined.
- RichEditor keeps line breaks and indentation when pasting HTML with white-space: pre or pre-wrap (code copied from VS Code arrives as a code block).
- RichEditor replaces a picture with its alternative text where its paragraph becomes or joins a code block, instead of showing a stray character and not saving it; Tab over code lines no longer leaves one.
- RichEditor keeps headings of level 3 to 6 on one line (Shift+Enter splits them), as they are saved.
- WrapSelection with "*" or "_" (Italic) on bold text in TextArea and CodeEditor adds italic instead of removing the bold.
- RichEditor no longer stalls a screen reader's next tree for seconds after thousands of links are replaced.
- middle-click paste from a RichEditor gives other programs line breaks and pictures' alternative text, as Copy does.
- Screen readers no longer hear a stale position on a Panes or SplitView divider after another divider moved or the ratio changed.
- A floating dock panel's resize control takes the panel's new title for screen readers.
- Screen readers can now use code completion and hear which command palette result the arrow keys reach.
- A click or drag past the end of a line that mixes Hebrew or Arabic with Latin text goes to the end of the line, no longer to before its last word (TextField, TextArea, RichEditor, CodeEditor, RichText).
- A caret move by a screen reader scrolls it into view, calls OnSelect, updates the RichEditor toolbar, and Up and Down go from the new place.
- A screen reader or automation tool that sets a RichEditor's text no longer flattens the document, and stray picture characters and carriage returns are dropped from text it sends.
- Large text areas and rich text editors no longer lag while a screen reader is on.
- A selection in Hebrew or Arabic text shows in CodeEditor, and one that starts or ends inside such a word covers the right letters there and in RichText and the document views; so do a DiffView's changed words, find marks and wavy underlines.
- Left and Right follow the screen in Hebrew and Arabic paragraphs in TextField, TextArea and RichEditor.
- The caret stays next to what was just typed where text changes direction (numbers after Hebrew), and a click puts it at the edge of the letter clicked.
- Spaces typed at the end of Hebrew text, or of a line longer than the field, no longer take the caret out of view.
- The mark of a selected line break is at the end of a right-to-left line, no longer at its start.
- TextArea and CodeEditor scroll to where text is being composed with an input method.
- Text being composed with an input method is kept, committed, when the window loses the focus; it vanished at the next key.
- A click, Undo or an arrow key while composing leaves the composed text where it was written, no longer moving it to the caret's new place or over the selected word.
- One Undo takes back an input method's correction of a word.
- CodeEditor offers completions for text an input method commits.
- Select on a CodeEditor, TextArea or RichEditor that is not laid out yet (a new or background tab) scrolls to the caret once it is shown.
- CaretRect on a TextField, TextArea or RichEditor out of a window returns an empty rectangle instead of panicking.
- CodeEditor and DiffView highlighting, and the FindBar and terminal match counts, no longer stop for good when the window they were working in closes (a floating dock panel docked again).
- A terminal in a background or auto-hidden dock tab keeps taking its program's output and answering its queries, instead of stalling it until shown.
- Opening, closing or moving a dock panel no longer commits half typed IME text, closes completion lists or scrolls views in the panels that did not move.
- lspedit's Quick Fix menu, Rename prompt, symbol list and messages open in the window the editor is in (a floating dock panel), not in the one Attach was given.
- in a TextArea or RichEditor, Up and Down after Left, Right, Home or End go on from the caret's new column.
- Tab and IndentList in RichEditor no longer indent a list item deeper than Markdown can save, nor add an undo step when nothing changes.
- Enter while composing goes on with a list and leaves a heading, and takes no code completion.
- lspedit's refresh timers and the server restart after a crash no longer stop when the window the editor was first in closes.
- a TabBar narrower than one tab no longer jumps at every layout.
- RichEditor no longer turns pasted VS Code no-break spaces into no-break spaces in code.

#### Widgets
From two more rounds of the same hunt: rich editor, lists, tables, trees, popups, dialogs and forms, then dragging, charts, views, resizing and zoom.
- RichEditor: a format or link command that changes nothing no longer drops the redo history.
- RichEditor: Bold, Italic and the like no longer stay pressed after their shortcut in code.
- RichEditor: the link editor keeps a link's title and target when its address is left as it was.
- RichEditor: text selected right after a link is no longer offered that link.
- RichEditor: after Apply or Remove Link the keyboard is in the editor.
- RichEditor: code blocks and tables are left to right in right-to-left apps and with right-to-left text, as in CodeEditor.
- RichEditor: screen readers hear headings of level 4 to 6 by their level, not "Heading 3".
- RichEditor: Enter on a second empty last line of a table or HTML block leaves it.
- RichEditor: screen readers get a check box for each checklist item, saying whether it is ticked.
- RichEditor: Primary+Enter (Primary+Shift+Enter) ticks the checklist item with the caret.
- FindBar: Whole word finds words with non-ASCII letters, and no longer matches part of one.
- Forms: clicking a button right after editing a field with Validate now works the first time; the message no longer pushes the button away during the click.
- Slider: End and dragging to the end now reach Max when it is not a multiple of Step (they stopped one step short).
- SpinBox, TimePicker, Calendar and Tabs no longer race under a touchpad swipe, and a touchpad can now move a Slider that has a Step.
- SpinBox: Enter now also clicks a dialog's default button.
- SpinBox: a number still being composed when the focus moves is now taken as the value.
- SpinBox no longer shows "-0".
- TimePicker: in the hour that repeats when daylight saving time ends, stepping the minutes or seconds no longer jumps back an hour.
- Screen readers on Linux and Windows now follow the selection in a List with Row widgets and a GridView with Tile widgets.
- Screen readers on Linux and Windows say where a GridView tile is among all of them.
- In a List with section headers, the keyboard cursor no longer goes under the pinned header.
- New List.SetSelected (Experimental) selects several rows, for keeping a selection across a table sort.
- A table column can no longer be dragged so wide that its edge cannot be reached again.
- SelectedIndex on a List with a very large selection is much faster.
- TreeTable: Tab after an edit that re-sorts the tree opens the cell of the node just edited.
- Tree: Right on an open empty folder no longer selects the next item.
- New Tree.SetExpandedNodes (Experimental) makes "Expand All" fast on large trees.
- Opening a ComboBox with more than 500 items no longer replaces the text with item 500; the list holds every item.
- The ComboBox and suggestion list shows only the rows that fit beside the field, so it no longer covers the field or runs out of a low window.
- A password field with TextField.Suggest set no longer calls it or opens a list.
- Screen readers hear both the label and the choice of a labelled Dropdown, DatePicker or ColorButton (also with a Form label).
- A ColorPicker's colour field no longer keeps text that is no colour after it loses the keyboard or the picker is opened again.
- Left or Right in the menu of a MenuBar that was removed no longer panics.
- Context menus, popovers and button menus close when the widget they belong to is removed or hidden.
- A toast shown while a dialog is open is drawn above it and can be clicked.
- Clicking a toast, or the room beside one, no longer takes the keyboard from the field being typed in.
- Typing into a text field no longer runs menu or action shortcuts that are a character, such as "N" or "Space".
- A modal dialog closes an open popover, except one it was opened from, which stays below it.
- A click on a disabled row or the scroll bar of the command palette, or on a dialog's background, keeps the keyboard where it was.
- A toast with Content is announced by screen readers with its text.
- A screen reader's click on an open Dropdown no longer opens a second menu.
- A nil item in a menu is left out instead of panicking.
- The command palette highlights the best match that is enabled.
- Cell editors and rename fields: Cut, Copy and Paste from the context menu work instead of ending the edit, and the Menu key and Shift+F10 open the menu.
- Text being composed with an input method is no longer lost when a click elsewhere commits a cell edit, a rename or a SpinBox.
- A reorderable Tree no longer offers to move a folder into itself by dragging or Alt+Down.
- Calendar and DatePicker: with Max years back or Min far ahead, the month arrows, wheel and Page keys now go to the range instead of doing nothing.
- RichEditor: indenting a list no longer turns a table below it into plain text.
- A branching Wizard no longer finishes from a button that reads Next: the button and step list follow the choice on the page as it is made.
- A Wizard keeps the keyboard while a page's Work runs, so Escape cancels and Enter means Next again afterwards.
- Holding Enter no longer walks a Wizard through its pages or answers the next Dialog.
- Editors and Markdown views keep your place when the window is resized, zoomed or the font changes.
- A scrolled TabBar no longer jumps back to the selected tab when something else in the window changes or a background tab is closed.
- A right click on a TabBar tab opens the context menu.
- ScrollSync no longer puts the preview one block ahead of Hebrew or Arabic text.
- Open menus, pickers and completion lists follow a font, size or zoom change.
- Charts no longer keep closed windows in memory through a shared series.
- A live BarChart's tooltip shows the bar's new value.
- A picture that changed while it was loading no longer stays stale after Reload or ImageCache.Remove.
- Screen readers announce the change a DiffView steps to.
- Opening a DiffView at a given change scrolls to it.
- A DiffView keeps your place when the font size changes.
- A restored zoom below 100% is no longer raised to 100%.
- The copy key works when dragging between two windows of an app and with files from other programs, so a copy no longer becomes a move.
- window.DropEvent has Mods and ModsKnown (Experimental), the modifier keys held over the window.
- Swiping rows that can be dragged on a touch screen no longer leaves a drag that the next tap drops.
- Ctrl+drag (Command on macOS) of several selected items takes all of them.
- Reordering a list no longer reports a move to its drag's OnEnd.
- Tabs and tree folders spring open for every drag.
- Escape cancels a reorder or rubber band wherever the focus is.
- Swiping a reorderable list past its end on a touch screen no longer moves the row under the finger.

## 0.6.3 (2026-12-25)

Release notes: [release/v0.6.3-notes.md](release/v0.6.3-notes.md).

### Security
From an audit of the whole module. Nearly all of these are in earlier versions too, so please update.
- image/svg: the 16 MB limit on entity expansion holds for every way to write the DOCTYPE; a small file could take about 1 GB of memory. Entities with markup in them work in all of them.
- text/vt: replies no longer repeat names the terminal doesn't know, which could put text on the shell's command line. OSC 21 answers an unknown key with `unknown=` and the key in base64, as kitty does. `OSC 22 ; ?__current__` names only shapes that `Options.PointerShapeKnown` knows. XTGETTCAP and OSC 52 leave out what isn't valid.
- text/vt: `WorkingDir` no longer gives a network share as a directory of this machine. OSC 8 links whose URI has control, bidirectional or line-separating characters or invalid UTF-8 are not made into links.
- sys/assoc (Windows): `Open` percent-encodes quotes, spaces and a trailing backslash in URLs, and refuses control characters and quotes in paths, and a file without an extension when a program of the same name is beside it.
- sys/elevate (Windows): a `Start` that gives up keeps its pipe names until the helper has ended. On Linux the helper leaves the terminal of the program that started it, so Ctrl-C there no longer ends it in the middle of a command.
- net/download: a partial download is resumed only from the URL it came from (the query does not count), so partial files of earlier versions start over. `ToDir` never replaces a file or follows a link that appears while it downloads. Files of other users in shared folders such as /tmp are not used.
- net/ssh: `KnownHosts.Check` returns a `KeyMismatchError`, not a `KeyUnknownError`, when a host with recorded keys presents a key of a type not recorded for it. A connection whose server never re-keys ends before a packet number would repeat under the same keys.
- net/dtls: a server with `RequestClientCert` or `VerifyClientCertIfGiven` calls `VerifyPeerCertificate` with an empty list when the client sends no certificate, as crypto/tls does. The callback must check the length.
- net/netrc: a value may start with "#", a keyword without a value no longer takes the next entry's words, and a quoted value ends with its line at the latest, so no entry returns another one's credentials.
- archive/extract: a path of more than 255 names fails with `ErrTooMany`, folders that no entry names have a limit of their own, and the time for an entry no longer grows with the square of its depth. On Windows, symlinks with names that Windows does not keep as written are refused.
- app/update: a `Checker` no longer offers or installs a release older than the update that is installed and waits for a restart.
- app/update, app/build, net/download, net/doh, net/sse, net/websocket, web/pagemeta: a password in a URL no longer appears in error messages or the build log.
- app/instance: `XDG_RUNTIME_DIR` is used only when it belongs to the user and nobody else can write to it. A lock file that is a link is refused.
- net/lsp: `FindRoot` passes over a marker that another user put in a folder open to everyone, and `ServerConfig.Start` leaves relative folders out of the server's PATH. `Options.MaxItems` applies before a list is decoded, and many edits on one long line no longer take a minute.
- net/jsonrpc: `MaxQueuedBytes` also counts what each waiting request takes beside its text.
- widget/lspedit: on Windows a file URI from a server counts as local only when it names a path on a drive. A server's edit of an open file is also refused when it names the file through a link and "..".
- sys/thumbnail, widget (`ImageCache`): pictures are opened only when they are regular files; a named pipe no longer blocks the load.
- sys/notify (macOS): the text of a notification is no longer in the arguments of osascript, which other users can read.

### RadUI
- window (#556, Wayland): a window with `SessionOwnSize` that comes back maximized, fullscreen or tiled returns to the app's size when it leaves that state; on KDE it stayed as large as the screen. Found and fixed by RadTerm.
- window (#559, Wayland): on GNOME, opening a menu while another window's menu was open, or over one that had just closed, no longer ends the app.
- window (#560, Linux): a mouse button held when a drag starts, or when its window is minimized, hidden or loses a menu, is released for the app, and another program can use the pointer again. A drag always ends with a `DragEndEvent` on sway, also when a menu opens during it.
- window (#561, Wayland): `SetSize` is no longer undone by an older size from the compositor.
- window (#496): Ctrl and the "+" key of German, Nordic, Spanish and Portuguese keyboard layouts is Ctrl++ (`KeyEqual`); it was `KeyUnknown`, so zooming in did nothing.
- window (#552, X11): a program that runs for weeks no longer stops opening menus and windows when its 2 million resource ids are used up.
- platform/wayland (#551): menus, tooltips and dialogs closed before their first frame was shown no longer stay in memory.
- gfx/gpu (macOS): two or more windows that move at the same time no longer keep a processor core busy while they wait for the screen.
- gfx/gpu (Windows): opening a window while another App's window with the same `Renderer` draws no longer uses the graphics card from two threads at once, which Direct3D doesn't allow.
- gfx/gpu: after several very large frames in a row, the memory they needed is given back. All but one kept it until the `Renderer` was closed.

### RadLib
- text/vt (#528): a drag no longer costs a line of output when the prompt and the typed line exactly fill their last row in zsh or bash.
- text/vt (#568): a wrapped line of output is no longer cut in two in the history when bash 5.3 clears the screen for a new size and `OSC 133 ; A` comes before its prompt. Found and fixed by RadTerm.
- text/vt (#576): pictures that a program sends over the kitty protocol with each chunk padded, as chafa does, are shown.
- sys/notify (#553, Linux): after the notification server restarts, `Send` and `Withdraw` no longer touch other programs' notifications, and the old ones are reported closed.
- sys/fswatch (#562, Windows): a watcher no longer keeps an entry for every watched folder that was deleted.

## 0.6.2 (2026-12-25)

Release notes: [release/v0.6.2-notes.md](release/v0.6.2-notes.md).

### RadLib
- app/pack (#535): an AppImage's process is named after its program, not "AppRun". `os.Args[0]` is now the program's path inside the image, and `$ARGV0` has what was typed; the window class, accessibility name and cli name that radgo takes from it by default are the program's name now. An AppImage needs `/bin/sh`.
- app/build (#536): a .flatpak made with NoSandbox has the software catalogue (version and release notes) where appstreamcli and its compose plugin are installed.
- app/build: `Licenses` finds Go's license with a Go from Homebrew, MacPorts, Debian or Ubuntu; it failed with "no Go LICENSE in GOROOT".
- app/pack (#537): AppImages are a few percent smaller, and take longer to write.
- text/vt (#495): a picture that a program names on a network mount whose server is gone no longer hangs the terminal. `Write` waits for a file for one second at most.
- font/sysfont (#534): `Match` and `Index.Match` no longer choose a condensed or expanded face, such as Arial Narrow for Arial, where the family has one of normal width.
- cad/dwg, cad/dxf (531): a comma in the name of a layer, linetype, text style or sheet becomes an underscore, as AutoCAD does not allow it there. `Write` of cad/dwg now does the same with the other characters that are not allowed (`<>/\":;?*|=` and the backquote) and drops spaces around a name, as cad/dxf did already.
- cad/cleanup (539): `ArcsFromSegments` makes a full circle only of a run that goes round. A corner rounded in steps so small that its ends are nearer than `Tolerance` became a circle; it is a short arc now.
- cad/dwg (543): `Read` takes large files, of about 8 MB and more, which it refused as malformed.
- cad/render (#529): a bold or italic text style that names the regular face's font file, as times.ttf, is drawn bold or italic where that file is installed.

## 0.6.1 (2026-12-25)

Release notes: [release/v0.6.1-notes.md](release/v0.6.1-notes.md).

### RadUI
- widget (#317, Windows): Narrator no longer says "new line" after each letter in a text field that had the focus when the window opened. A main loop of the app's own should call `Root.Step(nil)` for each new window before the next poll, as `Run` now does (see `StartAccess`).
- text (#530): a program holds each font file in memory once, not once per theme, and uses the system's own straight from disk: about 150 MB less for the first theme on Windows, and as much again for each further one.
- window (#524, macOS): without the graphics card a window draws only what changed, and a scrolled view moves its pixels, as on Linux: `Window.PreviousFrame` was always nil there. An app that changes something without saying so (`Invalidate`, or its own damage) can now show old pixels there too, as it already could on Linux and Windows; the full redraw had hidden that.

### RadLib
- text/vt (#513): after Ctrl+L the prompt has its mark again when the shell sends `OSC 133 ; A` before its prompt and not in it, so `Prompt` and `InputStart` find it.
- text/vt (#521): bash 5.3 with `OSC 133 ; A` in its prompt no longer leaves a copy of a typed line taller than the window in the history, with a mark of its own, each time it draws it again.
- sys/term/progress (#523): resizing the window of a busy computer no longer erases a line above the bars. Writer lines and finished bars wait until the size has settled, for up to three seconds.
- font/sysfont (#525, Windows): `Scan` finds the fonts that app packages share, such as the Cascadia Code that comes with Windows Terminal, and others that the registry lists outside the font folders, so that they can be asked for by name. The default monospace font does not change.

## 0.6.0 (2026-12-25)

Release notes: [release/v0.6.0-notes.md](release/v0.6.0-notes.md).

### RadLib
- text/vt (#360): the text of kitty's text sizing protocol (`OSC 66`) is shown, at the normal size. It was lost before. Programs that ask are still told that other sizes are not supported, also those that ask with `w=1`, as libvaxis and OpenTUI do.
- text/vt (#360, Experimental): text of other sizes, kitty's text sizing protocol (OSC 66), for front ends that set `Options.TextSizing` and draw what `Screen.SizedText` returns. Without the option such text shows at the normal size.
- text/vt (#333): new, Experimental `PromptMark.Out` says where a command's output starts (the OSC 133 C mark), also when it starts with blank lines.
- media/vorbis (#234, new, Experimental): decode Vorbis from .ogg files and from tracks of media/ogg and media/matroska (WebM). The whole format, files play without gaps, seeking is exact to the sample, damaged files go on after the damage, and `Options.Chained` follows radio streams from song to song. sys/sound plays it like the other decoders.
- font/sysfont, font/sfnt (#292): `Scan` and `ReadInfo` say whether a font is monospaced, has colour glyphs or is variable, and the weights a variable font can be drawn at: new, Experimental `Info.Monospaced`, `Color`, `Variable`, `MinWeight` and `MaxWeight`. **Behaviour change**: `Match` and `Index` count a variable font at every weight of its axis, so 700 picks it over a static SemiBold of the family; a static face that has the weight by itself still comes first. Draw the font they return at the weight asked for, with `sfnt.Font.Instance`, or set `MinWeight` and `MaxWeight` to 0 to match as before. Scanning takes a few percent longer.
- net/lsp (#97, Experimental): pull diagnostics (`Document.PullDiagnostics`, and with `Options.PullDiagnostics` one `OnDiagnostics` for pushed and pulled ones), inlay hints, folding ranges, code lenses, document and workspace symbols, and completion snippets: `Options.Snippets`, off by default, and `ParseSnippet`.
- text/vt (#361): left and right margins, `CSI ? 69 h` (DECLRMM) and `CSI Pl ; Pr s` (DECSLRM), which were ignored. Text wraps, and lines and columns are inserted, deleted and scrolled between them, as in xterm. New are the sequences that move columns: DECIC, DECDC, DECBI, DECFI, SL and SR. The answer to `CSI c` now names feature 21, by which newer versions of tmux know that they can scroll a pane beside others without drawing it again.
- text/vt (#362): iTerm2's inline images (`OSC 1337 ; File=`, also in parts) are decoded and placed, for front ends that draw `Screen.Images` (widget/terminal does not): PNG, JPEG, the first picture of a GIF, and uncompressed TIFF. This is the form that `imgcat` and `chafa -f iterm` send.
- app/build (#404): AppSpec.Programs ships further programs in every package; AppSpec.Files go into every package; AppSpec.Artifacts releases your own steps' files. MacZip, FlatpakBundle (also without flatpak-builder), CodeSign (codesign and notarytool), ExeOptions.SignWindows, MacAppOptions.Sign and .Executable, .zsync files, Release.KeepExisting.
- app/build (#404, changes to an experimental API): ForgejoRelease is Release and also publishes to GitHub; windows/arm64 is a default target; the AppImage runtime is a pinned release with built-in SHA-256 sums; Flatpaks default to runtime 26.08; Publish refuses a tag made from an untagged version.
- app/build (#404, fix): Windows programs that are not App.Terminal open no console window.
- app/pack (#404): App.LinuxFiles, Programs, SVGIcon, GenericName, DesktopKeys and Actions.
- media/opus (#100, new, Experimental): decode Opus (RFC 6716 and 8251) from .opus files, from tracks of media/matroska and media/mp4, and packet by packet for programs that receive it over a network. Speech, music and up to 8 channels. It seeks to the exact position, leaves no gaps between .opus files and continues the sound over lost packets.
- math/geom (#87): new, Experimental `CubicBez.IntersectCubic(d, overlapTol)` returns every point where two cubic Béziers meet, each once, decided in exact arithmetic, and reports when the curves share a piece. `overlapTol` only lets rounded parts of one curve count as shared; near misses are not hits (use `CubicBez.Nearest` for ends that should lie on the other curve).
- media/ogg (#234): new `Reader.Headless` returns how many streams were left out because their first page is damaged or missing.
- text/vt (#382): `WordAt`, and so a double click in the terminal widget, selects the whole of a word that wrapped onto other rows. Its two positions can be on different lines now.
- cad/dwg (#11, Experimental): `Write` can make R2004 (AC1018) files, with the true colours of entities and layers, when `Options.Version` is the new `R2004`; `Read` finds the version itself, and `MaxFileSize` also limits what a file's compressed pages hold. What the ODA specification leaves open or gets wrong follows four drawings that AutoCAD 2004 saved as R2004, and `Read` has read them all; AutoCAD 2004 opens the files it writes. Polylines are LWPOLYLINE in it. R2000 stays the default, and its files are the same byte for byte but for aligned text (see 0.5.2).
- cad/dwg (#11, Experimental): `Read` takes LWPOLYLINE, the form AutoCAD gives polylines, in R2000 and R2004 files, with bulges, one width and the closed flag. One with an elevation, a thickness or widths that change is `ErrUnsupported`.
- cad/dwg (#11, Experimental): `Read` takes object map sections a little over the 2,032 bytes that the specification allows. AutoCAD 2004 writes some of 2,033 in a drawing of about 3,000 entities, which was refused as malformed.
- cad/dwg (#11, Experimental): `Read` takes drawings of AutoCAD 2007, 2010, 2013 and 2018 (AC1021, AC1024, AC1027, AC1032) besides those of 2000 and 2004. Tried on 101 public drawings that AutoCAD saved: what `Read` knows in them is the same as in the 58 DXF files beside them, but for the extents and a few small things that `PROVENANCE.md` lists. 64 of the 101 hold something that needs `SkipUnsupported` or `Expand`. A spline stored as fit points only is read with `SkipUnsupported` or `Expand`, as the curve through them.
- cad/dwg (#11, Experimental): `ReadOptions.SkipUnsupported` makes `Read` leave out the model space entities that the drawing model cannot hold (INSERT, MTEXT, dimensions and so on) instead of returning `ErrUnsupported`, and `ReadOptions.Skipped` counts them by type. A damaged file is still `ErrFormat`. Known entities at a height or in another plane then read as seen from above, as cad/dxf's `Read` does: mirrored ones where CAD programs draw them, circles in a tilted plane as ellipses. Polylines whose width changes (with a `LineWidth` of 0), hatches with a pattern, gradient or source objects (as solid ones) and text drawn backwards (as plain text) are kept too. Code that makes a `ReadOptions` without field names must change.
- cad/dwg (#11, Experimental): OLE frames and proxy entities in model space are `ErrUnsupported`, as documented. They were `ErrFormat`.
- cad/dxf (#385, Experimental): new `ReadOptions.Expand`. `Read` then also takes what CAD programs keep in blocks and in entity types that `cad/drawing` doesn't model, and gives it as the entities that it does: inserts (scaled, turned, mirrored, in arrays, nested, with their attributes and the ByBlock and layer 0 rules), dimensions, tables, multiline text, old polylines, leaders, solids, faces, points, and solid hatches bounded by lines and arcs. Hatches with a pattern, which read as solid without it, are left out. New `ReadOptions.Skipped` tells how many entities of which type were left out. Without the two, `Read` gives what it gave before.
- cad/dwg (#11, Experimental): `Read` takes R2000 and R2004 files that newer AutoCAD versions saved: deleted or missing table entries, relative handles, implied links, plot style handles, pictures in entities, colours of a colour book, text that ends with a zero byte, and normals a rounding error away from 0,0,1. A vertical text style is kept and a shape file is not taken for a text style; it was the other way round.
- doc/docx (#95; the new API is Experimental), **behaviour change**: `Write` writes a run's `TextBox` as a text box, in the body, headers and footers; it wrote the content as ordinary paragraphs, which `Text` and `Markdown` of the file read back included, and no longer do (use `TextOptions.TextBoxes`). `Read` gives a picture inside a text box as a run in `TextBox.Blocks` only; it was also an image run of the paragraph that holds the box. `Markdown` still shows it. New `TextBox.Width`, `Height`, `Float` (`FloatPosition`, with `Origin`, `HAlign`, `VAlign` and `Wrap`), `Fill` and `Outline`, which `Read` fills; new `Comment.Parent` (replies) and `Comment.Done` (resolved), read and written; new `Section.Columns` (`Columns`, with `Space` or `NoSpace` for the gap between equal ones, and `Column`) and `Section.Borders` (`PageBorders`, `Border`), read and written, so a file with columns or page borders keeps them when written again.
- doc/xlsx (#95; the new API is Experimental): `AddConditionalFormat` writes icon sets (`RuleIconSet`, `IconSet` with its `IconStop`s) and the rules on text (`RuleContainsText`, `RuleNotContainsText`, `RuleBeginsWith`, `RuleEndsWith`), `RuleTop10`, `RuleAboveAverage`, `RuleDuplicateValues`, `RuleUniqueValues`, blanks, errors and dates (`RuleTimePeriod`, `TimePeriod`); it refused these before. `ConditionalFormats` reads their settings into the new fields of `Rule`. Threaded comments, with replies and the resolved state, are written by the new `SheetWriter.AddThread` and read by `Sheet.Threads` (`Thread`, `Post`). A `CellImage` given to `WriteRow` is a picture in the cell, as Excel 365's "Place in Cell" (other programs show `#VALUE!`), read by `Sheet.CellImages`.
- doc/odf (#95; the new API is Experimental), **behaviour change**: spreadsheet cells have `Cell.Style` (`CellStyle`: font, size, colours, alignment, wrapping, border), read and written. Text documents have comments (annotations, with their ranges), headers and footers, read and written: `ReadText` now gives `Document.Comments` with the marker runs, and `Document.Section` when the page has a header or footer; `WriteText` writes them, where it dropped them before. `WriteFlatText` and `Spreadsheet.WriteFlat` write the flat XML forms (.fodt, .fods).
- sys/service (#98, Experimental): on macOS `Config.Listen` now has launchd open the sockets, and `InheritedSockets` returns them. On Windows User scope now works, as a Task Scheduler task that starts at logon and needs no administrator (it returned `ErrUnsupported` before): `Stop` and `Reload` reach a program that calls `Run` from the same logon session; it is not restarted when it fails, and takes no `Env` or `Listen`. New `RegisterBundled`, `UnregisterBundled`, `QueryBundled` and `OpenLoginItems` handle agents and daemons inside a signed app bundle (SMAppService, macOS 13 and later), not yet tried with a signed app.
- sys/win32 (#279, Experimental): new `DwmExtendFrameIntoClientArea` with `Margins`, `DwmSetClientAlpha`, `DWMWA_SYSTEMBACKDROP_TYPE` and the `DWMSBT_` constants.
- media/opus (#100): the sound after a lost packet, or after an empty frame inside a packet, could be several times too loud for up to a quarter of a second. `Length` is right for Ogg files that were cut at the start and for Matroska tracks that begin later than the file.
- media/mp4 (#441): sound is written with its sample rate as the timescale. A file copied from a Matroska file with nanosecond timestamps played as silence in ffmpeg.
- app/build (#421): two `Checksums` steps, or two `Archive` steps that write the same file, are refused. One overwrote the other without a word. With `App`, list extra files in `AppSpec.Artifacts`.
- app/build (#404): `Builder.Licenses`, new, collects the licence notices of everything linked into the programs, and Go's, into one folder.
- media/opus (#100): music in packets of 2.5 or 5 ms no longer gets far too loud when several packets are lost shortly after each other.
- app/build, app/pack (#404): a folder can be listed in `AppSpec.Files`, `ArchiveOptions.Files`, `App.LinuxFiles` and `App.Resources`. **Behaviour change**: `Archive` refuses two different files with one name.
- text/vt (#380): `ESC c` and kitty's delete commands end a half-sent image.
- text/vt (#379): kitty's shared memory images work with "/name" and with mpv's `m=1`. All failures to read an image file give the same reply.
- cad/dwg (#11, Experimental): new `ReadOptions.Expand`, the twin of cad/dxf's, for all versions that `Read` takes: inserts with their attributes, dimensions, tables, multiline text, old polylines, leaders, solids, faces, points, and solid hatches bounded by lines and arcs come as the entities that `cad/drawing` has. It includes `SkipUnsupported`; `Skipped` counts what is still left out.
- cad/dwg (#11, Experimental): `Read` goes by the code page of an R2000 or R2004 file for Central European (1250) and Cyrillic (1251) text. It took all text as Western (1252).
- cad/dwg (#11, Experimental): `Write` can make drawings of AutoCAD 2007, 2010, 2013 and 2018 too, with Unicode strings and true colours, when `Options.Version` is the new `R2007`, `R2010`, `R2013` or `R2018`; `ParseVersion` takes their names. **They have not yet been opened in AutoCAD**: none newer than 2004 was at hand. They follow 97 drawings that AutoCAD saved, and `PROVENANCE.md` lists what is still different. R2000 stays the default.
- cad/render (#445, new, Experimental): draws a DXF or DWG drawing, or one of its sheets, on any `gfx.Canvas`, as a PNG (`Image`) or an SVG (`WriteSVG`), and in a PDF through radui/gfx/pdfcanvas. It follows layers, colours, lineweights, dashes and sheets; text is drawn in an installed or similar font. Hatch patterns, pictures and a file's own linetype scale are not drawn. Read the file with `ReadOptions.Expand`, or blocks and dimensions are missing. `Fit` gives a `View` to pan and zoom.
- app/build (#479): `Licenses` keeps a dependency's license files under go.work and vendor/.
- app/build (#479): two steps that would write one file are refused; `Publish` refuses two files of one name and uploads SHA256SUMS and signatures last.
- app/build, app/pack (#479): spaces in .zsync URLs, programs below bin/ in AppImages, a changed `RuntimeURL`, relative `App.Icons`, and metainfo without a date.
- doc/odf (#95): comment replies (`docx.Comment.Parent`) and resolved comments (`Done`) are written and read, as LibreOffice's extension attributes; a reply no run marks was dropped.
- net/lsp: `Document.InlayHints` works in files with more than `Options.MaxItems` hints when the server answers for the whole file, as gopls does.
- sys/win32: new `QueueStatus`, which tells what kinds of messages wait for the calling thread, with `QS_TOUCH` and `QS_POINTER`. Also new are `GetKeyboardLayout`, `ToUnicodeEx` with `TOUNICODE_KEEP_STATE`, and `GetPixel`.
- image/tiff (#144): pages whose JPEG strips or tiles are valid but fail in Go's image/jpeg now decode, as in doc/pdf: progressive ones with restart markers and 4:2:0 or 4:2:2 chroma, sequential ones like that with a scan for each component, and some with a component sampled 2 where another is sampled 4. They gave `ErrFormat`. The pixels of a strip or tile now also count against the page's work bound for each scan after the 16th, so a small file with thousands of scans is `ErrTooLarge` where it could take minutes.
- app/build (#486): the files that the packaging steps write have only ASCII letters, digits and . _ + - in their names ("My Pad" gives My-Pad-1.0.0-…), because release servers change other characters and checksum and update files then named files that were not there. Change download links and zsync patterns to match: an installed AppImage goes on looking for the old name.
- app/build (#421): `Checksums` takes a `*ChecksumsOptions` before the steps (pass nil for the same as before). `File` names the file, so that a build can have several.
- app/build (#486): `Publish` refuses a checksum file that lists a name with a folder in it (on GitHub, also a space), and fails when the server stores an upload under another name.
- sys/dirs: `Compare` tells whether two paths name one folder, or one lies inside the other: links are followed, letter case is judged by the disk, and it works for paths that do not exist yet. Experimental (#408).
- sys/proc: `StartDetached` starts a program that outlives this one, and reports an exit with an error in its first seconds (`DetachOptions.Wait`, `DefaultDetachWait` 2 s; `NoWait` to not watch). Experimental (#409).
- sys/tray: `Options.OnMenu` tells when the tray's menu opens and closes (#410), `Tray.CloseMenu` closes it on Windows and macOS (panels on Linux have no call for it), and `SetMenu` changes an open menu in place when the number and kind of its items stay the same (#422). On macOS `SetMenu` may be called from any goroutine. Experimental.
- app/build (#404), change to an experimental API: `DefaultAppImageRuntimeURL`, `DefaultFlatpakRuntimeVersion` and `DefaultFlatpakRuntimeRepo` are functions now, since what they name changes with time.
- app/pack (#404), **behaviour change**: Flatpaks are built on runtime 26.08 by default, instead of 24.08.
- app/pack (#404): a `DesktopAction` needs a `Name` and an `ID` of its own of letters, digits and "-". The fields new in 0.6 are Experimental.
- app/build (#404): now Stable, under the compatibility promise from 0.6.0, except `ExeOptions.SignWindows` and publishing to GitHub, which stay Experimental.
- net/lsp (#97): `Apply` keeps marks, folds and the cursor in the unchanged lines of an edit over several lines, not only of one that replaces most of the text.

### RadUI
- window (#281, Experimental): new `SuspendEvent` and `Window.Suspended` say when nothing of a window can be seen, so that an app can stop animations, blinking and polling and start them again later. Wayland reports what the compositor marks suspended, macOS the window's occlusion state, X11 `_NET_WM_STATE_HIDDEN` (minimized) and Windows minimized windows only; there covered windows, other desktops and a locked screen are not reported. `Window.State` is as before, and package widget passes the event to `Root.OnEvent`. Tried on KDE Plasma, macOS 27 and Windows 11.
- window, widget (#282): an app can scroll on after the fingers leave a touchpad (kinetic scrolling). New, Experimental `ScrollEvent.Time` (only good for differences), `End` (the fingers left) and `Momentum` (macOS scrolls on by itself). `End` comes on Wayland, on X11 with the libinput driver and on macOS; Windows does not say when the fingers leave, and a wheel has no end. It has no `DX` and `DY` as a rule, so code that steps by their sign should check for zero. Widgets get the new `widget.PointerScrollEnd` and, on `widget.PointerEvent`, `Time` and `Momentum`; RadUI's own widgets do nothing for the end. Tried with a Mac's touchpad; on Linux checked against a fake Wayland compositor and made-up XInput events only.
- window (#283, Experimental): a `Cursor` for every CSS cursor shape (help, context menu, progress, cell, vertical text, alias, copy, no-drop, grab, grabbing, all-scroll, column and row resize, the one-sided resize arrows, zoom in and out), and `CursorByName` for the CSS names that programs give with OSC 22. Where a platform lacks a shape it shows a near one.
- window (#283, Wayland): on desktops that do not draw the pointer shapes themselves (no `cursor-shape-v1`), cursors now come from the user's XCursor theme (`XCURSOR_THEME`, `XCURSOR_SIZE`), where RadUI drew its own arrow for every shape; the arrow is left for a theme that has nothing. Checked against a fake compositor only. `sys/win32` gains `IDC_HELP`.
- window (#280, Experimental): `Options.Maximized` opens a window maximized, on every platform and without showing it at its normal size first (X11 leaves that to the window manager). `App.OpenSession` and `Options.SessionName` have the desktop remember an app's windows (`Options.SessionOwnSize` keeps the size to the app), on Wayland compositors with `xdg-session-management-v1`; elsewhere the error is `ErrNoSessions`. On Wayland a window no longer opens larger than the compositor suggests (`configure_bounds`), and one that was maximized, fullscreen or tiled goes back to its size when the compositor leaves that to the app, where it kept the large one before.
- window (#279, Experimental, Wayland): new `Window.SetTranslucent` and `Translucent` change `Options.Translucent` while the window is open, also with the GPU renderer. An opaque window is now marked as such, so the desktop needn't draw what it hides: with `SetTranslucent(false)`, with a Renderer and no `Translucent`, and otherwise while the CPU renderer finds no see-through pixel in the frames. `SetTranslucent` reports whether the platform can show what is behind a window: on X11 it can't, and there both are false. Redrawing a window over another one took KWin 20 ms a frame and not 34, and Weston 2.6 and not 3.9, both drawing without a graphics card. New `Window.SetBlur` blurs what is behind a translucent window on desktops that can (`ext-background-effect-v1`, or KDE's own protocol). platform/wayland: new `Surface.SetOpaqueRegion`.
- window, widget (#284, Experimental): new `Window.RequestClipboard` and `Root.RequestClipboard` read the clipboard or the primary selection without stopping the window on Linux; the answer comes as a `ClipboardEvent` or to a callback. An owner that keeps sending has all the time it needs, where `Clipboard` gives up after 2 seconds on Wayland; the limit is on the time without progress, 10 seconds or `ClipboardRequest.Stall`. `CancelClipboard` ends a read. On Windows and macOS the data is read during the call. Tried on KDE Plasma, macOS 27 and Windows 11.
- text (#267): italic of a font family that has none, such as GNOME's Cantarell, is now a slanted drawing of the upright face instead of upright, in widgets and PDF export; new, Experimental `Font.SyntheticSlant`. An upright font with an `ital` or `slnt` axis uses the axis, `slnt` at -14 degrees at most.
- window, widget (#277): new, Experimental `KeyEvent.Layout` (`KeyLayout`) says what a key means on the active layout, for programs such as terminals: the key in its place on a US keyboard, the characters it types plain, with Shift and with the modifiers held now, also when Alt or Ctrl makes it a shortcut, and the modifiers the layout used up for that. On Wayland, X11, Windows and macOS.
- widget/terminal (#277): keys on layouts other than US are sent as other terminals send them. Alt with a letter that US keyboards do not have works (Alt+à in French, Alt with Cyrillic letters), Alt+Shift+digit gives the layout's character, Ctrl with a Cyrillic letter the control code of its place on the keyboard, and the kitty keyboard protocol gets the layout's key with the shifted and US ones beside it. Checked on Linux only.
- widget (#334): with Num Lock off the keypad's digits and decimal key work as Home, End, the arrows, Page Up, Page Down, Insert and Delete in text fields, editors, lists, tables, trees, menus, sliders and scroll views; with Num Lock on Shift does the same. They did nothing. `KeyEvent.Key` stays `KeyKP7` and so on, and shortcuts on those keys win: a press that nothing used is sent again as the navigation key, so `Root.OnKey` and a widget of your own can see it twice. New, Experimental `KeyEvent.NavKey` in `window` and `widget`, for a widget that uses every key it gets.
- window (X11, #353): keys are looked up with the XKB keyboard map (key types, groups and the modifiers each type uses up) where the server has XKEYBOARD, so Shift and a keypad digit with Num Lock off types the digit on `fr oss` and other layouts, and keys with a different number of levels in two layouts type the right characters. A layout changed while the app runs (`setxkbmap`) is now read: the server sent no MappingNotify for it. Ctrl, Alt or Super no longer stop text where the key types something else with them. Without XKB the core mapping is used as before.
- window (Linux, #388): Ctrl+C and all other shortcuts with letters work on Russian, Greek, Hebrew, Hindi and other non-Latin layouts. `KeyEvent.Key` of a key that types another script is the one it has in the user's Latin layout, so shortcuts stay on the same keys with AZERTY or Dvorak beside it, or else that of its place on a US keyboard, as on macOS. It was `KeyUnknown`.
- window (#278, Experimental): `Options.PreferSystemTitleBar` has an app with `CustomTitleBar` draw its title bar only where the desktop draws none for it (GNOME on Wayland). `Options.Undecorated` and `Window.SetDecorated` take the title bar and border away, also while the window is open; `Window.Decorated` reports it. `Window.CustomTitleBar` now says whether the app has to draw the bar at the moment, and a new `TitleBarEvent` when that changes.
- widget (#278): `TitleBar` turns into an ordinary row, and back, when the title bar comes from the desktop or goes away while the window is open.
- a11y, widget (macOS, #272): VoiceOver goes on past the last row in view of a list whose rows are widgets (`List.Row`), and VO-End and VO-Home reach the last and first row of any list, which is shown to it as a table of one column, still called a list.
- apps/notes (#404): Notes shows its own icon when run as an AppImage on Wayland.
- widget/terminal (#360): new, Experimental `Options.TextSizing` draws text of other sizes, such as headings and superscripts, that programs send with kitty's text sizing protocol. Off by default.
- widget/print (#171, macOS, Experimental), **behaviour change**: the print panel shows a preview of the pages, which follows the paper and the orientation for a `Widget`. The document is therefore made before the panel opens: `PDF` reads all of its document first, and a PDF that cannot be printed is an error before the panel comes up; `Widget` lays its content out once for each paper the user tries. No preview without a parent window.
- widget/dock (#96, Experimental): a floating window holds splits; every Dock keeps to its MaxDepth, MaxNodes and MaxFloats limits, moves and floats included. `Options.Floating` replaces `Options.NoFloat`: `FloatNone` keeps panels docked, and `FloatWindowsOrInside` floats them inside the window where there are no windows of their own. `Options.Documents` shows documents as panels in the center. `Options.AutoHide` hides panels in strips at the sides. `dock.Link` (`Options.Link`) lets panels move between the docks of an app's windows.
- widget (#96, Experimental): new `FocusWithinWatcher` for widgets that need to know when the focus enters or leaves them, and `Root.AfterClose`.
- window, widget (#96, macOS, Experimental): `window.Options.Sheet` and `widget.Root.DialogSheets` show dialogs as macOS sheets. Off by default.
- widget (#97), **visible change** in snippet mode only: new, Experimental snippets with tab stops in `CodeEditor`. `InsertSnippet` takes an already parsed `Snippet` (stops, mirrors, nested placeholders, choices) and boxes the stops; Tab and Shift+Tab move between them, typing in one changes its mirrors in the same undo step, and Escape, the last stop, the caret leaving the snippet or an unrelated edit end it. `CompletionItem` has a new `Snippet` field, `SnippetActive` and `EndSnippet` report and end the mode. Code that makes a `CompletionItem` without field names must change.
- widget (#97): `CodeEditor` folds code. `SetFoldRanges` puts a column of chevrons in the gutter; `Fold`, `Unfold`, `ToggleFold`, `FoldAll`, `UnfoldAll`, `Folded`, `SetFolded` and Ctrl+Shift+[ and ] (Command on macOS) close and open them, a closed one shows "…", and the caret is never hidden. `SetInlayHints` shows dimmed text inside lines that is not part of the text, and `SetCodeLenses` clickable text above a line. The new types (`FoldRange`, `FoldKind`, `InlayHint`, `CodeLens`) and methods are Experimental.
- widget/lspedit (#97, Experimental): folding, inlay hints and code lenses (hints and lenses off until `Options` turns them on), snippet completions, pulled diagnostics and Go to Symbol in File (Primary+Shift+O). `Workspace` and `Servers` now tell their server that snippets are taken and diagnostics pulled. `widget.CommandPalette` gains `Placeholder` and `net/lsp` gains `Client.PullsDiagnostics`.
- widget, a11y (#300), **behaviour change** for screen readers and for tests that look nodes up: a list in a `DocView` or `MarkdownView` is a list of list items. An item and its first paragraph are one node (`a11y.RoleListItem`) that reads "bullet, first item" in one stop, where the bullet or number was a stop of its own, so `"first item"` is now found as `"• first item"`. Its links, a nested list and further blocks are under it, and a task's checkbox stays a node of its own. Windows gives list items their place in the list (PositionInSet, SizeOfSet, from `Node.Row` and `Rows`, so those of a `List` too) and serves their text; Linux sends `posinset` and `setsize`, and calls a list with no focus and nothing to pick a list, not a list box. Heard with Orca and VoiceOver, not yet with Narrator.
- a11y (#262): new, Experimental `Adapter.Done` returns a channel that is closed by `Close` and, on Linux, when the accessibility bus goes away, which a program could not tell before. After that `Active` is false, so apps built with widgets stop building trees; `Update`, `Remove` and `Announce` do nothing, and the adapter does not reconnect. A message of over 1 MiB from the bus, such as a very long text set by an assistive technology, no longer stops the adapter from answering: the call gets an error.
- radui/text (#315): on macOS, Chinese is drawn with PingFang where the Mac has downloaded it, instead of Hiragino Sans GB and Heiti TC. Behind another font it leaves symbols to their fonts and makes no line taller.
- window (#279, Experimental): `Options.Translucent`, `Window.SetTranslucent` and `Window.SetBlur` now work on macOS and Windows too. macOS blurs with its material for the area under a window, also while the window is inactive, and a translucent window without blur has no shadow there. Windows blurs with acrylic from Windows 11 22H2 on, and shows a plain colour instead while the window is inactive or battery saver is on. An app that already set `Translucent` becomes see-through there wherever it leaves its background partly transparent.
- window (#283, macOS), **behaviour change**: `CursorMove` shows macOS's four-way arrow, not an open hand, and `CursorWait` the arrow with the beach ball, not the plain arrow. `CursorHelp`, `CursorProgress`, `CursorAllScroll` and `CursorCell` show macOS's own cursors as well.
- widget/dock (#96): a linked Dock taken out of its window gives the panels it borrowed back and leaves its Link, so none is left in a Dock nobody sees.
- gfx/gpu (#263, Experimental): the GPU renderer works on Windows, with Direct3D 11, for apps that turn it on. Popups are drawn by the CPU there.
- window (Windows, #400): frames follow the compositor's clock instead of a timer, so animations run at the screen's full rate, also after a window moved to another screen. While a window is resized each size is drawn at once, so the content keeps up with the edge.
- platform/wayland (Experimental): new `Conn.Sync`, which tells by a callback when the compositor has processed the requests sent so far. (#278)
- widget: F10 opens the first menu of a MenuBar drawn in the window, and closes it. (#462)
- widget: a sideways scroll no longer moves a text field's or combo box's suggestion list, and touchpad scrolls move it by the distance scrolled. (#394)
- widget/terminal: the pointer over a View takes the shape the program asks for with OSC 22. text/vt: the main and the alternate screen each have a shape of their own. (#393)
- window: on Wayland a drop no longer stops the window while the other program sends its data; it may now take as long as it keeps sending. `DropEvent.Released` comes with every accepted drop there. (#392)
- widget, terminal: pasting into text fields, editors and the terminal no longer stops the window on Linux while another program sends the text; what is typed meanwhile follows the paste, after at most 2 seconds. `Paste` of TextArea, CodeEditor and RichEditor can return before the text is in. (#391)
- widget/lspedit (#483): code lenses, inlay hints and semantic colours follow folding and a changing view height, and lines hidden in closed folds are not asked about.
- widget/lspedit: a snippet's `TM_CURRENT_LINE` and `TM_CURRENT_WORD` no longer put half a character into the file when the line or word is over 4096 bytes.
- widget (#432): a Dropdown cuts a choice too wide for it with an ellipsis before the arrow. Typing in a Dropdown goes to the next option that starts with what was typed, closed and open.
- gfx/gpu (#263): the graphics card draws windows on macOS too, through Metal, on Macs with Apple silicon, when the app sets `Options.Renderer`. Intel Macs keep the CPU renderer.
- window (#450): on macOS 14 and later frames are drawn at the screen's refresh rate; animations ran at about 50 frames a second on a 60 Hz screen.
- gfx/gpu, widget/dock (Experimental): `gpu.Renderer` (macOS, Windows) and `dock.Options` can no longer be compared with `==` or used as map keys.
- window (#406, macOS), **behaviour change**: Quit from the Dock menu and the app switcher, AppleScript's "quit app", and logging out, restarting or shutting down now send a `QuitEvent` and a `CloseEvent` per window, as Quit in the app menu does, instead of ending the process at once. So a program can save first. The process still ends by itself when, 10 seconds after it handled the event, it shows no window and has not left its loop.
- widget (#407): `NewDialogRoot` and `App.DialogRoot` show messages, questions and one-line prompts (`Alert`, `Confirm`, `Prompt`, `ShowDialog`) from a program with no window open, such as a tray program, each in a window of its own. Experimental.
- widget (#97): `CodeEditor.SetFolded` may be called before the fold ranges are set, as before a language server has sent them.
- gfx/gpu (#511): a window goes back to the graphics card also when that was away for longer than 15 seconds, as during an update of its driver on Windows.

## 0.5.3 (2026-12-25)

Release notes: [release/v0.5.3-notes.md](release/v0.5.3-notes.md).

NOTICE had left out the notices of X.Org's keysym headers, whose names and values every RadUI program on Linux includes. Ship the new NOTICE with your program.

### RadUI
- a11y (#317, Windows): Narrator says the finished word and the deleted letter in a text field. UI Automation now asks to be served on the window's UI thread, so a program that draws all the time may answer a screen reader slowly, and one that stops polling leaves it waiting.
- window (#498, Wayland): under GNOME a window opened 20 units too wide and high when `SetMinSize`, `SetMaxSize` or `SetIcon` was called before its first frame, as for every widget dialog in a window of its own.
- widget/terminal (#506): the first resize with an old bash running inside another shell no longer loses output above its prompt.

### RadLib
- text/vt (#499): `Resize` no longer lets a shell that was started from one with shell integration erase output above its prompt, when the front end has called `ShellChanged`.
- sys/tray (#505, Linux): `SetMenu` no longer replaces the items of an open menu, which could crash the KDE Plasma panel when a submenu was open. A menu with the same number and kind of items changes in place; any other shows once the menu has closed.

## 0.5.2 (2026-12-24)

Release notes: [release/v0.5.2-notes.md](release/v0.5.2-notes.md).

### RadLib
- font/fontconfig (#396): as fontconfig does, a rule's tests and edits run in document order, the `<test>`s of an `<alias>` count, an alias matches its family ignoring blanks, and a font rule's `target="pattern"` tests read the pattern instead of the face.
- font/fontconfig (#396): `ignore-blanks` no longer counts for `contains` and `not_contains`, as in fontconfig, and an edit with very many values no longer slows every lookup.
- media/ogg (#440): after a `Seek` in a Vorbis file with packets larger than a page, the first packet has the right time and duration, and the last ones are no longer early by the part that is cut off the end.
- cad/dwg (#11, Experimental): text that is centred, right-aligned, fitted or placed by its top, middle or bottom sits where it should in AutoCAD. AutoCAD draws it from the start that the file gives, and `Write` stored the alignment point there, so it began at that point until it was edited. `Write` now works out the start, and the width factor of fitted text, with the widths of Arial; for other fonts it is a guess unless `Text.Insert` or `WidthScale` already fits. Files with left-aligned text only are the same byte for byte.
- doc/pdf (#144): `Reader.DecodeImage` decodes valid JPEGs that Go's image/jpeg fails on: progressive ones with restart markers and 4:2:0 or 4:2:2 chroma, sequential ones like that with a scan for each component, and some with a component sampled 2 where another is sampled 4. Before, they gave `ErrUnsupportedImage` (the last kind `ErrMalformed`). Their coefficients are first rewritten, without loss, as one scan. image/tiff still fails on them.
- doc/pdf, gfx/pdfcanvas (#301): a PDF with text drawn as shapes, for a font `doc/pdf` does not embed, holds each glyph's outline once and is far smaller: a page of Latin text took 1.2 MB and now takes 28 KB, 100 pages 122 MB and now 685 KB, and looks the same. A TrueType font that only forbids subsetting (OS/2 fsType 0x0100), which `Writer.AddFont` refused, is now embedded whole, so its text is real text; a large font adds its own size to the file. A font with more than 65,535 glyph and text pairs gets a further copy in the file, where its text went wrong before.
- doc/markdown (#325): `RenderMarkdown` no longer writes some documents as other ones: raw HTML going over a line break whose next line would start a block, a setext heading over more than one line ending in `|`, a code block info string that starts or ends with a no-break space, form feed or line separator, a table header such as `| - |` under a paragraph, a block after a nested quote in a tight list, an e-mail autolink such as `<!--@b>` at the start of a line, blocks of a tight list item that a dropped footnote definition had kept apart, and links and emphasis that were written as raw HTML or lost. `Parse` is unchanged. With `Footnotes` on, some tight list items get an unreferenced `[^_1]: ___` line that keeps their blocks apart.
- doc/docx, doc/odf (#437): a picture's content type from a flat ODF file is kept, and one that is not a content type is written as application/octet-stream in Markdown, where it could break out of the data: URL.
- doc/docx (#438): headers and footers fit the width of their own section. One shared by sections of different widths fits the narrowest.
- doc/odf: a spreadsheet or text with very many styles is read as fast as others: each style is parsed once.
- text/vt (#335): `Resize` no longer lets fish erase output above its prompt when the prompt and the typed line are taller than the window.
- text/vt: a window made small and back to its old size before the shell heard of it keeps the cursor and the typed line where they were.
- sys/serial (Windows): `SetOptions` no longer undoes `SetDTR` and `SetRTS`. (#431)
- sys/service (Linux): a reinstall with a changed `Config.Listen` now opens the new address (when the service runs, at its next restart) (#472); `Install` refuses values systemd would not load, a `$` in the program path works, and `Uninstall` removes units systemd refuses to load (#473).
- text/vt (#474): a character printed after IL, DL, IND or RI, with the line before full to its last column, lands where xterm puts it, not a row off, and EL with an unknown parameter erases nothing.
- cad/dxf (#443, Experimental): a `^` in a text or name is written as `^ `, as DXF wants it, and `Read` takes that back. In a TEXT, `Read` makes a tab or line break (`^I`, `^J`, `^M`) a space. CAD programs took the `^` and the character after it for a control character, so `10^3` showed wrong.
- cad/dwg, cad/dxf (#443, Experimental): PSLTSCALE is 0 for every sheet; the DXF had it in the header only, the DWG not at all. On a sheet that shows the model at a scale, dashes had their length on paper and not in the drawing.
- app/build (#478): a step that failed runs again on the next run; its old output was called up to date, so a program whose signing failed could be released unsigned.
- app/pack (#477): `Flatpak` no longer deletes an `app` folder it did not write.
- app/build (#479): `Archive` refuses two files of one name; `Publish` fails on a redirect that would upload nothing.
- cad/dwg (#482, Experimental): lineweights that are not standard ones round as in cad/dxf; 0.01 and 0.02 mm no longer become hairlines. **Behaviour change**: an entity whose linetype the drawing does not list is written as ByLayer, as `drawing.Style` says and cad/dxf does, no longer with an empty linetype of that name.
- Windows on ARM, 32-bit programs (#47): closing a COM-backed object, the setup window or the app's windows no longer ends the program now and then. This works around golang/go#84216.
- sys/elevate (Linux, #493): `ErrDenied` says in plain words that the password prompt was canceled or the password not accepted, or that the session has no prompt. On KDE Plasma a canceled prompt ends that way and cannot be told apart.
- cad/dwg (#487, Experimental): a text that names a style the drawing doesn't list has the Standard style, as `drawing.Text` says and as in cad/dxf's files. `Write` added a style of that name with the font Arial.
- cad/dwg (#489, Experimental): the sheets of a drawing are listed in the file in the order AutoCAD uses, by their names in lower case, so "Plan_2" comes before "PlanB". Only files with such names change; the order of the tabs is the same.

### RadUI
- widget/terminal (#434): text of a terminal drawn into a PDF can be copied and searched; it came out as wrong characters.
- widget/widgettest (#326): Element.Text of a password field is "", as its documentation says; it was one bullet for each character.
- widget (#312): a screen reader now says a RichEditor's pictures by their alternative text; a linked picture was a link without a name.
- widget (#353): a double click on a GridView tile no longer activates another tile when OnSelect has changed the tiles. Only removed tiles cancel one, and a press that opened a folder no longer drags or picks its tiles.
- widget (#313): while a program's own drag was still open, dropped on a program that never answers, a drag from another program that uses RadUI was taken for it: the old `Items` showed, nothing was dropped and the other program was told that the drop had worked. A drag now offers a type of its process's own through the desktop, and a drag from another program that carries only `Items` is refused. A program built with an older RadUI is offered that type as ordinary data, so a target there that takes anything gets an empty drop.
- widget, widget/chart, widget/emojipicker, widget/terminal (#352): a widget that is not shown (on a tab not selected, a closed toast, a widget taken out of its window) no longer keeps the fonts of the theme it was last drawn with until it is shown again, about 33 MB for each old theme on a desktop. A function given to `Base.SetThemeFunc` also runs again once its widget has left its tree and joined one again, and a `TextArea` or `RichEditor` added again lays its text out anew if the fonts have changed.
- window (Wayland, #442): with a layout of four levels first and a two-level one second (`in,us`), Shift+AltGr types the second layout's characters.
- window (X11, #439): pasting from a program that sends its data in very many small pieces no longer slows down with each piece.
- window (Wayland, #439): an app whose copy the compositor refused (made before any input, or from a timer after another program copied) pastes what is on the clipboard instead of its own old text. Text that is not UTF-8 no longer reaches the app broken.
- widget (#435): a widget that one of its own callbacks removes from the window no longer panics.
- window (Windows): the app no longer stands still while a file dialog is open. Posted functions, frames and other windows go on, and closing the window or the app closes the dialog. (#423)
- window, widget: a button no longer clicks when its window loses the keyboard with Space or Enter held on it, or, on Windows, loses the mouse in the middle of a press. (#424)
- window (Windows): a new window is no larger than the work area of its monitor and lies inside it, and a minimum size larger than that no longer keeps part of it out of reach. (#425)
- widget: a cell editor keeps the focus when its List is refreshed. **Behaviour change**: `Focus` and `SetFocus` on a disabled or hidden widget leave the focus where it is; typing could change a disabled field before. (#428)
- widget: after scrolling with a still pointer, the row or button now under it is highlighted, not the one that moved away. (#430)
- widget: a dialog taller than its window (a long Alert, Confirm or Prompt, an opened Expander) keeps its title and buttons in view and scrolls its body; dialogs in windows of their own do too. (#426)
- widget: wrapped text in a Form or Grid stays inside it: columns too wide for the grid are narrowed, the growing ones first. (#427)
- widget: a Dropdown's menu opens at the current choice, and Down and Up go on from there. It closes with its dropdown, and an open menu closes when a dialog comes up. Cut and Copy in the context menu no longer empty the clipboard when the selection is gone. (#429)
- widget (#97): while a `CodeEditor`'s completion list is open, moving the keyboard elsewhere, as a command palette does, now works; typing went on into the editor before.
- window (macOS): a Cmd+Q the app refuses no longer closes the panels in floating windows (#475).
- widget/CodeEditor (#469): with the completion list open, moving the caret or changing the text from the program (Select, SelectAll, Go to Definition, Replace, Undo, buffer edits) no longer makes Enter, Tab or a click delete text or panic, and a late answer's item no longer deletes a line break or program text put inside its range.
- widget/lspedit (#470), **behaviour change**: with a server that names no versions, such as clangd, a rename, quick fix or server command no longer puts edits in the wrong place in another open document that was typed in while the server worked: the whole edit is now refused with a toast, also when a document it names was opened or closed meanwhile.
- widget/lspedit (#471): Format Document asked twice no longer formats twice; a completion's import is no longer lost or misplaced when resolving the item fails or gives the edit again; a code action that turns out disabled on resolve says why and no longer runs its command.
- widget: Left and Right go along an open menu bar also while the pointer rests on a title. (#460)
- widget (#480): a Spinner spins again when it is shown after being hidden, and a Spinner or indeterminate ProgressBar keeps animating when moved to another window. A list or scroll view moved in the middle of a wheel scroll still takes the wheel there.
- widget (#461): a focused List, Table or Tree with nothing selected outlines the row the keyboard is on, and the first Down selects the first row instead of the second.
- widget/lspedit (#483): lines that come into view without a scroll, as in a taller window, get their semantic colours.

## 0.5.1 (2026-12-24)

Release notes: [release/v0.5.1-notes.md](release/v0.5.1-notes.md).

### RadLib
- sys/serial (#371): once the device behind an open port has gone, as when a USB adapter is unplugged, every method now returns an error matching `ErrPortLost`, on Windows, Linux and macOS. Before, only `Read`, `Write` and `Drain` on Windows did, and not when Windows said "Access is denied". `Read` on Linux and macOS still ends with `io.EOF`, and the system's error stays wrapped.
- text/vt/keys (#364, Experimental), **behaviour change**: `EncodeKeypad` returns nil when `Mods.Num` (Num Lock) is set: the key then types, as in xterm.
- text/vt (#358), **security**: with `Options.FileMedia` on, an image command that names a shared memory object (`t=s`) can no longer remove nearly any object of the user's by asking for a tiny picture. The object is removed only if it belongs to the user and is exactly as large as the picture, or filled with zeros to a whole page. Output that knows an object's name can still have it removed. Named semaphores (`sem.*`) are refused. An object read from an offset (`O=`), or with other data in it, is still shown but stays until its program removes it.
- sys/notify (#359), **security**, **behaviour change**, Linux and the BSDs: `Notification.Body` is shown as the plain text it is documented to be. A server that reads markup in it, as Plasma's and GNOME's do, now gets `&`, `<` and `>` escaped. So text from outside can no longer bring formatting, pictures or a link that hides its address, and a `<` or `&` no longer loses text. Some servers still make a bare address in plain text clickable. A program that put markup in `Body` on purpose, or escaped it itself, now shows it as typed.
- text/vt (#265): with an `Options.MaxImageBytes` over 64 MiB, a short or unfinished image command no longer gets the memory of the largest image. A command keeps at most 64 MiB of image data (85 MiB as base64), and zlib data inflates to at most that, unless it asks for a larger image as plain pixels (`f=24`, `f=32`); then it is what those pixels take. A command or sixel that is too long is let go of at once, not when it ends, and a kitty command is then answered with `EFBIG`. A PNG over 64 MiB, or sixel text over 85 MiB, sent in the output itself is now refused with a larger budget too, and so is a PNG that is over 64 MiB once its zlib wrapping (`o=z`) is off, also from a file; a PNG file without `o=z` (`t=f`) is not affected. A kitty command with over 64 KiB of control data is ignored; 40 MiB of commas took 762 MiB.
- tests (#381): `radlib/font/fontconfig` no longer fails on a KDE desktop, where one test read the computer's own `kdeglobals`.
- text/vt (#327): a selection, the line a scrolled-back view is on, and an image no longer move to the prompt when `ResizeAtRedraw` has taken rows above the prompt out of the history for a moment and puts them back.
- font/shape, image/svg (#314): a font that turns each character into thousands of glyphs can no longer make a small SVG take gigabytes of memory and seconds to minutes to read. `shape.Options.WorkLeft` now also pays for glyphs past four per character, more than real fonts make, so a document's text has at most about four glyphs per character and 131,072 more (with the default `MaxTextChars`); past that, text is drawn without the font's rules. Text in real fonts does not change. With a negative `MaxTextChars` the first text of a document no longer loses the rules that add glyphs.
- media/ogg (#384): after a damaged page the `Reader` no longer joins the pieces of two packets, and the packets of the next page have the right times.
- storage/filesync (#344): the error for a folder whose marker is missing says to set Plan.AllowDeletes if it is the right folder.
- sys/tray, widget/tray (#390): a click in a menu that `SetMenu` replaced while it showed does what the user chose. It did nothing, "Quit" included.
- font/fontconfig (#182): an edit lands at the same value as in fontconfig when a `<match>` has several `<test>`s on one property (the first one places it), after an earlier `assign` in the same rule, and after a test with another `target` than its rule's.
- font/sfnt (#344): `Font.SubsetInstance`'s error for a glyph the font does not have wraps `ErrMalformed`, as `SubsetRenumbered`'s does, besides `ErrNoGlyph`, and reads the same.
- font/sysfont (#344): `Index.MatchText` no longer looks for characters that need no glyph (controls, line breaks, invalid UTF-8, default ignorables such as ZWJ and variation selectors), so that "A\n" finds a font.
- text/vt (#151): what a background job printed under a prompt of bash with an OSC 133 mark is one text again when the window is made wider: a word that went on in the next row no longer keeps a gap in it, also when copied. An image on such rows stays with its text.
- text/vt (#335): `Resize` keeps the output above a zsh prompt that is taller than the window.
- text/vt (#335): after output without a line break, the prompt of zsh and fish no longer counts as the end of that output's line. `Resize` could then let the shell erase the output.
- media/matroska (#418): the last Opus packet of files from mkvmerge and GStreamer has the right duration; the padding was taken off twice, so copies lost up to 28 ms of sound or kept silence at the end.
- media/matroska (#419): packets that share a block (audio from mkvmerge) have the right times: they no longer drift by up to 2.5 ms in files with millisecond ticks, and Vorbis is no longer up to 21 ms early after a `Seek`.

### RadUI
- window (#378, Linux): a desktop setting that changes while the app starts, such as dark mode, is not missed any more.
- widget/terminal (#364): with Num Lock on, the keypad types in vim, less and other programs that turn on application keypad mode. Its digits moved the cursor there. The operators and Enter are plain too, as in xterm and foot; without Num Lock they send the application codes. A Mac's keypad, which has no Num Lock, always types.
- widget/terminal (#365): where Shift makes the keypad navigate while Num Lock is on, as on Windows, it is the plain navigation key (Down, not Shift+Down, which less ignores and vim takes for a page). Without Num Lock, Shift+Down stays Shift+Down.
- tests (#355): GitHub CI runs the Wayland end-to-end tests under headless sway. On a compositor without a virtual pointer (KWin) the clipboard and pointer lock tests skip instead of failing, and the X11 monitor test skips on Xwayland.
- widget/terminal (#311): a selection up to the end of a line no longer loses its last character when the window gets so narrow that the line's text ends at the right edge.
- window (#284, Wayland): copying again no longer leaves a moment without a clipboard or primary selection, in which another program could read nothing or a clipboard manager put something else there.
- gfx/gpu (#372, Linux): repainting a whole window with a large background picture takes less of the processor. The renderer checks whether the picture is still the same on up to four cores: for 4K about 1 ms where it took 4 to 6 on the same machine.
- gfx/gpu (#373, Linux): a graphics driver that crashes while the card is being opened no longer leaves the window with the CPU renderer for good. It counts as one more loss of the card, and the window goes back to the card after some seconds.
- window (#353, Wayland): a menu opened right after `Show`, or before a new window's first frame, no longer ends the program under GNOME ("Invalid popup parent window"). Such a popup comes up after its parent's first frame; until then `FramePending` is true for it.
- window (#353, Wayland): RadUI's title bar no longer leaves a see-through row of pixels at the bottom of a maximized window, or in the bar's own edges, at scales such as 110 % and 167 %.
- tests (Windows, #366): `TestWinLateDropE2E` no longer leaves a folder in Temp for each case, and runs a case again, up to twice, when a window of another program took the front while it dragged.
- window (macOS, #377): closing or hiding the window that has the keyboard gives it to the app's frontmost other window. It could be left with no window that had it, so typing went nowhere until one was clicked.
- window (macOS, #375): a window that another program resizes, minimizes or brings to the front through Accessibility, as window managers do, is redrawn at its new size and tells the app at once. Before, it did so only after the next key press or mouse move.
- widget (#344): a Tree taken out of the window while late files are on their way, and put back with other nodes, gives them to the node they were let go on. A plain List, Table or GridView whose data is sorted again at the same count with only Refresh or SetCount cannot see that and keeps the row number; SetItems follows the item.
- gfx/gpu (#344): with the graphics card a terminal draws only the rows that change, as with the CPU renderer, not the whole screen for each letter.
- window (macOS, #376): a key that types no character after a dead key no longer puts a control character into `IMEEvent.Commit`. Option+E and Backspace takes the accent back; Return, Escape and the like commit the accent and arrive as a `KeyEvent`, which they did not before. So does a key that the input method hands back when it ends a composition.
- widget (#387): Space checks a Tree's row and Down opens the menu of a MenuButton or SplitButton also while Num Lock or Caps Lock is on.
- window (Wayland, #415): AltGr types its characters on the second of two layouts too, such as @ and the euro sign on the German one of us,de. Caps Lock leaves Georgian letters as they are.
- gfx/gpu (#402, Linux): the blend mode Luminosity no longer paints a few greys black.

## 0.5.0 (2026-12-24)

Release notes: [release/v0.5.0-notes.md](release/v0.5.0-notes.md).

### RadLib
- cad/dxf (#356, Experimental): `Write` stores a polyline's constant width, `Style.LineWidth`, and `Read` gives it back, as `cad/dwg` does. A width was written as 0 before, so a wide line came out thin. A polyline with a negative width is now `ErrInvalid`. Files without widths are byte for byte the same.
- font/shape, image/svg (#309): a font made for it can no longer take hundreds of MB or many seconds from a short text. A shaping plan holds each lookup once, reads at most 35,000 from each table's features and takes at most 4,096 features from a language system, and the plans a `Font` keeps are bounded in size; a plan far larger than a real font's counts against `Options.WorkLeft`. `sfnt.Font.Axes` cuts an axis's name to 256 characters, and drawing text no longer reads the names for every character. SVG reads a font list, `font-variation-settings` or `font-feature-settings` value once, however many elements have it, and takes at most 256 features from an element. Vertical text and mark positions in a CFF or variable font, and text in a variable font without HVAR, no longer read a whole glyph again for every character.
- cad/drawing, cad/dxf, cad/dwg (#236, Experimental), **behaviour change**: a `Layer` can have a colour index, a true colour (DXF R2004 and later), a lineweight, a linetype, and be off, frozen, locked or not plotted; both formats write and read them. A layer that sets none of them is written as before. Read fills them in, so to give a layer that was read another colour, changing `Color` is not enough: reset its `ACI` too (to zero or the new index). Both readers report a DEFPOINTS layer as not plotted. Code that makes a `Layer` without field names, or prints one, must change.
- net/lsp (#294): new, Experimental `Client.FilesChanged`, which tells the server that the program changed files on disk, as after `ApplyFile`.
- sys/term/progress (#127): bars that end and `Writer` lines no longer leave a copy of the bars in the scrollback when the window rests for a moment at a height too small for them. They are held back, in order, for as long as the bars themselves wait (up to 3 seconds, or 1 MiB of lines) and written once the window has room again, so they can show that much later there. A window that stays too small, and `Close` in one, still leave one copy.
- text/vt (#308): text that a `Resize` to a narrower window cut off a job's rows at a shell's prompt is no longer lost for good when the window is then made very low, or takes a size at a redraw, which RadUI's terminal uses, before the shell has drawn those rows again.
- text/vt (#308): the prompt's row is no longer lost when the window is made taller twice while a job's output stands below it, with nothing written in between, and the prompt had scrolled into the history before.
- text/vt (#307): output that a job printed at the prompt keeps the second half of a wide character and its coloured, underlined or reversed blanks when it is put back into the history at a redraw, which RadUI's terminal uses, or after a `Resize` under bash. A coloured bar goes on to the new right edge as at any `Resize`, and a wide character at the end of a row no longer leaves a blank in the middle of its line.
- app/crash (#295, Windows): `Recorder.Close` and `Report.Delete` no longer fail with "being used by another process" when a second copy of the program looks at the same file at that moment, as one that is just starting does.
- text/spell (#268): `Misspellings`, and with it RadUI's spelling line, no longer marks words in a script that no word of the dictionary uses, such as Japanese with an en-US dictionary. Where Japanese, Chinese, Korean or Thai letters are joined to a word of the dictionary's script, only that word is checked.
- image/svg (#92): vertical text. `writing-mode` (the CSS modes, the sideways ones included, and SVG 1.1's `tb`) and `text-orientation` are drawn as in Chrome, with the font's vertical glyphs and metrics; such text was left out before.
- image/svg (#92): synthetic bold. Text of weight 600 or more in a face that is not bold is drawn with thicker outlines, as in Chrome, without changing advances; `font-synthesis: none` turns it and synthetic oblique off.
- image/svg (#92): `@font-face` rules in the document and in `Options.Sheets` are used: `url()` and `local()` sources, sfnt, WOFF and WOFF2, with weight, style, stretch and `unicode-range`. A font is loaded when text needs it, through `data:` URLs or `Options.Load`, and counts against the image data budget. `NewFontSet(nil, nil)` draws with the document's own fonts only.
- font/shape (#92): `Options.WorkLeft` bounds the work of several `Shape` calls together, for fonts that cannot be trusted.
- font/woff (#92): `Options.SkipMetadata` leaves a font's metadata packed, for programs that do not use it.
- doc/markdown (#266): `RenderMarkdown` keeps a vertical tab or form feed at the start or end of a block, which `Parse` dropped when it read the output back.
- text/vt (#126): `Resize` to another width no longer lays out the whole history again. It counts how many rows each line takes and lays out the screen; the rest is laid out when it is looked at. A step of a drag with 100,000 lines of history took 105 to 183 ms and takes 0.4 to 9 ms, depending on the text; with 10,000 lines 12 to 19 ms became 0.1 to 1.2 ms. The rows, their numbers and the positions on them are the same as before. A single line that fills the history and goes on in the screen is still laid out each time.
- text/vt (#151): bash 5.3 clears the screen when its line gets taller than the window. The output above the prompt stays in the history then also with a prompt of two rows or an OSC 133 mark, after a background job has printed, and when a window that calls `Resize` and `PtySized` is made smaller and larger again before bash has answered. Ctrl+L still erases it, except after a job has printed beside a typed line that is as tall as the window.
- text/vt (#151): what a background job prints at the prompt without a line break is no longer dropped from the history as part of the typed line when a size given to `ResizeAtRedraw` is taken.
- text/vt (#298): with bash 3.2, the one macOS has, output above a wrapped prompt with colours is no longer erased when a window that calls `Resize` and `PtySized` is made narrower and wider again. bash 3.2 goes up by more rows than its line has; it is stopped at the first one it drew. Pieces of its old drawing can stay below the line, and part of the line is missing in some narrow windows: bash 3.2 does both in any terminal.
- text/vt (#335): the output above the prompt also stays when bash 5.3 clears the screen for a line taller than the window and its prompt is marked with `OSC 133;A;redraw=0`. Ctrl+L still erases it, with the exception named above (#151).
- storage/filesync (#230): on Windows, the BSDs and FAT and exFAT drives, a file moved over another one of the same size and time is no longer taken for unchanged, which left the folders different without a word. When a file has left its place, those of its size and time are read again. Two such files that change places are still missed (see the package documentation; `Options.Checksum` finds them).
- storage/filesync (#222): each folder gets a marker, a small file `.filesync-<pair>-m<number>` at its top that is new after every sync that changes something. A folder without the right one (a drive that is not mounted, a second drive at the same path, an older copy, a restored backup) no longer deletes or replaces anything on the other side unasked, not even one file: `DeleteError.Unmarked`. New `Options.MaxReplaces` and `Plan.Replaces`: a sync also stops before it replaces more than half of the files (and more than 20). Old versions no longer go early because the clock was wrong at a sync: their time is counted from sync to sync, a pause for at most a third of `KeepOld`. Whoever syncs rarely keeps them for longer. State files of 0.4 go on working, also with both versions in turn. The first sync with 0.5 over a state file of 0.4 writes the markers and cannot check the folders yet, and markers are written by `Apply` only: run that sync with the right folders in place, and call `Apply` also when the plan is empty. A sync by 0.4 does not renew the markers, so an older copy from before it is not noticed afterwards; 0.4 also reports each marker as a file it left alone. `DeleteError.Replaces` is how many files a stopped sync would replace.
- storage/filesync (#217): when a sync stopped in the middle of a move has left a file twice, deleting one copy no longer takes the other one along in the rare cases that 0.4 named as limits: the old folder cannot be read at the next sync, a new file has taken the old place, or the file was moved again and that sync was stopped too.
- storage/filesync (#216): a file that was deleted or edited, and is brought back after the sync of that was killed (a crash, a power cut), stays. Before, the next sync took the work of the killed one for a deletion or an edit by the other side's user, and removed or replaced the file again.
- storage/filesync (#243): the first sync on Windows takes about a third of the time, on a laptop with Microsoft Defender 3.9 ms a file and not 11.6. Defender checks every new file when it is first opened for reading; that now happens for eight files at once, and looking at a file's size and time no longer sets it off. The second sync, which reads the files once more, takes 0.7 ms a file longer, because the check of the copies has moved there. Later ones are as fast as before.
- font/outlinetext (#235): text reads when a printer driver has cut every letter into several polygons. Before, a letter in pieces had no counter, so "D" read as "U" and "O" as "C"; its counters, solidity and fill now come from a raster of the pieces together, and polygons are one shape only when their outlines touch, not just their boxes (much faster on pages of many overlapping shapes). Symbols stay as drawn: a ring that is a circle inside and out is no "O" (unless the template font's "O" is one), and a corner or contact of strips is no letter. Lettering is also read better when the template font is not the drawing's. Fewer doubtful readings come out: words partly read, lettering wider or narrower than the font with letters that do not read (a logo), and weak touching pairs give no run. A counter drawn as a polygon of its own, inside the letter's outline, still cuts a hole, also when the outline is drawn twice for bold. No API change.
- image/docscan (#237, Experimental): `FindPage`, and `Process` with it, finds sheets that no single level of brightness separates from the desk (a light desk, uneven light, things around the paper) by their straight edges, and sheets turned about 45 degrees, where it found nothing or cut a corner off. An outline it already found is replaced only where the edges show a clearly better one. It still gives no page for most textures and tiles, scans with a border and framed pictures, nor for sheets side by side with a gap to be seen, unless one stands out alone; two sheets pushed together can be taken for one, and on a light desk a large lighter rectangle inside the sheet can be taken for the sheet. The new `FindSheet` also returns, as a `Sheet`, outlines of sheets that run out of the photo, and tells which sides the photo's edge cuts.
- image/docscan (#237, Experimental): new `Options.Unbend` straightens folded and curled paper. It follows the paper's edges in the photo and the long lines drawn on it, and lays the surface they show flat; `Gray`, `Ink` and `StrokeWidth` are then of the straightened sheet, and `Result.ToInput` takes the correction in (`Homography` does not). `Result.Unbent` tells that it was done, `Result.LooksBent` that the paper looks bent but was left as it is. The edges must be seen against a darker desk; curves drawn on flat paper stay as they are. Steep creases are taken out in part only. Without the option the output is the same as before.
- app/instance (#214): new, Experimental `Instance.RequireReply`, for a program that replies to every message it acts on. No empty reply is then sent for it, not after 25 seconds and not at `Close`, so a later launch does not take a hung copy for one that opened its file.
- app/install (#224, Windows): `Install` refuses a default folder that is not on a local drive (a redirected Programs folder on a share) before writing anything. It installed there, and then `Find`, `Uninstall` and updates failed.
- doc/pdf, doc/odf, doc/docx, doc/xlsx (#224): the default PDF Producer and the generator written into ODF, DOCX and XLSX files name "radgo" instead of "radlib-go". The bytes of written files change.
- sys/assoc (#224): documented that a change another program makes to mimeapps.list while it is being edited is lost.
- app/instance (#223, Windows), **behaviour change**: a copy run as administrator no longer shares its lock and socket with the normal copies of the same user. Each kind has one instance of its own and neither hands the other anything, so a launch, `Call` or `Send` of one kind does not reach the other. In the default folder a program without administrator rights can no longer send files or data to an elevated copy, nor change the folder it writes its lock in; with `Options.Dir` that depends on who can write to the folder given. The elevated files are in a Program Files\radgo-elevated-* folder. Where User Account Control is off (and for the built-in Administrator), every program counts as elevated, and copies from 0.4 and 0.5 do not find each other there. An account that counts as elevated but cannot write to Program Files, such as an elevated member of Backup Operators, gets an error from `Lock`; service accounts keep using LocalAppData. RadUI apps with `SingleInstance` get this by upgrading.
- app/install (#233, Windows): in the setup window, a Desktop box that starts ticked is no longer announced by UI Automation, and so by screen readers, as not ticked.
- doc/pdf, font/sfnt (#227): `AddFont` embeds an instance of a variable TrueType font (bold of a font with a weight axis, San Francisco on macOS), which it refused before. RadUI's PDF export drew such text as shapes; it is now real text and the files are far smaller. New, Experimental `sfnt.Font.SubsetInstance` writes the static font.
- font/sysfont (#260): `Index.MatchText` finds an installed font that has every character of a text, such as a few letters of a script (experimental).
- doc/pdf (#293), **behaviour change**: `LoadFont` and `AddFont` now refuse, with `ErrNotEmbeddable`, fonts marked as restricted license, which were embedded without a word, and fonts that forbid subsetting or allow only their bitmaps to be embedded.
- image/gfx (#37): filling and stroking large shapes is faster, with exactly the same pixels: a window-sized 4K rounded rectangle takes a quarter of the time, a chart line across it half, a thin ring less than a tenth. The rasterizer now skips the empty and the fully covered pixels between a shape's edges. A paint that panics half-way through a fill no longer leaves coverage behind that showed up in later shapes. New and Experimental: `Rasterizer.Runs` and `Rasterizer.StrokeRuns` report exactly the coverage with which a Surface fills or strokes a path, as runs of pixels, for canvases that paint elsewhere, such as on a GPU. `Rasterizer.PathBounds` gives the pixels a path can touch, and `Filter.Steps` (`FilterStep`) what a filter does, step by step. `GradientTable` (`NewGradientTable`, `GradientTableOptions`), also Experimental, holds the colors a Surface paints a gradient with, for the same canvases.

### RadUI
- window (Linux, #276): with Num Lock on, the keypad's digits, decimal key and `+ - * / =` type their characters on Wayland and X11. They sent only a `KeyEvent`, so nothing arrived in a text field (the operators with Num Lock off too). `xkb.Rune` now gives the characters of the keypad's keysyms.
- widget/terminal (#276): a program that asks for every key as an escape code (kitty keyboard protocol) is told that a keypad key is one, also when the key types a character. It got the code of the main digit or operator key.
- widget/terminal (#276, #350): with Num Lock on, a program that uses the kitty keyboard protocol gets the character the layout's keypad key types. The decimal key sent `.` also where it types `,`. Where it types `,` it is reported as KP_Separator, as kitty does.
- widget/terminal (#350): with Num Lock off, the keypad's Home, End, arrows, Insert, Delete and page keys work. They sent nothing, or a digit to a program that uses the kitty keyboard protocol. On Windows, with Num Lock on and Shift held, they are sent with Shift (#365).
- gfx/gpu, window, widget (#37, Linux): windows can be drawn by the graphics card. An app turns it on with one line, `window.Options{Renderer: gpu.New(nil)}`, and shares that Renderer between its windows; popups and dialogs' windows use it too. Pictures that are scaled, gradients, fades, shadows and blurs over a whole window then run at the screen's rate where the CPU renderer does not keep up, and the picture is the same to within a level or two. It needs Wayland, 64-bit x86 or Arm and a driver for Vulkan 1.3. Without them, or when the driver crashes or hangs, the CPU renderer draws and nobody has to do anything; `Window.RendererInfo` says which one it is and why, and `RADUI_GPU=off` in the environment turns the card off. There is still no cgo and nothing to ship with the app. New and Experimental: package `gfx/gpu`, `window.Renderer`, `CPURenderer`, `Options.Renderer`, `Window.BeginFrame`, `FrameCanvas`, `RendererInfo`, `ErrNoBeginFrame`, `Options.Translucent` and `widget.CanvasHost`. A window that lets what is behind it show through must set `Translucent` when it has a Renderer, or those pixels come out dark. `platform/wayland` has new, Experimental bindings that the renderer uses: linux-dmabuf-v1 (`DmabufManager`, `DmabufFeedback`, `DmabufParams`), presentation-time (`Presentation`, `PresentationFeedback`, `Presented`, `PresentedFlags`) and linux-drm-syncobj-v1 (`SyncobjManager`, `SyncobjTimeline`, `SyncobjSurface`). The samples `terminal`, `dock`, `charts`, `composer`, `widgets` and `desktop-smoke` and the Notes app take `-gpu`.
- widget (#323, #345, #346): after `Tree.Refresh` or `SetRoots` the keyboard cursor and the anchor of a Shift range stay on their nodes, as the selection does, so Enter and F2 act on the highlighted one also when rows were added or removed above it. A `Tree` or `TreeTable` whose rows are moved keeps the moved nodes selected; dragging an open folder selected one of its children instead. Nodes that the move gives new values, such as paths, are found again by their labels, also where the application sorts them, and none is selected when it is not clear which they are. An `OnMove` that leaves fewer rows no longer leaves rows selected that don't exist.
- widget (#324, #347): an `OnSelect` that removes or adds rows or tiles while a press is turning into a drag no longer makes `OnDragStart` get row -1 or a tile that is gone; no drag starts. A click on a `Tree`'s check box checks the node that was clicked also when selecting it changed the rows, and a `Table` no longer calls `OnCellClick` or `OnActivate` for a row that the click removed, or, when `OnSelect` removed or inserted rows above it, for another row. The table knows that from `RemoveRows`, `InsertRows` and a `Refresh` of its tree; after a `SetCount` that leaves fewer rows such a click only selects.
- widget/lspedit (#299): an edit from one language server no longer rewrites a file that is open in an editor bound to another one, as with nested modules; it is refused as a whole. Every server whose workspace has a changed file is told of it.
- widget (#310): a screen reader that selects text of a `RichText` beginning inside a picture's alternative text gets the picture. The selection began after it, and one wholly inside selected nothing.
- widget (#318): an inline rename in a `ListOf` stays on its item when `SetItems` or `BindItems` changes the order meanwhile, and ends without a change when the item is gone. It renamed whatever had taken the row.
- widget (#306): `ListOf.SetItems` (and `BindItems`) while rows are dragged, or pressed, keeps the drag on the same items, as it keeps the selection; a `Tree` or `TreeTable` refreshed during a drag keeps it on the same nodes, also after one springs open. The drag held row numbers, so a re-sort moved whatever had taken their place.
- widget (#305, Windows): files still being fetched when a drag is let go (a mail from the new Outlook, a download link) reach the widget they were dropped on, also when a drag inside the window starts or ends before they arrive. That drag used to take over the drop's target: the files were lost, or given to what it was over. A target removed or disabled meanwhile gets nothing.
- widget (#342, Windows): such files that arrive late also reach the row, tile or tab they were let go on when the rows or tabs changed meanwhile, not whatever is under the old place by then. A `List`, `ListOf`, `Table`, `Tree`, `TreeTable`, `GridView` or `TabBar` follows its item through `SetItems`, inserted, removed and moved rows and a tree's `Refresh`. The drop is refused when the item is gone, when `SetCount` changed the number of rows or a `Table` without a tree was sorted by its header (but a gap between rows stays when rows were added or sorted, except in a tree or a list with sections, and the gap after the last row always), and when `OnDragOver` refuses it on arrival.
- widget (#304): the app's own drag, dropped through the desktop (another of its windows, or out of the window and back) on a `TextField`, `TextArea` or `RichEditor`, ends with `DragCopy`, as inside one window. It ended with what the desktop said, which could be a move, and a source that then deleted its rows lost them though only their text was copied.
- apps/notes (#303): a launch while the running copy is still saving, after more than the 30 seconds it waits for that, no longer starts a second copy on the same notes and settings. It says that Notes is already running and ends.
- widget/lspedit (#294): after a rename or other edit that changes files no editor holds, the language server is told, so it no longer goes on with their old text (false "undefined" errors, and later renames failing).
- window (Wayland, #348): hiding a window while a menu or tooltip of package widget was open no longer opens that popup again on the hidden window, which on Wayland could end the app. NewPopup on a hidden window now returns an error. After Show the menu is drawn inside the window; before, it could stay unseen and still take the next click.
- window (#288): new, Experimental `Window.NeedsFrame` says that the window itself needs a new frame, for an app that draws on demand. Before, such an app missed it when events came with it, so that on Wayland the close button of a title bar drawn by RadUI was sometimes not highlighted under the pointer.
- widget (Wayland, #340): in an app built with widgets, a title bar drawn by RadUI (as on GNOME) now highlights its buttons under the pointer and shows a new title at once. Before, it often changed only when something in the window did.
- widget (#341): a drag of the app's own that comes back through the desktop, such as from another of its windows, ends with `DragNone` when the target refuses it at the last moment, is disabled or is gone. It ended as a move, and a source that then deletes its rows lost them.
- window (Wayland, #289): the shadow around a title bar drawn by RadUI no longer darkens four pixels in the content's bottom corners, and at a scale such as 110 % the title bar no longer paints over the content's first row.
- window, widget/terminal (Wayland, #286): new, Experimental `TextInputSpec.Terminal` tells input methods and on-screen keyboards that a field is a terminal. The terminal widget sets it. `platform/wayland` has the constant `ContentPurposeTerminal` for it.
- window (Linux, #285), **behaviour change**: a drop that the app accepts with `AcceptDrop` is always a copy. With Shift held, and on X11 whenever the source asked for a move, a file manager was told that its file had been moved, and could delete it although the app had only read its path. An app that really takes what is dropped calls the new `Window.AcceptDropMove` and finds the action chosen in `DropEvent.Action` (both Experimental); the source is told only after the app has handled the drop. Text dragged with Shift from another program into a text field now stays in that program too. A type that the drag does not offer is refused on Wayland too, and a move that brings no data is not reported to the source as done (#339). `DropEvent.MoveFailed` (Experimental; Wayland and X11) tells the source that the app could not take the drop after all. Dragging within an app with package `widget` moves as before; a drag started with `Window.StartDrag` and dropped with Shift on the app's own window, taken with `AcceptDrop`, is a copy now on X11 too. For the widgets of package `widget`, a drop from another application is always a copy, whatever `OnDragOver` returns.
- a11y, widget (macOS, #249): VoiceOver's cursor goes on past the last row in view of a list, tree or table, which scrolls along. A list whose rows are widgets (`List.Row`) still ends at the last one in view (#272). The rows of a TreeTable are said to be expanded or collapsed and can be opened and closed, as a Tree's can, and a table's cells are read one by one with their column. New Experimental fields `a11y.Node.Row` and `Rows`.
- widget (#249): a row of a Tree or TreeTable stays the same one for screen readers when another above it opens or closes. After a date is picked with a screen reader, the keyboard goes back to the DatePicker, as it does to other buttons that opened a popup.
- widget/terminal (#218): with a zsh that draws its prompt twice for each size (a `TRAPWINCH` that calls `reset-prompt`), dragging the window no longer erases output above the prompt.
- widget/lspedit (#270): a completion row no longer shows gopls's signature twice.
- window (macOS, #231): a drop from another application that is let go right after it came over the window arrives. About one in forty was lost, because the app had not yet said that it takes the drag. Over a window that takes nothing the pointer now shows the copy sign for about a frame, and an application whose drag is dropped in that moment is told it was copied. The app also gets a `DropMove` for the place of the drop, so what it accepts there counts. While a file panel is open the windows behind it take no drops. A drop is still lost if the pointer reaches the part of the window that takes it from one that does not and the button goes up at once (#273).
- widget (#185): screen readers are told what is bold, italic, struck through, code or a heading (on Windows also what is a quote) in `RichText`, `DocView` and `MarkdownView`, can go through the text by letter, word and line, and can select in it. A link with a formatted word in it is one link, not one for each part.
- a11y (Windows, #185, #296): Narrator goes from word to word without stopping on the spaces between them, in text fields too.
- a11y (#257): `Node.Refuses` (Experimental, a `RequestKinds` made with `KindsOf`) says which requests of a screen reader a node can't carry out, such as selecting text in a terminal. The client is told no, on Linux with the answer `false`. Linux also says no by itself for disabled and read-only nodes, as macOS and Windows did, and gives an error when a value can't be set. In a terminal, an editor such as vim that scrolls above its status rows is read by its new line, not as a whole new screen.
- a11y (Linux, #264): a screen reader that is running when a program starts is told which window and widget have the keyboard. Orca said only the window's title, and read nothing of a terminal, until the focus moved.
- a11y (Linux, #275): after Ctrl+L with a half-typed command in a terminal, Orca reads the prompt and the command again. It read only empty rows.
- a11y (Linux, #259): Orca reads a terminal's output that no key press led to also while the screen is not full yet. It read only the prompt after it, or nothing.
- examples/widgets (#240): the Theme tab's Accent field shows the accent the window has, also when it comes from the desktop, and the emoji button is no longer as tall as the text area.
- platform/wayland (#256): the bindings of xdg-activation-v1 (`Activation`, `ActivationToken`) and xdg-dialog-v1 (`WmDialog`, `Dialog`) have moved here from `staging` and are now Stable. The names in `staging` stay as aliases. Session management and blur stay in `staging`, where a program with its own Wayland windows may use them.
- widget (#209): a drop on a program that never answers no longer blocks further drags from the window (on Wayland for good, on X11 for up to 10 s). The next `Root.BeginDrag`, a second or more after the old drag left the window, ends that one; its `OnEnd` gets `DragNone`. The end of an earlier drag, also of a raw `Root.StartDrag`, no longer ends the one that runs by then.
- widget, apps/notes (#214): with `SingleInstance`, a later launch no longer exits in silence when the running copy's window is hung, which lost the file once that copy was ended. `RunApp` now returns an error after 30 seconds (Notes prints it and ends), and the later launch takes over if the hung copy ends before that. A `Call` without a deadline to a hung RadUI app now waits until that app ends.
- text (#260): text in a script that none of the usual fallback fonts has is drawn with an installed font that has it, on Linux the one the system's own settings name for the script. Myanmar, Bengali, Tamil, Ethiopic, Tibetan and other scripts drew as boxes on Linux even where fonts for them were installed.
- text, widget (#227, macOS), **look change**: the default font is San Francisco, the font of macOS itself, instead of Helvetica Neue, with the letter shapes and spacing the system uses at each size. Text is a little wider or narrower than in 0.4, so a layout with fixed widths may need a look. New, Experimental `Catalog.Family(name, weight, italic)` gives another family with the usual fallbacks, such as "Helvetica Neue" for the look of 0.4.
- text (#271, macOS): other scripts are drawn with the fonts macOS uses for them (San Francisco for Arabic, Hebrew, Armenian, Georgian and the scripts of India); Chinese and Japanese with Hiragino Sans GB, since the PingFang of macOS is not among the fonts apps can open. Arial Unicode MS drew 18 of them; it now draws only what no other font has.
- text (#232): on Linux, with slight hinting, the crossbar of H and of letters like it (Н, Η, ħ, +) lies on a pixel row at every size, where FreeType puts it. It could lie between two rows and look soft.
- text (#212): slight hinting no longer hides a stroke of some letters with accents at small sizes, such as the top arm of Ἑ in Carlito at 8 and 9 px.
- text (#287): Japanese, Korean, Taiwanese and Hong Kong users now see Chinese characters drawn the way they are written in their own region, going by the system's language settings. Before, everyone got the Simplified Chinese shapes.
- gfx/pdfcanvas (#293): text in a font whose license forbids embedding it is now drawn as sharp shapes and can be copied and searched in the PDF, instead of being drawn as pictures with no text. In PDFs with fonts drawn as shapes, Latin and other proportional text no longer copies with words broken apart or run together. Such PDFs are large, about 700 KB for a full page of text (#301).

## 0.4.3 (2026-12-24)

Release notes: [release/v0.4.3-notes.md](release/v0.4.3-notes.md).

### RadUI
- text, widget (#329): fonts that a program no longer uses leave memory. Each glyph kept for drawing again held its font's whole file, so an app that switched between light and dark with `NewTheme` and `SetTheme` grew by the size of the system's UI fonts at every switch, some 33 MB on a desktop. The example of `App.SetTheme` now switches with `WithScheme`, which doesn't read the fonts again.
- widget (#319, Wayland): a window that `Show` or `Activate` brings back after `Hide` is drawn at once. It stayed invisible until something in it asked for a redraw, for example in an app that closes to the tray.

## 0.4.2 (2026-12-24)

Release notes: [release/v0.4.2-notes.md](release/v0.4.2-notes.md).

### RadLib
- text/vt (#274): `Resize` to a narrower window and back no longer lets bash erase output above its prompt when the command line takes several rows because it wraps under a coloured prompt, has several lines (a pasted loop), or is taller than the window. The screen now remembers which rows are bash's line, also where readline goes from one to the next with a line break of its own; it took such a break for the end of the line. A line taller than the window starts at the top of the screen after a resize, with what is above it in the history. What a background job has printed at the prompt keeps its full text, except on the rows that the shell itself erases; it could be cut or erased too. `ResizeAtRedraw`, which RadUI's terminal uses, did not lose output here. With the bash 3.2 that macOS brings, `Resize` still loses output in some widths (#298).
- text/vt (#291), **security**, Windows: with `Options.FileMedia` on, a program's output could make Windows look at a network path (an image sent as a file) and so sign in to a server of its choice with the user's name and a hash of the password. Images sent as files were never supported on Windows; they are now refused before anything looks at the path.
- sys/tray (#297, Linux): a left click on a tray icon that has a menu and no `OnActivate` opens the menu in KDE Plasma 5 too. Nothing happened there (seen in 5.27), because it asks the app to act on the click and opens the menu only when the app refuses. Plasma 6 already opened it.

## 0.4.1 (2026-12-23)

Release notes: [release/v0.4.1-notes.md](release/v0.4.1-notes.md).

### RadLib
- text/vt (#252): bash's prompt of several rows is whole again after `Resize` to a narrower window and back; its first rows were cut off, because bash draws only the last one again. `ResizeAtRedraw`, which RadUI's terminal uses, was not affected.
- image/xcursor (#251): `Theme.FindAny` and `Theme.LoadAny` take the several names a cursor goes by ("text", "xterm") and try all of them in one theme before the next, so a cursor of the user's theme under an old name wins over one of the `default` theme under a new name. `Find` and `Load` are unchanged.
- text/vt (#254): Ctrl+L at a prompt erases the output above it, as it did before 0.3.2, instead of moving it into the history, where private output could still be found. The clear that bash 5.3 sends on its own, when the typed line has become taller than the window, still keeps the output. `SetClearKeeps(true)` keeps it in both cases. This changes what Ctrl+L does in RadUI's terminal in bash too.
- text/vt (#255): making a window taller without changing its width no longer lays out the whole history again. With 10,000 lines a step took 20 ms, and with 100,000 lines 170 ms; now it is about 0.01 ms for either.
- text/vt (#253): an `Options.MaxImageBytes` over 64 MiB is the limit for one image too, so a program can show a 24-megapixel photo or an 8K picture where the front end allows it. The default stays 64 MiB, for one image and for all.
- text/vt (#258): image commands in a program's output can no longer keep `Write`, and with it the window, busy for many seconds. 128 KB of blank sixels, of tall placements on the alternate screen, or of commands naming one large file took minutes. Decoding, reading and scrolling now count against the work budget that was there for animation frames only (see "Security" in the package docs); past it a kitty command is answered with EBUSY and a sixel is not drawn. Time pays it back too, not only output, so GIFs shown with `kitten icat` in a quiet shell no longer end in EBUSY for good. `Images`, `Placeholders` and `Animate` are faster with thousands of images.
- text/vt (#258): an image sent again under its id replaces the old one with its placements, as in kitty; the old pixels stayed in memory, uncounted. An image taller than one row scrolls off the top of the alternate screen (without a scroll region that starts lower); it stuck there with all but its first row.
- image/sixel (#258): an image near the pixel limit that grows column by column is no longer copied for each one (500 columns took 6 s), and decoding takes half the memory.

### RadUI
- window (#241): on Windows, files that the source downloads only when they are dropped arrive: a mail dragged from the new Outlook, a download link in a page in Edge or Chrome. They gave DropLeave before. The window goes on working during the download, and `DropDrop` follows when the files are there; until then, for at most 30 seconds, it takes no other drag. A `DropMove` with the new `DropEvent.Released` (Experimental) says that the wait began; lists and trees under the drop stand still from then on. Limits of the new Outlook: the first drag of a mail that was not selected before gives nothing, in Explorer neither (select it first, or drag it again), and an attachment that was tried was not offered to other programs.
- widget: text on coloured badges, primary, danger and warning buttons, selected chips, menu rows and calendar days, avatars, wizard steps and drag counts is white on a shade of the colour deep enough to read (contrast at least 4.5), in both schemes, instead of black on amber, green, red or blue or white on a bright one. Amber deepens to burnt orange. The theme's colours are unchanged; `Badge.Dot` keeps the bright colour, and an accent with dark `AccentText` keeps it.
- widget: text pasted from Word into a RichEditor has no extra space after a word with a comment (#242).
- a11y (macOS): a screen reader can move the keyboard focus to any element that takes it, as on Windows and Linux (#244).
- a11y (macOS): VoiceOver reads the rows of trees and tables, which it called empty, and the days of a calendar; it can expand and collapse a row of a Tree (not yet of a TreeTable), and says when one was (#246).
- a11y (Linux): output that scrolls a terminal is announced as the lines that went off the top and the new lines, not as the whole screen deleted and inserted (#250). A screen with several changed places, or with more than one fixed row below the part that scrolls, is still announced whole. Without `Options.OnRequest`, requests to move the caret, select, edit, focus or act answer false; they answered true and did nothing. Setting a value still reports no error.
- platform/wayland/staging: the docs told apps not to import the package. A program with its own Wayland windows, such as a terminal, may use its activation, session and blur bindings; they stay Experimental (#256).
- examples: composer, lspedit and terminal start with the keyboard in their editor or terminal; composer had not asked for it, the other two asked too early (#245).

## 0.4.0 (2026-12-23)

Release notes: [release/v0.4.0-notes.md](release/v0.4.0-notes.md).

### RadLib
- cad/dwg (#1, #2): AutoCAD 2004 opens the files Write makes. Every file from 0.3.2 and before crashed it, because the code page in a TrueType text style's extended data had its bytes swapped; write those drawings again. Layers are no longer marked as off, which hid everything, and the multiline style, the DIMSTYLE control object, the type of HATCH and the second file header are as AutoCAD writes them, and drawings of more than about 700 objects (each polyline vertex counts) open too. Read no longer reads files of that size that 0.3.2 and before wrote. The lineweights stored are the ones AutoCAD uses and are no longer provisional.
- cad/drawing, cad/dxf, cad/dwg: sheets. `Drawing.Layouts` holds pages of any paper size, each a window of the model; Write gives each one a layout tab that shows it at its scale through a locked viewport, and Read reads them back. With no layouts a file has the one empty tab it had.
- cad/dxf: the objects in dictionaries name the dictionary as their reactor, so AUDIT in AutoCAD no longer reports "Dictionary Reactor Missing".
- cad/dxf, cad/dwg: a layer named DEFPOINTS is written as one that does not plot. AutoCAD discarded a DXF file that had it as plotting.
- README (#221): the package catalogue lists the 22 Experimental packages that had no row, so they no longer read as Stable, and `go get` names the module path.
- Release review (Dec 23): NOTICE also names the Noto Color Emoji test fonts and the FreeType numbers in radui/text's darken.go and subpixel.go. Programs that ship NOTICE should take the new copy.
- net/mailmsg: `ErrUnsupportedType` matches `errors.ErrUnsupported`, like the other packages' sentinels.
- sys/assoc: mimeapps.list is flushed to disk before it replaces the old file, so a power cut cannot leave it empty.
- storage/filesync, net/lsp, app/instance (docs): the folder ID in the quick start comes from the drive, not its mount point; replacements are not limited and old versions are counted by the computer's clock; a language server runs code the project chooses; on Windows a copy run as administrator gets messages from normal copies.
- Graduated from Experimental, so now inside the compatibility promise (#101). RadLib packages: app/undo, crypto/argon2, crypto/bcrypt, encoding/jsonc, encoding/msgpack, image/bmp, image/ico, net/jsonrpc, net/mailmsg, sys/atomicfile, sys/flock, text/diff, text/glob, text/linkify, text/semver, unicode/emoji, unicode/emoji/annotations and unicode/linebreak/dict. In packages that were already Stable: odf's `WriteText` and `Spreadsheet.Write`, `markdown.RenderMarkdown` with its `ErrInvalidTree` and its limits, `text/buffer` `Buffer.WatchEdits`, and `unicode/linebreak`'s dictionary options. RadUI: widget/widgettest, and in widget `InsertText` and `TextInserter`, CodeEditor's language-server hooks and `Detacher`. Breaks of Experimental API made first: `linkify.DefaultSchemes` is a function; xlsx's `Operator`, `ValidationType`, `ErrorStyle` and `ThresholdType` are named string types; `CodeEditor.ShowInfo` takes a `*InfoOptions` (`Above`, `Hover`) instead of two bools; `glob.SyntaxError.Pos` is `Offset`; `diff.LimitError.Limit` holds the bare field name (`MaxElements`); a negative limit in the options of text/diff, text/glob, net/jsonrpc and text/semver means no limit instead of the default (glob still caps `MaxBraceDepth` at 1,000 and `MaxBraceExpansions` at `math.MaxInt32`), and a negative `bcrypt.CompareOptions.MaxCost` means 31 instead of refusing every hash (#220). Also: `xlsx.ErrTooManyRules` and `cli.ErrTooLong`/`ErrTooManyWords` wrap `ErrTooLarge` (new in app/cli), and API breaks in radui/widget and radui/window now count in the API check, which had treated both packages as Experimental.
- app/undo (#101, breaks of Experimental API before it graduated): `AbortGroup` ends and reverts only the innermost open group, not all of them, and the new `Stack.Group` runs a function as a group and aborts it on an error or panic. `BeginGroup`, `EndGroup`, `SetClean` and `Clear` return an error: `ErrBusy` while a command runs, where they panicked or marked the wrong state (a refused `SetClean` also drops the old mark, so a save from inside a command never leaves an undone document looking saved), and `EndGroup` returns `ErrNoGroup` instead of panicking. `Clear` leaves open groups open, but empty. `MaxBytes` 0 now means the new `DefaultMaxBytes` (256 MiB) instead of no limit, and sizes are asked again after Undo and Redo. `ErrHistoryLost` tells that a failed rollback dropped the history, also to every `AbortGroup` around it; a command that panics now drops it too. New: `Stack.Busy`. Fixed: aborting an empty group lost a clean mark in the redo history, and `BeginGroup` did not call `OnChange`. RadUI's `widget.DocumentController` stays modified when it is saved from a running undo command, and New or opening a file from one panics before the document is replaced.
- app/build (#75, new, Experimental): `Builder.WindowsInstaller` and `AppSpec.WindowsInstaller` write a setup program for Windows, `Name-VERSION-windows-ARCH-setup.exe`, which installs the program for one user without administrator rights. `WindowsInstallerOptions` adds files, lets the program uninstall itself, and has a `Sign` hook for Authenticode.
- app/install (#75, Experimental): `Options.Program` installs a file of `Options.Files` instead of the running program, and `Options.Uninstaller` names the one that "Installed apps" runs (Windows only; for setup programs). Install on Windows now refuses, before it writes anything, file names that Windows would not keep as written and two that differ only in case. `Installation.DesktopShortcut` says whether the Desktop shortcut is still there, so an update can keep it. Uninstallers that earlier uninstalls left in Temp are removed by the next Install or Uninstall. `Options.Confirm` checks what is installed once nothing else can change it. The record is no longer rewritten for each file, and an install of many files can be uninstalled (its record could grow past what Find reads). A setup program's update removes files the new version does not have.
- sys/assoc (#75, Experimental): `CheckWindows` reports on any system which file types and URL schemes Windows would refuse.
- app/install/setup (#75, new, Experimental): the setup program and its `uninstall.exe`: Windows' own task dialog, or `--silent` with exit codes; it asks before it replaces a newer version, and refuses to run with administrator rights.
- net/lsp (#181, Experimental): `ServerConfig` says how to run a language server and for which files; it finds the program as the user's shell would, and starts it in the project root that `FindRoot` picks. The library ships no list of servers.
- sys/launcher, sys/trash, text/ocr: share one COM helper on Windows; no change in behaviour (#61).
- app/instance (#180, behaviour change on Windows): works on Windows, where `Lock` and `Start` returned `ErrUnsupported`. A later launch also lets the running one bring its window to the front. RadUI programs with `AppOptions.SingleInstance` therefore keep to one copy on Windows too. The files are in `radgo\instance` in the user's LocalAppData folder, so there is one instance per user across sessions (#219).
- sys/notify: `Options.StartOnClick` keeps notifications clickable after the program has ended, on Windows: they stay in Notification Center, and a click starts the program again and arrives in `Events` (#61, Experimental). `IsActivation` recognizes such a start.
- sys/fswatch: on Windows, polling no longer reports an error for a file that is deleted while a virus scanner holds it; it is sent on Errors, once, only when it lasts 2 seconds (#170). Watches with a directory handle report it at once, as before.
- sys/fswatch: documented that on Windows writes without Sync to an open file may be reported only at close, so a slow save of that kind is not folded into one change by Debounce; the atomic-save test no longer fails when a runner stalls (#188).
- sys/nowplaying (Windows): `Options.DesktopEntry` is now the AppUserModelID of the media session, so a program installed with a Start Menu shortcut that carries it (app/install with the same `App.ID`) can be named in the media controls instead of "Unknown app". Without `Options.Window` only; not yet seen on a real machine (#115).
- net/mailmsg: a header line that holds encoded words is at most 76 characters long, the limit of RFC 2047, not 78 (#85).
- app/cron: `Schedule.Prev` no longer loops forever for a time before 1970 in a time zone that consists only of a rule, such as one made by hand (#117).
- text/vt: `Screen.HistoryEdits` counts the changes to lines that are in the history already, for programs that keep a drawing of them (Experimental).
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
- media/matroska: fixed `Reader.Seek` reading far more than the file holds on many tiny clusters (gigabytes for a 400 KB file): a short step back now uses the read buffer instead of seeking the source (#184).
- media: the `Seek` of the ogg, matroska and mp4 readers takes a time less than 0, for the packets that a cut file has from before its start; it was taken as 0. media/flac and media/mp3 use it, so `SeekFrame` finds the start of such files (#141).
- media/ogg: in a cut file, the packets from before the start have times less than 0, as Opus packets had; Vorbis, FLAC and Theora packets were all given 0. The writer stores such times, too. The times of an Opus file of one page whose last packet is cut short begin at 0 (#141).
- media/ogg: after a `Seek`, Theora frames and Vorbis packets have the same times as before it, the headers of other tracks are no longer given as packets, and in a chained file whose groups have the same serial number a `Seek` stays in its group, once the next one was read (#141).
- media/ogg: the writer marks the page of a last packet that is cut short as the end also when that page is full, so the length is not lost (#141).
- media/audio/dsp (#20, new, Experimental): filters over any `audio.Source`: `Resampler` (any sample rate to any other), `Remix` (channels by speaker layout, such as 5.1 to stereo), `Gain` (dB, with a limiter that never passes full scale), `Tempo` (0.5x to 3x without a change of pitch) and `Mixer` (inputs come and go while it plays; `Close` releases them all). Gains and speed can change while another goroutine reads. After a seek, `Reset` of the last filter resets the whole chain.
- sys/elevate (#88, Experimental): `Start` and `Serve` work on macOS too, through Authorization Services and its password dialog. The helper must be in a folder that only root can change, which `/Applications` is not: install it under `/Library`. The location check reads macOS access lists and refuses network volumes, and `Serve` restarts the helper with a fixed environment, no other open files and root as its only user.
- math/geom (#89, Experimental): `Polygon.Triangulate` splits a valid polygon with holes into triangles that cover it exactly, as indices into its own vertices. No points are added, and the result is the same on every platform.
- storage/filesync (#24, new, Experimental): keeps two local folders in step, in both directions. `Sync` brings over what is new, changed, renamed or deleted since the last sync; `Plan` shows it first and writes nothing. A file is replaced or deleted only after it was moved aside and found unchanged, and old versions stay in `.filesync-old` for 30 days. Different changes on both sides give a conflict copy. A sync that would delete many files, or whose one folder is suddenly empty, stops with a `DeleteError` until `Plan.AllowDeletes` is set. An interrupted sync is made good by the next one, and files that it had only moved do not count as deletions then either. A file that does not fit on the disk is reported (`ErrDiskFull`) and the others are synced. What cannot be looked at is reported with the system's own error, and names that Windows lists but does not open, such as `aux`, are skipped with `ErrName`. The `._` files that macOS keeps on FAT and exFAT drives are left out on a Mac. SFTP and WebDAV are to follow.
- net/lsp (#64, Experimental): semantic tokens. `Document.SemanticTokens` asks for the whole document, `SemanticTokensDelta` gets only what changed from servers that can give that, and `SemanticTokensRange` asks for a part. Tokens carry byte spans, a type and modifiers. `DocumentOptions.OnSemanticTokensRefresh` tells when the server wants to be asked again. `Options.MaxSemanticTokens` (100,000) limits an answer; it no longer counts against `MaxItems`. Checked against gopls 0.25 and clangd 18.
- unicode/segment: `WordsOptions` finds words with a dictionary, so Thai, Lao, Khmer and Myanmar text splits into words instead of characters (#90, Experimental). It takes the same dictionary as unicode/linebreak, such as `linebreak/dict`, and gives ICU 78's words on about 24,000 lines, but never breaks inside a character, as ICU does in a few of them. `Words` is unchanged.
- text/buffer: `Snapshot.NextWordOptions`, `PrevWordOptions` and `WordAtOptions` take the same options (#90, Experimental).
- image/svg (#92, Experimental): colour emoji in text. COLR (versions 0 and 1), CBDT and sbix glyphs are drawn in colour, as new `Glyph` nodes in the render tree, with the opacity of the fill and stroke, in clip paths, masks and filters too. An emoji takes the platform's emoji font unless a family listed by name has it, a symbol such as ☀ is plain unless only a colour font has it, U+FE0F and U+FE0E ask for colour and text style, and a `FontSource` is asked for the family `emoji`. A `FontSet` now also opens fonts that have only bitmaps. A program that walks the tree with its own renderer must draw `Glyph` nodes. Not drawn in colour: SVG-in-OpenType glyphs. Keycap emoji (1️⃣) are drawn in colour on macOS too, whose font has no colour glyph for the digit alone.
- image/gfx/colorglyph (#92, new, Experimental): the colour glyph painter of RadUI's text, moved here: `Font.Draw`, `Bounds` and `Rasterize`, with the same limits on each glyph, and `Options` to bound the work of many.
- font/color: `PaintOptions.Walked` counts the paint tables a `Paint` visits (#92, Experimental).
- unicode/emoji: `Group.NameIn` gives an emoji group's name in about 130 languages, from CLDR's character labels (#94, Experimental). A program that uses it grows by about 20 KB, and by 150 KB if it did not use intl/locale before.
- image/tiff: reads CCITT fax pages, compressions 2, 3 and 4 (#91).
- doc/pdf: `Reader.DecodeImage` turns an image in a PDF into an `image.Image`: bit depths 1 to 16, grey, RGB, CMYK, Indexed, CalGray, CalRGB and ICCBased colours, Decode arrays, stencil masks, soft masks and colour keys, from Flate, LZW, CCITT fax and JPEG data (#91, Experimental). ICC profiles are not applied; `Reader.ImageICC` returns them. JPEG 2000 and JBIG2 give an error that matches `errors.ErrUnsupported`.
- doc/pdf: fixed the PNG predictors for pixels that do not fill whole bytes, such as three samples of 4 bits; `ReadStream` returned wrong data for them (#91).
- sys/ffi: on macOS `SetStubTrigger` makes the method stub call a C function the next time one given selector is called (#123, Experimental).
- text/regex: the test that scans count against the default budgets counts steps instead of comparing two timings, which failed on a slow 386 runner (#125).
- doc/pdf, image/tiff: documented that JPEGs with restart markers in a scan of one subsampled component (such as progressive ones with 4:2:0 or 4:2:2 chroma, or baseline ones like that with a scan for each component) can fail to decode, a limit of Go's image/jpeg; `Reader.DecodeImage` reports them as `ErrUnsupportedImage` instead of a malformed file (#144).
- media/matroska: without Cues, `Seek` no longer reads clusters twice while going back for a key frame or stops its search at one damaged, too large Timestamp, and a `Seek` that found a key frame before damage in the target's cluster no longer fails: `ReadPacket` reports the damage after the packets before it (#149).
- font/fontconfig: a relative `<include>` is also looked up in `/etc/fonts` (or the system's own configuration directory), as fontconfig does, so a configuration elsewhere that includes the system's no longer loses the rules of `conf.d`. It comes before the directory of the top-level file (#153).
- font/fontconfig: a `qual="not_first"` test fails when the first family matches, also if a later one matches too, as fontconfig does (#154).
- media/ogg: in a chained file whose groups use the same serial number, `Seek` and the durations stay in the first group's track before the next group is read; it is looked for with a few short reads, which can miss it when page sizes vary very much. Opening a seekable Ogg file now reads a bit more (up to about 1 MiB, or a few MiB when one of several tracks ends long before the others) (#156).
- font/sysfont: an installed font is found by each of its family names: a localized one (文泉驛正黑), a style's longer one ("Inter Display Black"), and, as in fontconfig, without its spaces ("DejaVuSans") (#164).
- image/gfx/filtergraph, image/svg: `feDiffuseLighting` and `feSpecularLighting` no longer get weaker the larger the picture is drawn: the surface slope, `surfaceScale` and the light positions are all taken in user units, and lit points are pixel centres, as in Chrome (#173). At scale 1 point and spot lights change by half a pixel.
- sys/assoc (Linux): registering and removing changes only the program's own entries in mimeapps.list (at the target if it is a symbolic link, which stays), so comments, line ends, missing semicolons and blank lines stay byte for byte; an earlier default stays in the list behind the program and is the default again after removal (#177). If the list cannot be written (a link into the read-only Nix store), `RegisterContext` does the rest and returns an error that matches the new `ErrDefaults`; app/install completes and reports it in the new `Installation.DefaultsErr`.
- app/install (Linux): after Uninstall, or a reinstall without file types, the desktop database (mimeinfo.cache) no longer lists the program: it was rebuilt before the menu entry was removed or rewritten (#178).
- net/lsp (#121): the clangd interop test passes with clangd 21 and later. Those give no definition from inside a statement that holds an undeclared name; the client was not at fault.
- app/instance (behaviour change): `Start` takes over when the running copy ends or quits before it has answered, and its error no longer matches `ErrRunning` when a copy that holds the lock cannot be reached. A program that exits on `ErrRunning` lost the arguments then (#200). The new `Instance.StopListening` (Experimental) is for a copy that is quitting: it stops taking messages, closes unanswered ones without a reply, and keeps the lock until `Close`, so a later launch waits while it saves (#202). The error of `Call` and `Send` for a copy that closes without an answer now matches `ErrNotRunning` (use `errors.Is`).
- app/instance: arguments and folders that are not valid UTF-8 reach the running copy unchanged (#199), and an error such as too many open files no longer ends `Messages` for good (#201).
- app/install (Windows): an update may change the case of `App.Name`; it was refused as a change of the folder (#193). An empty Publisher or Homepage is removed from Installed apps (#195).
- app/build: `Step.Inputs` follows a folder that is a symbolic link; it counted as empty, so the step stayed cached when its files changed (#196).

### RadUI
- window (macOS, #116): while a modal window is open, Cmd+Q no longer asks to quit when the app's Quit item (`MenuRoleQuit`) is disabled (`MenuItem.ForModal`, Experimental, tells that from one disabled only for the dialog) or another menu item has the key; that item's key arrives as a KeyEvent. A `ShortcutEditor` that is recording gets Cmd+Q, Cmd+H, Cmd+M, Cmd+W and the other keys the menu bar takes: `Window.SetShortcutCapture` and `widget.ShortcutCapturer` (both Experimental).
- a11y, widget (#68, Experimental): screen readers can tell bold, italic, strikethrough, code, spelling errors and links in a RichEditor, on Linux, Windows and macOS, and headings and lists on Windows. New `Text.Runs`, `TextRun`, `TextAttr` and `TextBlock`; each link is a child node that can be followed.
- a11y: on Windows a text field says through UI Automation's IsReadOnly text attribute whether it can be edited; Narrator called editable fields "read-only".
- widget/lspedit (#181, Experimental): `Servers` runs the language servers of an app from a table, one per server and project root. A server that is not installed is reported as such (`StatusNotInstalled`) and not restarted; `Workspace` gains `Status` and `Restart`, `Binding` gains `Workspace`, and `Close` now waits for a server that is still starting. With no server running, the editor keeps its own completion. The `lspedit` example holds such a table and opens any file.
- widget/print (#50, Experimental): `Widget` and `PDF` print on macOS, through the system's print panel as a sheet on the window and PDFKit. `ParentOf` names the window there too. The app goes on while the panel is open and the job runs.
- window: on macOS a window with a sheet of the system's own gets no input, as with a modal window, and keys reach the sheet. Keys for other native windows of the app (such as the About panel) reach those too; they were dropped.
- text, widget (#163): on Linux and the BSDs, text in windows follows the desktop's text settings, so it looks as sharp as in the desktop's own apps. With hinting on (slight, medium or full; all are drawn as slight), the tops and bottoms of Latin, Greek and Cyrillic letters are on whole pixels (`text.Renderer.Hinting`, `HintingSlight`); with a subpixel order of RGB or BGR, text on opaque pixels uses the red, green and blue stripes of the screen (`text.Renderer.Subpixel`, `LCDFilter`). Layouts are the same with and without. Hinted text gets neither gamma correction nor stem darkening on those systems, unless one of `NoTextGamma` and `NoStemDarkening` is set. `Theme.NoTextHinting` and `Theme.NoSubpixelText` switch it off. macOS, screenshots by `Root.Paint` (no subpixels) and by widgettest (neither), printing and export are unchanged. Settings are read when the program starts. New, all Experimental: these fields, `widget.TextRenderingHost` for hosts that are not a window, `window.Window.Subpixel`, `sysfont.Rendering` and `gfx.Mask.LCD`.
- text, widget (#163): text in windows on Windows is drawn as Windows draws its own: tops and bottoms of letters on whole pixels, horizontal strokes at least a pixel thick, ClearType where the user has it on (`window.Window.Subpixel` says so, also for BGR and turned screens, and a change shows at once), and coverage corrected by a curve measured from Windows' text in place of the 60% rule of 0.3.1, so dark text is slightly lighter and light text about as before; the curve applies to all one-coloured text drawn on Windows, screenshots included. `Theme.NoTextHinting` and `NoSubpixelText` switch the first two off, `NoTextGamma` and `NoStemDarkening` together the last.
- widget: selected text no longer shows faint lines between letters.
- window: on Windows a drop now asks the app about the point of the release when no drag move named it, so it cannot go to what was under an earlier point (#172).
- window: on Windows and X11 a drag out of the window whose button goes up while the app is busy is no longer lost: `StartDrag` takes it, and it is dropped where the button went up, on Windows on the app's own windows only (#172). On Wayland `StartDrag` reports false when the button is up already; before, the `DragEndEvent` never came. A click or a press that waits behind such a drag no longer takes over its drop (#187).
- a11y, widget (#65, Experimental): screen readers on Windows can scroll and can tell a table cell's row and column. New UI Automation patterns Scroll, ScrollItem, Grid, GridItem, Table and TableItem; new `a11y.Node.Scroll`, `Grid` and `Cell`, and requests `ScrollTo`, `ScrollBy` and `ScrollIntoView`. The Linux and macOS adapters ignore them. Column headers no longer count as content.
- widget: double click, Ctrl+Left, Ctrl+Right, Ctrl+Backspace and Ctrl+Delete work on real words in Thai, Lao, Khmer and Myanmar text, in every text field and editor, and screen readers read the same words (#90). Before, each character was a word. With `-tags radui_nodict` it stays that way.
- text: `Layout.ClusterAt` finds the character drawn at a point (#145, Experimental).
- widget: a double click selects the word of the character under the pointer (#145). On the right half of a word's last letter it selected the space or word after it, and it went wrong where left-to-right and right-to-left text meet. A drag by words to the left takes in the whole word it reaches, and in a selectable `RichText` "don't" is one word.
- CodeEditor: `SetTokens` colours names by their meaning over the styler's colours and under decorations, and `Tokens` returns them (#64, Experimental). Tokens follow edits, and a word typed on keeps its colour. Only lines that look different are laid out again.
- widget/lspedit (#64, Experimental): names get the colour of what the language server says they are, on top of the syntax highlighter's colours. `Options.NoSemanticTokens` turns it off, `Options.SemanticStyle` gives other looks, and `ThemeStyle` makes one from a syntax theme.
- widget/emojipicker: the group names follow the locale of `Options.Annotations`. Names set in `Options.Strings` still win (#94).
- window: on macOS, colours are shown as sRGB, as web browsers show them. On the wide-gamut displays of Macs every colour was too strong.
- text: on macOS, Lao text takes the font macOS has for it, not Arial Unicode MS, whose vowel signs and tone marks stood beside their letters.
- widget/terminal (#63, Experimental): box drawing characters, block elements, Braille patterns and the Powerline separators are drawn by the widget to the exact cell, so lines join across cells and rows at every scale. `Options.FontBoxDrawing` uses the font's glyphs as before.
- widget/terminal (#63): only the rows that changed are painted again, and scrolled rows are copied. In a grid of 200 by 60 cells, a frame after one changed line takes 0.15 ms instead of 9 ms, and after one line of scrolling 2 ms instead of 9 ms. The cursor blinks when the program asks for it. A row partly scrolled off no longer draws over what is above or below the terminal, and a glyph taller than its row is cut at the row's edge.
- widget: scrolling under the image of a drag no longer leaves copies of it behind, and a part of a scrolled view that is scrolled away, changed and scrolled back before the next frame is painted (#63).
- widget: `FindBar` takes a `RichEditor` (#93). A replacement keeps the formats and link of the text it replaces, Replace All is one undo step, and `SetMaxLength` and `SetReadOnly` are respected. In a TextArea, Next no longer stays at a match that ends inside a character made of several code points, Replace replaces such a match, and Replace All keeps a selection between two matches on its text.
- widget: `RichEditor` no longer drops the text after a `|` typed into a table row that has all its cells; it is written escaped (#93).
- widget: `RichEditor` formats Markdown as it is typed: `**bold**`, `*italic*`, `~~struck~~`, `` `code` ``, and `# `, `- `, `1. `, `[ ] `, `> ` and ` ``` ` at a paragraph's start (#66). It is **on by default**; set `Autoformat` to false to turn it off. Undo right after gives the typed text back.
- widget: `RichEditor` has `SetStyler`, `Styler`, `Restyle`, `IsCode` and `Replace`, so a `spellcheck.Checker` can mark its misspelled words, and it now uses the `ContextMenu` an app sets (#66, Experimental).
- widget/spellcheck: `MenuFor` and `AddWordTo` work with any `Target`: a `TextArea`, `RichEditor` or `CodeEditor` (#66, Experimental). In a read-only editor the menu's suggestions are disabled; they changed the text before.
- widget: text pasted into `RichEditor` from Word, Word Online and Google Docs keeps bold, italic, struck and typewriter text, nested and numbered lists and checklists (#66). Bold text from Google Docs came in plain, and Word's lists as paragraphs with a bullet character.
- window (macOS, #172, #187): a drag whose button goes up while the app is busy is no longer lost: `StartDrag` takes it, and it is dropped where the button went up, on the app's own windows only.
- window (macOS, #123): a drag of text, files or pictures that starts in the app no longer freezes it while the pointer is over its windows, and can be dropped there: the window gets its `DropEvent`s, also when the drag was outside and comes back. The app still stands still while the pointer is outside. Other programs see the drag once the pointer rests there for a moment or the button goes up; before, a quick drag out could freeze the app until the next click (#226).
- window (macOS, #120): text and files dragged out of a window show at the pointer too, as the first line of the text and the file's icon.
- window (macOS, #116): a drag inside the app ends when a file panel took its release, the first pen press after a pen drag arrives as a press, and a right press together with the release of a drag no longer cancels the drop.
- widget/chart: a chart in a small box keeps its plot: a legend that would squeeze out a bar or line chart's plot is left out, `Donut` moves its legend or leaves it out to keep a ring of 64 pixels, and no legend or label runs past the edge. `Donut` also leaves out centre text that does not fit its ring, at default sizes too. The charts example wraps its row, so the bar chart no longer disappears and the donut is no longer cut off in a narrow window (#174).
- window (#119, #120): on macOS an image dragged out of a window (`Window.StartDrag` with an `image/` type) follows the pointer as a small picture. If the drag has no `text/uri-list`, the image is also offered to other apps as a file, for copying only, so Finder and web pages take the drop. The file is in the temporary folder; it is deleted unless another app took the drag, and then macOS clears it.
- examples/lspedit: the syntax and semantic token colours follow light and dark, also when the desktop changes while it runs; they were always the light ones, hard to read in dark mode (#179).
- widget: a moving drag image no longer leaves faint pixels of its shadow behind (#124).
- widget: links in `RichEditor`, `RichText` and Markdown views can be read with any accent colour: an accent too dark or light for its background keeps its hue and is made lighter or darker until it reaches a contrast of 4.5 to 1 on the page, in table cells and, in `RichEditor`, over find highlights (#175).
- widget: links can be read under a text selection in `RichEditor`, `RichText` and Markdown views, and under a `FindBar` highlight in the last two: the part of a link that is filled keeps its hue and is made lighter or darker until it reaches a contrast of 4.5 to 1 on the fill (#176). New in package text for this: `Renderer.DrawRichColors` and `ColorRange`, which draw a rich layout with other colours for parts of its text (Experimental).
- window: on Windows virtual files dropped on a window, such as Outlook attachments and messages or files in a zip folder, arrive as a `text/uri-list` of files (#65, Experimental). They are written on the drop to a temporary folder that is removed when the App closes, at most 1,000 entries and 1 GiB a drop, with names made safe and each file marked as from the Internet. A link, as from a browser, is still dropped as the link.
- examples, docs: the gallery, the other examples, Notes and the quick starts call `App.Close` when their loop has ended. Without it, a program on Windows left the folder of its drops and drags in Temp (#65, #119).
- window: on Windows the first drop or drag of an App that makes temporary files also removes the ones of programs that crashed or did not call `App.Close` (#65, #119).
- window: on Windows an image dragged out of a window (`Window.StartDrag` with an `image/` type and no `text/uri-list`) is offered as a file too, for copying only, so Explorer and web pages take the drop (#119). The app's own windows are still offered the image alone. The file is temporary: deleted when the drag is cancelled or the app itself takes it, else when the App closes.
- window: on Windows a picture dragged from Edge or Chrome is offered as a picture, not only as its link and HTML (#65, Experimental). The browsers carry it as a virtual file (FileGroupDescriptorW and FileContents). A single virtual file with the name of a picture, from any source, is offered under the type its name stands for, such as `image/jpeg`, and a JPEG, GIF or WebP as `image/png` too, converted when the app takes that (up to 2^24 pixels). Files on disk are dropped as files, as before.
- text: `Catalog.Monospace`, which the code editor and terminal use, passes over a proportional monospace default (Vazirmatn in an Arabic locale on Fedora) for a fixed-width font, keeping it as a fallback; a font chosen in the desktop's settings stays (#155).
- widget: `RichEditor` writes the list numbers it shows. A list that starts again at another number, such as `7)` after `1.`, is written as a list of its own instead of joining the one before and being renumbered (#142).
- widget: in `RichEditor`, redo of Tab over several code lines selects those lines again instead of leaving a bare caret (#143).
- widget: `RichEditor` keeps the text of unused link reference and footnote definitions in edited source, also next to used ones, however many there are: one used definition no longer keeps the others from becoming text, a label in a code span or title no longer counts as a use, and a second footnote definition of a label is kept as text and does not take over from the one that is read (#150).
- widget: two cases where a tooltip could still come up over an open menu are closed: the mark tips of `CodeEditor` keep to the same rule as other tooltips, and a tooltip does not come back while a popup of its widget is open (#169).
- widget: `RunApp` with `SingleInstance` runs when the copy that held the lock ends before it has taken the arguments; it returned an error (#200). A launch while the running copy is quitting waits for it and runs in its place; the running copy answered it, and what it wanted opened was lost (#202). The Notes app does the same.
- widget: RichEditor writes a nested list item that holds only line breaks as an empty one. Its parent became a heading when the Markdown was read again (#203). Two numbered lists in a row that both start at 1 stay two lists (#204).
- widget: screen readers on Linux and macOS no longer read hidden columns, or the old column order, in a table's rows (#210).
- widget/lspedit: a file opened just after the language server ended gets its features when the server is back (#205).
- window (Wayland): a drop that cannot be read is no longer reported to its source as done, after which the source of a move may delete the file (#207). A second drag ends an unfinished first one with a `DragEndEvent` (#208).

## Fixes after 0.3.2, first released in 0.4.0

### RadUI
- window (macOS): after an Open or Save dialog the window that had the keyboard has it again. Keys did nothing until the user clicked the window (#225).

## 0.3.2 (2026-12-23)

Fixes for 0.3.1. Release notes: [release/v0.3.2-notes.md](release/v0.3.2-notes.md).

### RadLib
- NOTICE now carries the notices of LittleCMS 2 (image/icc), libavif (image/avif) and libyaml (encoding/yaml), whose ports have been in the library since before 0.3, and points to the notices kept in sys/ffi/dynlink and text/textenc. Programs that ship NOTICE should take the new copy.
- text/vt (#158): with bash from 5.3 on, typing a line taller than the window key by key no longer leaves a copy of its first rows in the scrollback at each key where the shell's drawing reaches the terminal in more than one piece (it writes 1024 bytes at a time). Rows whose text is one piece repeated exactly (dots, one line printed again and again) are never taken for such a copy, as they could be a job's output: a typed line like that keeps its copies.

### RadUI
- window (Windows): changing light or dark mode, the accent colour, text size, contrast or animations in the system's settings reaches a running app. The message was awaited in a window that never gets it (#186).

## 0.3.1 (2026-12-23)

Fixes for 0.3.0, mostly how small text looks. Release notes: [release/v0.3.1-notes.md](release/v0.3.1-notes.md).

### RadLib
- text/vt (#158, #151): when a shell at its prompt clears the whole screen (Ctrl+L, and bash from 5.3 on before it draws a typed line taller than the window again), the rows above the prompt go into the history instead of being erased. The rows of the line itself that are already in the history are removed when the drawing that comes with the clear is the old one again, so a resize or a key leaves no copy of the line's top; in any other case they stay. A drawing that comes in more than one `Write` is such a case, so typing key by key can still leave copies, as in 0.3.0. It applies while no line break but the prompt's own has come since the shell drew, and not with `SetClearKeeps`; otherwise, and for any other program, the clear is as before. zsh is only known to be at its prompt after a resize.
- sys/service, sys/autostart, sys/assoc: a program started from a terminal or launcher that is itself an AppImage no longer registers that AppImage instead of itself when `Exec` is empty. It inherits the variable `APPIMAGE` from there, which now counts only when the program really runs from that AppImage, as in app/install and app/update (#157). A program whose own AppImage was moved or deleted while it runs now gets an error instead of registering a path that does not exist. A wrong entry that sys/assoc already wrote stays until the program calls `Unregister` and `Register` again.
- app/install, app/update: a program is known to run from an AppImage also when the temporary folder is reached through a link with `--appimage-extract-and-run`, and when the AppImage's start script sets `APPDIR` to a folder inside it (#157).
- font/sysfont (Linux, BSD): where the UI font chosen in the desktop's settings is not installed, `SansSerif` and `Preferred("system-ui", …)` give the substitute that `fc-match` and Qt pick. On Fedora with KDE's font set to Segoe UI that is Adwaita Sans; it was Cantarell (#162).
- storage/kv: `Open` creates a database again where a crash left its file unfinished while it was being created, also when an earlier version left it. Such a file failed with "the file is shorter than its 2 pages" until it was deleted. A file of at most two pages with nothing but zero bytes counts as unfinished too; every other file that is not a database still gives a `CorruptError` and is not written to (#167).

### RadUI
- widget, widget/dock: a floating panel's tab can be dragged out of its small window sideways, not only up or down. `TabBar.OnDragOut` is now also asked when the pointer is out of the window and more than one bar height past an end of the bar. So a tab of a docked group at the window's edge, pulled that far out sideways, now floats too, as it did above the window (#159).
- widget/emojipicker: ":shortcode" completion offers the shortest shortcodes first, and those of one length in the picker's order, so ":thu" offers thumbs up before thumbs down and ":hea" the heart first (#165).
- widget: a press of a mouse button, or a popover or menu opening, hides a widget's tooltip until the pointer has left the widget, so it no longer comes up over the popover that a click opened (#166).
- text: light text on Linux and the BSDs, and all text on Windows, no longer looks bold and blurred at small sizes on screens at scale 1. Of the two effects new in 0.3.0, gamma correction and stem darkening, light text on Linux and the BSDs now gets neither; on Windows no text gets stem darkening, light text gets 60% of the gamma correction and dark text none. Light means the text's own colour, whatever is behind it. Dark text on Linux and apps that set `NoTextGamma` or `NoStemDarkening` are unchanged; set both for plain text.
- text: on macOS, text has the weight AppKit gives it. Strokes are drawn wider by up to 0.69 device pixels, depending on the size and on the lightness of the text, in place of gamma correction; black text was about 20% too light at usual sizes, white text less so.
- widget: changing or recolouring a label could leave a faint trace of a letter's edge just outside it.
- widget/terminal (#161): scrolling up with the wheel stays on its text while output runs and the scrollback is full. The glide kept aiming at a fixed offset while lines dropped off the top, and the view went along with the output.
- widget: a click on a control that the edge of a ScrollView partly cuts off is no longer lost: a press moves the focus without scrolling the content under the pointer. A text widget scrolls to its caret when the user then starts to type. Tab, SetFocus and accessibility still scroll at once (#168).
- window: on macOS Command-A, C, X, V and Z work in the text fields of the Open and Save dialogs, in apps with and without menus of their own. They did nothing there.

## 0.3.0 (2026-12-22)

The old v2.1 line. Release notes: [release/v0.3.0-notes.md](release/v0.3.0-notes.md). It also holds the 0.2.x fixes in the next section.

### RadLib
- sys/tray (Windows): the menu opens at the icon also in a program that declares no DPI awareness; with display scaling it opened in the corner of the screen (#113). The threads behind sys/tray, sys/notify, sys/hotkey, sys/idle, sys/power and sys/nowplaying are now per-monitor DPI aware, whatever the process declares.
- sys/assoc (Windows): `Unregister` also removes an extension's key under `HKCU\Software\Classes` when nothing else is left in it (#112).
- sys/elevate (#21, new, Experimental): run a helper with administrator rights through the system's own prompt, pkexec on Linux and UAC on Windows (macOS returns `ErrUnsupported`, planned for 0.4), and talk to it over a private framed channel. `Start` returns a `Helper` whose `Call` sends one command at a time with progress; the helper, usually the same program, calls `Serve` first in `main` with a fixed set of commands. `Start` refuses a helper that the user could change (`ErrInsecurePath`), so a per-user install cannot elevate itself. `Serve` refuses `GODEBUG`, sets a fixed environment, lifts the caller's resource limits (Linux), and ends when the caller goes away, after 2 minutes without a call or after its maximum lifetime. The real prompts have not run yet (0.3 smoke list). sys/win32 gains the shell, token, security, named pipe and process calls it needs.
- app/settings `Open`, app/logging `OpenFile`, app/crash `Init`, app/instance `Lock` and `Call` (**behaviour change**, #21): they return an error in a process that sys/elevate started as a helper (its first argument is `--radlib-elevated-helper`), so nothing with administrator rights writes to the user's folders. Other processes see no change.
- app/update: `Managed()`, and with it app/install's `ErrManaged`, no longer trusts `SNAP` and `FLATPAK_ID` inherited from a terminal that is itself a Snap or a Flatpak: the program's own executable must lie in the snap, or the process run inside a Flatpak sandbox (#81).
- sys/assoc (Linux, BSD): the temporary file for the desktop file, the MIME package and mimeapps.list has a random name and is always made new, so a link planted under the old fixed name (`<ID>.desktop.tmp`) is no longer written through (#82).
- app/install (#19, new, Experimental): per-user install without administrator rights. Linux: the AppImage this process runs from, or the program plus `Files`, goes to `~/.local/share/<ID>` with a desktop file, hicolor icons and an optional `~/.local/bin` link. Windows: `%LOCALAPPDATA%\Programs\<Name>`, Start Menu and Desktop shortcuts through `IShellLinkW` with the app ID as AppUserModelID, and an "Installed apps" entry under HKCU. macOS: the bundle moves to `/Applications` (or `~/Applications`). File types go through `sys/assoc`; a reinstall with the same types leaves the user's default apps alone. `Uninstall` removes only what the install record lists that still has the content Install wrote, and only folders Install created; it never runs elevated (`ErrElevated`). app/update: `Target()` uses `$APPIMAGE` only when this process runs from that AppImage (#74). sys/win32: `SHGetKnownFolderPath` and `RegSetDWORD`.
- doc/markdown: `RenderMarkdown` writes a `Node` tree back to Markdown that parses to the same tree, and `ErrInvalidTree` reports a tree it cannot write (#41, Experimental; nil options mean GFM).
- app/cron: `Schedule.Next` no longer loops forever when its search reaches 31 December of a leap year in a zone with daylight saving time, when the program is built with a Go release that has golang.org/issue/81583 (before 1.26.12, and 1.27.0 to 1.27.4).
- intl/datetime: Europe/Dublin is named Greenwich Mean Time again from the clock change in October to 31 December of a leap year, also on a Go release that has golang.org/issue/81583; it was named Irish Standard Time.
- storage/kv: a file with a long free list no longer grows exponentially while a read transaction stays open beside many commits (#83).
- sys/term/lineedit, sys/term/progress: resizing the terminal no longer leaves copies of the prompt or of the bars, blank rows, or erased output above them (#105). They are drawn again once the size has stopped changing for 0.3 seconds, not for every size on the way; keys wait until then. Text that wraps is left to the terminal to wrap, so a terminal that reflows keeps it as one line. Text or bars taller than the window are cut to its height. On xterm, which does not reflow, a resize no longer erases the lines above the prompt. Under tmux a prompt on the first row of the window no longer leaves a copy of itself in the history for every key. On the classic Windows console, whose window can come to rest below the cursor when it is a row or two high, the window is brought back to the cursor before a draw, so no copy stays there either. A window made so short that the top of the prompt or of the bars scrolls off it no longer leaves a copy when it is made taller again: while nothing but the size changes the prompt is not drawn in such a window, and bars stand still for up to three seconds. What stays: a key typed or output written while the top is scrolled off, or bars in a window that stays too small for them, leave that top in the scrollback as one copy; a terminal that moves the cursor to the next row when the text before it fills a row exactly at the new width keeps a copy of the first row; and under tmux a prompt or bars near the top of a pane can lose their first row to the history when the pane gets narrower, as tmux pushes rows off the top where other terminals use the free rows below.
- text/vt (#105, new): `Screen.ResizeAtRedraw` gives the screen a size that it takes only when the shell's redraw for that size shows in the output, with `CancelResize`, `ResizePending`, `TakeResized`, `FinishResize`, `SettleRedraw`, `SetRedrawSign` (`RedrawErases` for bash, `RedrawErasesScreen` for zsh) and, for a Windows pseudo console that paints its whole screen again after every size, `SetRepaintsOnResize` and `RepaintDone`. A shell goes up by the rows it counted when it last drew, so a grid that has already rewrapped those rows makes it erase output or leave copies of its prompt; this way the grid and the shell agree at every step. Rows of a prompt taller than the window that are in the history are dropped when it is drawn again, as long as no line break has come since the shell started to draw but the prompt's own; after any other output the rows are held back, and put back unless the new drawing shows their text. `Screen.Resize` (**behaviour change**): a taller screen whose text reached the bottom row takes lines back from the history, as it did when the width changed, instead of adding blank rows at the bottom.
- sys/pty (new): `Canonical` reports whether a pty's terminal reads input a line at a time (Linux and macOS; `ErrUnsupported` on Windows).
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
- media/matroska: `Seek` works in files without Cues whose clusters begin with a CRC-32, such as the ones ffmpeg writes to a pipe. It went to the last cluster, whatever the time (#129).
- net/mailmsg: a long word or parameter after a short folded line goes to a new line too, instead of making that line longer than 78 characters (#133).
- text/ansi: `Wrap` ends the styling of a line also after a malformed colour such as `CSI 38;1;31 m`. The codes after it were not seen, so their styling went on into what is printed next (#140).
- media/matroska: `Seek` goes to the first of several packets with the same rounded time, so that going back to the start no longer skips audio frames shorter than the file's time unit, usually 1 ms (#130).
- media/matroska: `Seek` in a file without Cues goes back to an earlier cluster when the one before the time starts between two key frames, as in H.264 files that ffmpeg writes to a pipe. It stopped at a frame that cannot be decoded by itself (#146).
- font/sysfont: `Preferred`, `SansSerif` and `Monospace` rank the families of the fontconfig configuration as `fc-match` does: one whose font lacks the letters of the language comes last, unless it is asked for by name. On Fedora 45 the default sans-serif, serif and monospace fonts were Arabic ones, and RadUI drew monospace text in a proportional font where the desktop names no monospace font. In a locale whose letters the first font lacks, such as a Japanese or Arabic one, the default is now a font for that language where the configuration has one (#152). Rules for a language such as `ja` now count in its locales, such as `ja_JP`, and for tags such as `ja-JP` and `zh-Hant`; Japanese text could get a font with Korean letter forms.

### RadUI
- widget/terminal: resizing a `View` no longer leaves copies of the shell's prompt, blank rows or lost output in the scrollback (#105), also with a typed line that wraps, a prompt of several rows, a window a row or a column small, a window tiled to half the screen and back, and a terminal floated out of a dock and put back. The pty gets each new size at once and the text keeps rewrapping during a drag; with bash or zsh at its prompt the grid takes each size when the shell's redraw for it arrives, and gives up after 2 seconds on a shell that does not answer. Every other program (a script, fish, a full-screen program, a program with its own line editor) gets each size at once on a grid that rewraps everything, as before. On Windows the pseudo console's repaint after each size is matched with what the grid held, so rows that scrolled off a small window come back into the scrollback once. What stays: zsh and bash in a window shorter than their prompt can keep one copy of a prompt row where it cannot be told from output; output of a background job that has no line break at all and arrives while the prompt is taller than the window can be taken for the typed line; cmd.exe can leave up to 4 copies of the typed line after one big jump; steady output during a drag on Windows can repeat a line; progress bars drawn while a Windows window is a row high leave extra bar rows.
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
- window (macOS): a window whose size changes quickly no longer ends the app with "pixel buffer too small for surface". When macOS still held all three of the window's buffers in older sizes, the next frame was drawn into one of those.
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
- a11y (macOS): VoiceOver reads the letter or line the caret moves to in a text field, and calls the field "edit text". Text fields answer for ranges, lines and positions of their text, and take a new selection or text from an assistive technology. Password fields do neither (#110).
- a11y (macOS): when a dialog opens, in the window or in its own, VoiceOver says its title, that it is a dialog and its message after the button that has the focus (#110).
- a11y (macOS): a list that selects one item at a time tells VoiceOver which item the arrow keys are on, as native lists do, in the emoji picker too (#110).
- window: on macOS a window lays out and paints while the user drags its border, and posted functions run; the app stood still until the button was let go, so a terminal, for example, wrapped its lines only then (#105). The border no longer sticks a little to the edges of other windows on the way, which AppKit does in its own resize loop.
- window, widget: clicks no longer stop working after a window was resized on macOS (#104). The outer points of the content belong to the window's resize border too, and AppKit keeps the mouse-up of a press there, so the button counted as held for good and the widget clicked next (a text area, say) got every later click. A press that AppKit takes for a resize, or for the traffic lights of a custom title bar, is no longer reported (a click on the border is reported when the button goes up, as macOS 27 decides only at the first drag); a press whose mouse-up got lost another way, or that became a drag and drop, is released; and on every platform a new press of a button that a `Root` still counts as held ends the old press.
- window (macOS): a change of light and dark, the accent colour, Increase contrast or Reduce motion in System Settings is reported at once as an `AppearanceEvent`; it was noticed only when another window got the keyboard. The charts example's Dark switch, the widgets example's one on the Theme page and Notes' Dark Mode item show the current look, also after the system changed it (#109).
- window (macOS): Cmd+Q while a modal window (a dialog in its own window) is open asks every window to close, as the Quit item in the application menu does. It did nothing when the app had a menu item of its own with that key (#111).
- window (macOS): when a dialog or tool window that has the keyboard closes or is hidden, its owner gets the keyboard back. After a dialog no window had it, so keys did nothing until a click (#111).
- widget: the focus ring or shadow of a widget no longer stays on the screen when a parent moves or drops it, such as the shadow of a closed toast above one that still shows (#137).
- widget/terminal: the focus ring of an `Output` lies inside the widget. Its outer half was drawn outside, where it was missing or stayed behind when the focus came or went (#139).
- widget: the thumb of a scroll bar is never longer than its track. In a view lower than 26 pixels it was drawn outside the view, and a terminal left parts of it there (#138).
- widget: with `Root.Transitions` on, the focus ring or shadow of a widget at the edge of a page goes along with the page's fade or slide instead of leaving parts on the screen (#147).
- widget: `RichEditor` no longer drops the text of an edited footnote or other kept source that became a link definition nothing refers to, when it has more text in its paragraph, is in a quote or is written twice (#134).

## Fixes after 0.2.1 (2026-12-22)

Made on `main` for a 0.2.2 that was not released on its own. They are in 0.3.0.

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
