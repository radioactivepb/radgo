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

## Unreleased (0.3)

Branch `v0.3` (the old v2.1 line).

### RadLib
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
- net/lsp (#13, Experimental): a Language Server Protocol 3.17 client. `Start` runs a server (gopls, clangd) in its own process group and keeps the end of its standard error; `Client.Open` follows a `text/buffer` and sends its edits as UTF-16 changes, one version per edit call. Diagnostics, completion and resolve, hover, signature help, definition, declaration, type definition, implementation, references, rename, formatting and code actions answer through `Pending` and carry byte spans for the version they were asked at; `Document.MapOffset` and `Document.Apply` move them to the current text. `ApplyFile` edits files that are not open. Checked against gopls and clangd. Semantic tokens wait for 0.4.
- net/jsonrpc: `Conn.Start` sends a request and returns a `Pending` at once, so a caller can queue requests in order without a goroutine each (#13, Experimental).
- text/buffer: `Buffer.WatchEdits` reports each edit call as one batch of changes, after the fact, for a client that must number versions (#13, Experimental).
- sys/term/lineedit (#15, Experimental): `Options.NeedMore` runs without the editor's lock and may call `Writer` and `SetPrompt`; it deadlocked `ReadLine` and `Close`. `Editor.Writer` holds a line written in pieces until its line break while `ReadLine` runs, as `progress.Display.Writer` does, instead of showing each `Write` as a line. A width-model query cut short by the context or `Close` is asked again by the next `ReadLine`.
- net/mailmsg (#18, new, Experimental): builds mail messages (RFC 5322 and MIME) with a text body, an HTML body or both, inline images (`cid:` links) and attachments. Non-ASCII names and subjects are written as RFC 2047 words, file names with RFC 2231 (and an RFC 2047 `name=` for Outlook), domains in IDNA form; bodies are 7-bit safe. `Envelope` gives the SMTP envelope; Bcc addresses are never written to the header. Header values with CR, LF or other control characters, and addresses that need quoting, are refused.
- net/mailsubmit (#18, new, Experimental): an SMTP submission client for ports 587 (required STARTTLS) and 465 (implicit TLS). The zero TLS mode is safe and there is no "STARTTLS if offered" mode. AUTH through `auth/sasl` (PLAIN, LOGIN, CRAM-MD5, XOAUTH2, OAUTHBEARER), with a fresh token from an `auth/oauth2` TokenSource at each Dial; PIPELINING, SIZE, 8BITMIME, SMTPUTF8 and enhanced status codes. `Send` is all or nothing: a refused recipient resets the transaction and returns a `RecipientError`. `SendMessage` and `SendMail` send a `net/mailmsg` message. EHLO says "localhost" unless `LocalName` is set. Checked against aiosmtpd and a fake server; XOAUTH2 and OAUTHBEARER are not yet tested against a real server.
- doc/markdown: with TaskLists, a list item starting with an escaped or entity-written bracket (`\[x] a`, `&#91;x] a`) is no longer read as a task item; it is text, as in cmark-gfm (#514).
- sys/screenshot (#23, new, Experimental): still screenshots as `*image.RGBA`. `Screen`, `Area`, `Window` and `Monitors` use X11 on X11 sessions, GDI on Windows (per monitor DPI aware for the call, `PrintWindow` for windows) and CoreGraphics on macOS (sRGB, the Screen Recording permission, own windows without it); on Wayland `Screen` uses the xdg Screenshot portal. `Pick` opens the desktop's own picker (the portal, `screencapture -i`). Image files written by other processes are size-checked before decoding (`Options.MaxPixels`).
- sys/portal: `Screenshot` and `PickColor` (#23, Experimental). `Screenshot` returns the path of the file the desktop wrote and accepts only a local `file:` URI.
- sys/nowplaying (#22, new, Experimental): one API for the system's media controls and media keys. A Session reports the current track (title, artists, album, length, cover from a URL or image bytes), status, position, shuffle and repeat, and gets play, pause, toggle, stop, next, previous, seek, jump to a position, shuffle, repeat and raise through `On…` callbacks that run one at a time on one goroutine. MPRIS through sys/mpris on Linux and the BSDs, SystemMediaTransportControls on Windows, MPNowPlayingInfoCenter and MPRemoteCommandCenter on macOS. One Session per process. Windows and macOS have not run on a real machine yet.

### RadUI
- widget/emojipicker (#44, new, Experimental): an emoji picker. `Picker` shows a search field (names and keywords in the app's locale), a category bar, a grid with a recent section, a preview line and a skin tone button; a right click, long press, Menu key or Shift+F10 opens an emoji's skin tone variants, including mixed tones. `ShowFor` opens it at a text widget's caret and inserts the pick, `ShowAt` only reports it (reactions). Shift keeps it open. Tone and recent list come and go through `Options` and callbacks, so the app saves them; a recent list read back is checked. Emoji the fonts cannot draw as one colour glyph are hidden (`CanDraw`, `Options.Show`). `Suggest` completes `:shortcodes` in a `TextField`.
- widget: `TextInserter`, `InsertText` and `InsertText` methods on `TextField`, `TextArea` and `CodeEditor` put text at the caret as one undo step, refused whole when it would pass `MaxLength`, fail the `Filter` or meet a read-only widget (#44, Experimental). `RichEditor` is a `TextInserter` too.
- widget: `GridView.ClickActivates`, `OnHover`, `OnCursor`, `OnScroll`, `CursorTile` and `TopSection`, for pickers and launchers (#44, Experimental).
- widget: `Base.ShowPopoverNear` shows a popover at a rectangle, such as a caret, that still takes the widget's theme and direction (#44, Experimental).
- widget: a paste or typed text cut at `MaxLength` now ends at a whole character (grapheme cluster), so an emoji sequence, a flag or a letter with its accents goes in whole or not at all; it could leave half of a family emoji. When nothing fits, a selection is kept instead of deleted. A Tab or Shift+Tab over several lines in a `TextArea` that would pass `MaxLength` is refused whole; it was cut, losing the end of the lines (#44).
- widget: `RichEditor` (#41, Experimental), a styled text editor for mail and chat composers: bold, italic, strikethrough, code, links and pictures in paragraphs, headings, bulleted, numbered and task lists, quotes and code blocks. It reads and writes Markdown, `Block`s and HTML, copies Markdown, HTML and plain text, pastes them (pasted HTML and Markdown lose raw HTML and unsafe addresses), and keeps Markdown it cannot show as formats (tables, raw HTML, footnotes) as source. `FormatActions` gives its commands with shortcuts and icons; `TextFormat`, `ParagraphFormat` and `MaxRichIndent` go with it. New `Strings` entries in every shipped language; `examples/composer` shows it. Markdown typed as you go, spell checking in the editor and paste from Google Docs and Word are planned for 0.4.
- widget/icon: `Strikethrough`, `NumberedList`, `Checklist` and `Quote` (#41).
- widget/terminal (#43, new, Experimental): `Output`, a read-only view of ANSI-coloured output with follow and scroll lock, writers for any goroutine with a bounded queue, selection, copy, OSC 8 links and FindBar search; and `View`, an interactive terminal on a `sys/pty` program (`Start`) or any stream (`Attach`) with keys through `vt/keys`, mouse reports, IME, bracketed paste, focus reports and OSC 52 set only through `OnClipboard` (reading the clipboard is never allowed). Images and shell-integration UI are not drawn (0.4). Example: `go run ./radui/examples/terminal`.
- widget/chart (#40, new, Experimental): charts for dashboards and reports. `LineChart` (numbers or times on x, several series, gaps for NaN, an optional area fill, a live window with `Axis.Span`), `Sparkline`, `BarChart` (grouped, stacked or horizontal), `Gauge` (arc or ring, threshold levels) and `Donut` (up to 8 slices, the rest folded into "Other"). Data lives in `Series`, a bounded ring buffer (10,000 points by default) that redraws its charts when appended to. Ticks are placed at round steps and at calendar steps for times (DST-safe), labels follow `Root.Locale`, long lines are thinned per pixel column, and hover shows a tooltip. Each chart has a spoken summary, arrow-key stepping with announcements, and "Copy data" (tab-separated). Colours come from `Palette` (light and dark), slot 0 is the theme's accent. Known gaps: the words charts make up themselves (the spoken summary, "Other", "Copy data") are English, and apps replace them through `SetDescription`, `SetOtherLabel`, `PointLabel` and `Base.ContextMenu`; on macOS and Windows numbers and dates are en-US unless the app calls `Root.SetLocale`; painting 8 lines of 10,000 points at 1200 by 400 and scale 2 takes about 40 ms. Checked with headless and golden tests only. Example: `go run ./radui/examples/charts`.
- widget/dock (#42, new, Experimental): dock panels for IDE-style editors and CAD apps. Tab groups and splits around an optional center widget; the user drags a tab or a group's grip onto a tab strip, a group's side, the center's sides or the window's edge, or uses the group's menu, and F6 moves between groups. A panel dragged out of every window, or floated from the menu, opens in a tool window of its own and docks again when dragged back. `Layout` is plain data (toml and json tags) for the app's settings, with each floating window's size and place; `SetLayout` checks a saved or hand-edited one against depth, node and window limits. Example: `radui/examples/dock`. Not yet checked on real desktops.
- window: tool windows (#42, Experimental): `Options.ToolWindow` for an owned window that is not modal and stays out of the task bar (X11 utility type, Windows `WS_EX_TOOLWINDOW`, macOS floating level without a child window, Wayland `set_parent` without xdg-dialog), and `Options.ScreenX`, `ScreenY` and `Positioned` to open a window at a desktop position (not on Wayland). `DragEndEvent` gains `Kind` (`DragEndDropped`, `DragEndCancelled`, `DragEndUnknown`) and the end point where the platform gives one.
- widget: `Root.OpenToolWindow` and `ToolWindowOptions` (#42, Experimental) show a widget in a tool window driven by the owner Root, with unused keys going to the owner's shortcuts and Actions; `ErrNoToolWindow` where the host is not a window. `TabBar.OnDragOut` and `TabBar.TabRect` let a tab be dragged out of its bar, and `Drag.DroppedOutside` and `Drag.DropPoint` tell whether a drag ended outside every window of the app, and where.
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

## Unreleased (0.2.2)

### RadLib

- `text/regex`: Oniguruma `\b` and `\B` take about half the time.

- `storage/kv`: a file with a long free list no longer grows exponentially while a read transaction stays open beside many commits (#83).

- `sys/fswatch`: a directory deleted inside a recursive watch is no longer sometimes missed on macOS.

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
