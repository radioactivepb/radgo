# Upgrading radgo, from 0.2.1 up to 0.7

For an app that requires any `git.radon.win/radon/radgo` from v0.2.1 on. Read the sections for the versions after yours: [0.3](#03), [0.4](#04), [0.5](#05), [0.6](#06), [0.7](#07). An app on 0.6 only needs the last one. Coming from radlib-go or radui-go, start with [upgrading-from-0.5.md](upgrading-from-0.5.md) (0.5) or [MIGRATING.md](../MIGRATING.md) (2.0).

For 1.0, `go get git.radon.win/radon/radgo@v1.0.0` in place of the version below, and read [upgrading-from-0.6.md](upgrading-from-0.6.md) after this.

## Steps

Import paths do not change.

```bash
go get git.radon.win/radon/radgo@v0.7.0 && go mod tidy
go vet ./...
```

Then run your tests and use the app. Most of what changed is behaviour.

**Credit FreeType.** From 0.4, `radui/text` hints text by rules and constants taken from FreeType, under the FreeType License. A program built with RadUI has to mention the FreeType Project in its documentation or its About window, for example: "This software is based in part on the work of the FreeType Team (https://freetype.org)." The full text is in [NOTICE](../NOTICE), section U6.

## What can stop compiling

This is up to 0.6; [0.7](#07) has its own list. Up to 0.6, only Experimental packages broke:

- `radlib/image/svg`: `Filter.Primitives` and `Primitive` are removed. A filter is now a typed `filtergraph.Graph`.
- `radlib/sys/hotkey`, Windows only: `Manager` is no longer comparable (no `==`, no map key).

And if you were on 0.3, because these did not exist in 0.2.1:

- `radlib/text/linkify`: `DefaultSchemes` is a function. Write `linkify.DefaultSchemes()`; to link other schemes, set `Options.Schemes`.
- `radlib/app/undo`: `Stack.BeginGroup`, `EndGroup`, `SetClean` and `Clear` return an `error`. A plain call still compiles; a use as a `func()` value (such as `t.Cleanup(s.Clear)`) or through an interface of your own does not.
- `radlib/doc/xlsx`: `Rule.Operator` and `Validation.Operator` are an `Operator`, `Validation.Type` a `ValidationType`, `Validation.ErrorStyle` an `ErrorStyle` and `Threshold.Type` a `ThresholdType`. String literals still compile; a `string` variable needs a conversion, such as `xlsx.Operator(s)`.
- `radui/widget`: `CodeEditor.ShowInfo` takes options instead of two bools. `ShowInfo(name, off, w, true, false)` is `ShowInfo(name, off, w, &widget.InfoOptions{Above: true})`, the second bool is `Hover`, and `false, false` is `nil`.
- `radlib/text/glob`: `SyntaxError.Pos` is now `Offset`.

## 0.3

The [0.3.0 release notes](../release/v0.3.0-notes.md#upgrading-from-021) have the full list. Check these first:

- **Text looks different.** It is drawn with gamma-correct coverage, and small text has slightly darker stems (not on macOS). Tests that compare pixels need new images, or `Theme.NoTextGamma` and `NoStemDarkening`.
- **Built-in text follows the system language.** Pin it in tests that compare it, or call `Root.SetStrings` with `widget.StringsFor` of an English tag.
- **Windows input methods** need text input enabled. A custom widget that never calls `Window.EnableTextInput` gets no IME text.
- **Windows** has native popups (`Root.NativePopups = false` turns them off) and drag and drop.
- **Windows system packages now work:** `sys/keyring`, `autostart`, `idle`, `power`, `hotkey`, `notify`, `tray`, `pty` and `assoc` no longer return `ErrUnsupported` or `ErrUnavailable` (`power.Read` returned an empty status).
- **Windows secrets:** if your app fell back to its own file when the keyring was unsupported, it now asks an empty Credential Manager and saved logins look lost. Read the old file once, store it in the keyring, check it reads back, then remove the file.
- `TextField.Replace` that would pass the maximum length is refused whole.
- On Linux the default UI font is the desktop's setting.
- If you use `app/build`, add `zz_appbuild_windows_*.syso` to `.gitignore`.
- A `storage/kv` bucket that has used `NextSequence` cannot be read by kv before 0.2.1.
- Programs grow by about 580 KB for Thai, Lao, Khmer and Myanmar word lists; `-tags radui_nodict` leaves them out.

## 0.4

This includes the 0.3.1 and 0.3.2 fixes. [CHANGELOG.md](../CHANGELOG.md) has everything.

- Double click and Ctrl+arrows work on real words in Thai, Lao, Khmer and Myanmar, and a double click on the right half of a word's last letter now selects that word.
- On Windows, pictures dragged from Edge or Chrome arrive as pictures. On macOS, dragged images follow the pointer and can be dropped in Finder.
- `media/matroska` `Track.Duration` no longer counts the samples hidden at the start, and `CodecDelay` is rounded correctly.
- `media/ogg`: in a cut file, packets from before the start now have times below zero.
- A renderer of your own for `image/svg` trees has to draw the new `Glyph` nodes (colour emoji).
- `storage/kv` can reopen a database that a crash left half created.
- **Text on Linux and the BSDs looks different.** It follows the desktop's settings for hinting and subpixel order, so tests that compare pixels of a window need new images, or `Theme.NoTextHinting` and `Theme.NoSubpixelText` for the 0.3 look. Layouts, printing and export do not change; a picture made with `Root.Paint` is hinted but has no subpixel colours.
- **Text on Windows looks different too:** whole pixel rows and ClearType, as Windows draws its own. The same two switches turn it off.
- **Colours on Macs** are exact now; on their wide-colour displays they were a little too strong.
- **`cad/dwg`:** AutoCAD crashed on every DWG written before 0.4. Write those drawings again from their source; `Read` no longer reads old files of more than about 700 objects.
- **One running copy on Windows.** `app/instance` and `AppOptions.SingleInstance` work on Windows now; they returned `ErrUnsupported` there, so such an app ran as many copies as were started.
- `app/instance`: when a copy holds the lock but cannot be reached, `Start` no longer returns an error that matches `ErrRunning` and may take over instead. `Call` and `Send` can return a wrapped `ErrNotRunning`; test with `errors.Is`.
- `widget/print` and `sys/elevate` work on macOS, where they returned an error.

Only if you were on 0.3, because these did not exist in 0.2.1:

- **`RichEditor` formats Markdown as you type, and this is on by default.** Set `Autoformat = false` if your app should keep the typed characters.
- Pasting from Word and Google Docs into `RichEditor` keeps formatting and lists.
- `net/mailmsg` header lines with encoded words are at most 76 characters.
- `sys/service`: `Config.Systemd` no longer accepts `ReloadSignal`. Use `Config.Reload`.
- `app/undo`: `AbortGroup` ends only the innermost group. An `EndGroup` without a group returns `ErrNoGroup` where it panicked. `Options.MaxBytes` 0 means `DefaultMaxBytes` (256 MiB) instead of no limit; a negative value means no limit.
- A negative limit in the options of `text/diff`, `text/glob`, `net/jsonrpc` and `text/semver` means no limit; it meant the default. Use 0 for the default. `text/glob` still caps a negative `MaxBraceDepth` at 1,000 levels and `MaxBraceExpansions` at `math.MaxInt32`. A negative `bcrypt.CompareOptions.MaxCost` means 31; it refused every hash.
- `text/diff`: `LimitError.Limit` is the bare field name, such as `MaxElements`, not `Options.MaxElements`.

## 0.5

No API was removed. One change can stop a build: `cad/drawing.Layer` (Experimental) has new fields, so a `Layer` literal without field names must name them. The [0.5.0 release notes](../release/v0.5.0-notes.md#what-behaves-differently) list what behaves differently. Check these first:

- **Text on Macs is San Francisco**, not Helvetica Neue, and takes a little more or less room. Look at layouts with fixed widths.
- **Dropped files are copies on Linux** when the app calls `Window.AcceptDrop`. An app with windows of its own that takes what is dropped calls `Window.AcceptDropMove`. For the widgets of package `widget`, a drop from another application is always a copy.
- **Folder sync** (`storage/filesync`) puts a small marker file in each folder and asks, with a `*DeleteError`, before it deletes or replaces files for a folder without the right one. Handle `DeleteError.Unmarked`. The first sync with 0.5 writes the markers and cannot check the folders yet: run it with the right ones in place, and call `Apply` also when the plan is empty.
- **CAD layers:** to give a layer that was read another colour, reset its `ACI` too; changing `Color` alone no longer does it.
- **PDF files:** `LoadFont` and `AddFont` refuse fonts whose license forbids embedding, with `ErrNotEmbeddable`.
- **Windows:** a copy of a single-instance app run as administrator is an instance of its own.

## 0.6

No Stable API was removed. The [0.6.0 release notes](../release/v0.6.0-notes.md#what-behaves-differently) list what behaves differently. Check these first:

- **Struct literals without field names** stop a build where the struct has new fields, such as `window.ScrollEvent`, `widget.PointerEvent`, `widget.KeyEvent` and `pack.App`. Name the fields.
- **app/build:** `ForgejoRelease` is `Release`, `Checksums` takes options before its steps (pass nil), and the `Default...` names for runtimes are functions. File names of releases have only ASCII letters, digits and `. _ + -`: look at your download links and zsync patterns.
- **widget/dock:** `Options{NoFloat: true}` is `Options{Floating: dock.FloatNone}`.
- **See-through windows:** an app that sets `Options.Translucent` now is see-through on Windows and macOS too.
- **Touchpads:** a scroll ends in a `ScrollEvent` whose `DX` and `DY` usually are 0. Code that steps by their sign must check for zero.
- **Quitting on Macs:** a program without windows has to end on a `QuitEvent`, which now also comes from the Dock and at log out.
- **Screen reader tests:** an item of a list in a document is `"• first item"`, where it was `"first item"`.
- **Pasting on Linux:** `Paste` can return before the text is in.

## 0.7

From 0.6.2 or older, also read "Upgrading" in the [0.6.3 release notes](../release/v0.6.3-notes.md#upgrading).

What breaks:

- **text/vt/keys** (Experimental, #546): a key is a `keys.Code` in place of a `uint32`, in `IsModifier`, `USRune`, `KeyForRune`, `KeyForRuneShifted` and `Input.Key`. `KeyEsc` is `KeyEscape`, and `KeyLeftMeta` and `KeyRightMeta` are `KeyLeftSuper` and `KeyRightSuper`.
  - `Encode(code, mods, modes)` is `Encode(USKey(code, mods), modes)`, or `Encode(Key{Code: code, Mods: mods}, modes)` for a key that types nothing. With Ctrl+Shift some keys send what xterm sends now: `#`, `$`, `%`, `&` and `*` for 3, 4, 5, 7 and 8, where a control character came, 0x7f for `/` (it was 0x1f), and 0x1e for `` ` `` (it was `~`).
  - `EncodeRune(r, ctrl, alt)` is `Encode(Key{Plain: r, Typed: r, Text: string(r), Mods: Mods{Ctrl: ctrl, Alt: alt}}, modes)`. `EncodeRune` returned nil for Ctrl with a character that has no control code, and callers went on to `Encode` with the key's code. `Encode` does all of that itself: give the `Code` and `Position` too, and Ctrl with a Cyrillic letter sends the control character of that key; for other characters it sends the character.
  - A key that types needs its `Text`. Without it, and without Ctrl or Alt, `Encode` sends nothing. This holds for the keypad's digits too.
  - `EncodeKitty(k, flags)` is `Encode` with `Modes.KittyFlags`, `EncodeModifyOther` with `Modes.ModifyOtherKeys` and `EncodeKeypad` with `Modes.AppKeypad`. `KittyKey`, `KittyKeypadText`, `KittyModifier`, `KittyCodeForSym` and the constants `KittyEscape` to `KittyISOLevel5Shift` are gone: give the `Code`.
  - `USText(code, shift)` is `USKey(code, Mods{Shift: shift}).Text`. The old `Key` type is gone; the new one of that name is what `Encode` takes.
  - The new `Key` has other fields than the old one. `Code` is the key, not its character, and `Base` is gone. The old `Key{Code: 'a', Shifted: 'A', Text: "a"}` is `Key{Code: keys.KeyA, Position: keys.KeyA, Plain: 'a', Shifted: 'A', Typed: 'a', Text: "a"}`. Look for `Code: 'a'`: it still compiles and means another key.
  - `KittyKey(code, mods)` is `USKey(code, mods)`. `KittyKeypadText` of a keypad key is `USKey(code, keys.Mods{}).Text`. `KittyModifier(code)` is `IsModifier(code) || code == keys.KeyNumLock || code == keys.KeyScrollLock`. `KittyCodeForSym` has no replacement: pick the `Code` yourself. `USText(code, shift)` is `USKey(code, keys.Mods{Shift: shift}).Text`.
  - The `Kitty...` constants are gone. `KittyEscape` is `KeyEscape`, `KittyLeftControl` and `KittyRightControl` are `KeyLeftCtrl` and `KeyRightCtrl`, and each of these is the `Code` with `Key` in place of `Kitty`: `KittyEnter`, `KittyTab`, `KittyBackspace`, `KittyInsert`, `KittyDelete`, `KittyLeft`, `KittyRight`, `KittyUp`, `KittyDown`, `KittyPageUp`, `KittyPageDown`, `KittyHome`, `KittyEnd`, `KittyCapsLock`, `KittyScrollLock`, `KittyNumLock`, `KittyPrintScreen`, `KittyPause`, `KittyMenu`, `KittyF1`, `KittyF13`, `KittyKP0`, `KittyKPDecimal`, `KittyKPDivide`, `KittyKPMultiply`, `KittyKPSubtract`, `KittyKPAdd`, `KittyKPEnter`, `KittyKPEqual`, `KittyKPSeparator`, `KittyKPLeft`, `KittyKPRight`, `KittyKPUp`, `KittyKPDown`, `KittyKPPageUp`, `KittyKPPageDown`, `KittyKPHome`, `KittyKPEnd`, `KittyKPInsert`, `KittyKPDelete`, `KittyKPBegin`, `KittyMediaPlay`, `KittyMediaPause`, `KittyMediaPlayPause`, `KittyMediaStop`, `KittyMediaFastForward`, `KittyMediaRewind`, `KittyMediaTrackNext`, `KittyMediaTrackPrevious`, `KittyMediaRecord`, `KittyLowerVolume`, `KittyRaiseVolume`, `KittyMuteVolume`, `KittyLeftShift`, `KittyLeftAlt`, `KittyLeftSuper`, `KittyRightShift`, `KittyRightAlt`, `KittyRightSuper`.
  - The Codes are not in a row where the old numbers were, so `KittyF1+n` or `KittyKP0+n` needs a table. `KittyF25` to `KittyF35`, `KittyMediaReverse`, the left and right Hyper and Meta keys and the ISO Level3 and Level5 Shift keys have a `Code` too; `Encode` sends them under the kitty protocol only.
  - From a window: `radui/widget/terminal/keymap.Key(event, text)`, with the text of the `TextEvent` after it (in 0.7 `Key(event)`, and the text goes in `Text`).
- **text/vt and text/vt/keys, names** (#547):

  | Before | Now |
  |---|---|
  | `vt.MouseEncoding`, `vt.MouseX10`, `MouseUTF8`, `MouseSGREnc`, `MouseURXVT`, `MouseSGRPixels` | `keys.MouseFormat`, `keys.FormatX10`, `FormatUTF8`, `FormatSGR`, `FormatURXVT`, `FormatSGRPixels` |
  | `vt.Modes.MouseSGR` | `MouseEncoding == keys.FormatSGR` |
  | `vt.Modes.KeyFlags`, a `uint8` | `vt.Modes.KittyFlags`, a `keys.KittyFlags` |
  | `vt.KeyDisambiguate`, `KeyEventTypes`, `KeyAlternates`, `KeyAllAsEscapes`, `KeyText` | `keys.KittyDisambiguate`, `KittyEventTypes`, `KittyAlternates`, `KittyAllKeys`, `KittyText` |
  | `vt.ColorOverrides.HasCur` | `HasCursor` |
- **text/vt/keys** (Experimental), the mouse: `EncodeMouse(code, x, y, press, sgr)` and `EncodeMouseAs(f, code, x, y, press)` are `EncodeMouse(Mouse{…}, f)`, with `keys.FormatSGR` or `keys.FormatX10` for `sgr`. The button is a `MouseButton`. `MouseShift`, `MouseAlt`, `MouseCtrl` and `MouseMotion` are gone: set `Mods` and `Motion`, and `Release` where `press` was false. For `FormatSGRPixels` the position goes in `PixelX` and `PixelY`; both can always be given.

  ```go
  keys.EncodeMouseAs(f, keys.MouseLeft|keys.MouseMotion|keys.MouseShift, col, row, true)                          // before
  keys.EncodeMouse(keys.Mouse{Button: keys.MouseLeft, Motion: true, Mods: keys.Mods{Shift: true}, X: col, Y: row}, f) // now
  ```
- **text/vt** (#548): `SetEraseStartsPrompt(true)` and `SetRedrawSign(RedrawErasesScreen)` are `SetShell(ShellZsh)`. `SetEraseStartsPrompt(false)` and `SetRedrawSign(RedrawErases)` are `SetShell(ShellBash)` for bash, else `SetShell(ShellOther)`. The type `vt.RedrawSign` is gone with them.
- **sys/elevate** on Windows: an app and its helper must both be built with 0.7. With only one of them, `Start` fails after the prompt.
- **sys/atomicfile**: a link that another user put in a shared folder such as /tmp is refused with an error matching `fs.ErrPermission`.
- **sys/pty** (Experimental): `Open` and `Start` return a `*pty.Pty` for the controller side, not an `*os.File`. `pty.SetSize(ptm, ws)` is `ptm.SetSize(ws)`, and `Size`, `ForegroundPgrp` and `Canonical` are methods in the same way. For the terminal side, which is still an `*os.File`, use `sys/term.Size`. `Read` ends with `io.EOF` on every system, so a check for `syscall.EIO` can go. For a read deadline or a call of your own, `ptm.File()` gives the `*os.File` on Linux and macOS, and nil on Windows. Look for type assertions: `rw.(*os.File)` on a pty kept in an interface still compiles and no longer matches. For a read deadline, `ptm.SetReadDeadline(t)` works on Windows too.
- **auth/oauth2** (was Experimental): `NewLoopback(state, issuer)` is `NewLoopback(state, &oauth2.LoopbackOptions{Issuer: issuer})`, and `state` must not be empty. `Config.AuthorizeLoopback(ctx, open, opts...)` is `AuthorizeLoopback(ctx, open, nil, opts...)`. In `Introspection`, `Exp`, `Iat`, `Nbf`, `Sub`, `Aud`, `Iss` and `Jti` are `Expiry`, `IssuedAt` and `NotBefore` (each a `time.Time`), `Subject`, `Audience` (a `[]string`), `Issuer` and `ID`. `DeviceAuth.Interval` is a `time.Duration`, not a number of seconds. `DeviceAuth` and `Introspection` have no JSON names any more, so one that an older version saved does not read back whole.
- **auth/oidc** (was Experimental): `IDToken.CheckNonce` is `VerifyNonce`. `EndSessionURL(hint, client, redirect, state)` is `EndSessionURL(&oidc.EndSessionOptions{IDTokenHint: hint, ClientID: client, PostLogoutRedirectURL: redirect, State: state})`.
- **net/webdav** (was Experimental): `Resource.Status` and `Prop.Status` are `StatusCode`, and `Resource.Length` is `Size`. `PropPatch` has one more argument, a `*Conditions`: pass nil.
- **net/download** (was Experimental): `DefaultMaxDispositionLength` is `MaxDispositionLength`.
- **text/fuzzy** (was Experimental): `WithinDistance` and `DefaultMaxDistanceCells` are gone. They only ever returned an error; for typing mistakes use `text/fts`.
- **encoding/ics** (Experimental): `Time` has a field `Time` in place of an embedded one: `t.Format(...)` is `t.Time.Format(...)`. `Rule.WeekStart` is a `WeekStart` whose zero is Monday (it was Sunday): leave it out for Monday, and write `ics.WeekStartOn(time.Sunday)` for another day.
- **Struct literals without field names** stop a build where the struct has new fields. Name the fields. These have new ones: `drawing.Text` (`Backwards`, `UpsideDown`), `pack.App`, `xlsx.Validation`, `portal.FileOptions`, `portal.ScreenshotOptions`, `tray.Options` (sys/tray), `vt.Options`, `keys.Key`, `keys.Modes`, `a11y.Text`, `a11y.TextRun`, `window.RendererInfo`, `widget.AppOptions`, `widget.Strings`, `print.Setup` and `terminal.Options`.
- **sys/hotkey** (Experimental): `Register` takes `*Options`. Write `&hotkey.Options{...}` where you passed `hotkey.Options{...}`, or `nil` for `hotkey.Options{}`.
- **sys/portal** (Experimental): `Open` takes a context and `OpenContext` is gone: `portal.OpenContext(ctx)` and `portal.Open()` are both `portal.Open(ctx)` (pass `context.Background()` if you have none). `OpenFile(ctx, o, multiple)` is `OpenFile(ctx, o)`, with `multiple` as `FileOptions.Multiple`; `OpenFolder` honours it too, so clear it if you reuse one `FileOptions` for both. `OpenFile`, `OpenFolder`, `SaveFile`, `Screenshot` and `RequestBackground` take a pointer to their options: write `&portal.FileOptions{...}`, or nil for the zero value. `Screenshot(ctx, parent, o)` is `Screenshot(ctx, o)`, with the parent window as `ScreenshotOptions.Parent`.
- **sys/elevate** (Experimental): `ErrCanceled` is `ErrCancelled`, spelled as in sys/portal and sys/screenshot; change the name in your `errors.Is`. The error's text says "cancelled" now. On KDE Plasma a cancelled prompt still gives `ErrDenied`, so show that one as "nothing was done".
- **script/js/ast, web/fetch, web/origin** (all Experimental): not importable now. They are sketches under `radlib/internal/sketch` until a JavaScript parser and a fetch loader use them. Nothing replaces them. A program that imports one copies the code, or stays on 0.6. For an HTTP client, use `net/http` with `net/httpcache` and `net/cookiejar`.
- **text/ocr** (Experimental): `NewBuiltin`, `Builtin`, `ErrModel` and `Options.MinConfidence` are gone until there is a trained model. `NewBuiltin` always returned `ErrModel`, so delete the call and the branch that used its engine, and use `NewWindows`. `FindText` is unchanged.
- **widget/tray** (Experimental): `Status` is now the same type as `sys/tray.Status`, a string instead of a `uint8`. `Active`, `Passive` and `NeedsAttention` keep their names, `Options.Status` and `SetStatus` take the new type, and you can drop any conversion between the two packages. The zero value is `""`, which shows as Active but is not equal to `Active`: compare with `Passive` and `NeedsAttention`, or set `Active` yourself. Code that used a `Status` as a number stops compiling.
- **sys/ffi**: `ffi.RTLD_DEFAULT` is a `ffi.Library` on macOS, as on Linux, so write `ffi.RTLD_DEFAULT.Sym(name)`. `ffi.Library(ffi.RTLD_DEFAULT)` still compiles. Code that used it as a `uintptr`, as in `Frame.Int`, writes `uintptr(ffi.RTLD_DEFAULT)`.
- **sys/dirs** (`Compare` and `Relation` were Experimental): `Relation` has a new zero value, `Unknown`, which `Compare` returns with an error instead of `Apart`. `Apart`, `Same`, `Inside` and `Holds` each moved up by one, so a number kept or sent anywhere means something else. Check the error, and where two folders must be apart test `r == dirs.Apart`, not `r != dirs.Same`. `Compare` and `Relation` are now Stable.
- **radui/widget** (snippets were Experimental): `SnippetStop.Ranges` is a `[]SnippetRange` in place of a `[][2]int`: `[][2]int{{4, 7}}` is `[]widget.SnippetRange{{Start: 4, End: 7}}`, and `r[0]` and `r[1]` are `r.Start` and `r.End`. The snippet names are now Stable.
- **encoding/uuid** (Stable from 0.7): `uuid.Nil` and `uuid.Max` are functions, as in the standard library's `uuid` of Go 1.27. Write `uuid.Nil()` and `uuid.Max()`. `NamespaceDNS`, `NamespaceURL`, `NamespaceOID` and `NamespaceX500` are functions too: `uuid.NewV5(uuid.NamespaceURL(), name)`.
- **doc/docx** (these names were Experimental): `Section.Break` is a `SectionBreak`, with a constant for each of Word's section starts (`BreakContinuous` and so on); the zero value is still a new page. `section.Break = "continuous"` still compiles; a `string` variable needs `docx.SectionBreak(s)`, and a `Break` used as a `string` needs `string(section.Break)`. `TextWith` and `MarkdownWith` take `*TextOptions`: write `&docx.TextOptions{...}`, or nil for the defaults.
- **radui/widget/print** (Experimental): `Setup` has typed fields in place of the maps `Settings` and `PageSetup`. A `Setup` saved as JSON by an older version reads as empty, so the user chooses the printer and paper once more. `PageSize` works as before.

  | Before | Now |
  |---|---|
  | `Settings["printer"]` | `Printer` |
  | `Settings["n-copies"]`, a string | `Copies`, an `int` |
  | `Settings["collate"]` | `Collate`: `print.Collated` or `print.Uncollated` |
  | `Settings["duplex"]`: "simplex", "horizontal", "vertical" | `Duplex`: `print.OneSided`, `print.LongEdge`, `print.ShortEdge` |
  | `Settings["page-ranges"]`, from 0, such as "0-2,4" | `Pages`, from 1: `[]print.PageRange{{From: 1, To: 3}, {From: 5, To: 5}}` |
  | `Settings["orientation"]`, `PageSetup["Orientation"]` | `Orientation`: `print.Portrait`, `print.Landscape`, `print.ReversePortrait`, `print.ReverseLandscape` |
  | `PageSetup["Width"]`, `"Height"`, `"Name"`, `"DisplayName"`, `"PPDName"` | `Paper.Width`, `Height`, `Name`, `DisplayName`, `PPDName` |
  | `PageSetup["MarginTop"]`, `"MarginBottom"`, `"MarginLeft"`, `"MarginRight"` | `Margins.Top`, `Bottom`, `Left`, `Right` (`Margins` can be nil) |
  | any other key | `Portal.Settings[key]`, `Portal.PageSetup[key]` (`Portal` can be nil) |
- **sys/assoc**: `RegisterContext` and `UnregisterContext` are `Register` and `Unregister`. `assoc.RegisterContext(ctx, app, types)` is `assoc.Register(ctx, app, types)`, and `assoc.UnregisterContext(ctx, app)` is `assoc.Unregister(ctx, app)`. A call of the old `Register(app, types)` or `Unregister(app)` adds a context as its first argument.
- **auth/sasl** (Experimental before 0.7): `sasl.Client` is a struct, and `NewClient` returns a `*sasl.Client`. `c, err := sasl.NewClient(mech, creds)` and the calls of `c.Start` and `c.Next` stay as they are. A variable, field or parameter of type `sasl.Client` is a `*sasl.Client`; code with its own type behind `sasl.Client` needs an interface of its own with `Start` and `Next`.
- **auth/sasl**: `Choose(offered, creds)` is `Choose(offered, creds, encrypted)`. Pass `true` over TLS, and the choice is as before. With `false`, only `CRAM-MD5` is picked (with a `Username` and no `Token`), else "".
- **net/ssh**: `DefaultHostKeyAlgorithms` is a function: write `ssh.DefaultHostKeyAlgorithms()`. The slice is yours to change; to use another list, set `ClientConfig.HostKeyAlgorithms`.
- **net/hpack, net/qpack**: `hpack.StaticTable`, `HuffmanCodes`, `HuffmanCodeLen` and `qpack.StaticTable` are not exported any more. Encode and decode with the packages' functions; a program that needs a table itself copies it from RFC 7541 or RFC 9204.
- **radui/window and radui/a11y, wider sets:** `window.Mods` is a `uint32` in place of a `uint8`, and `a11y.State` a `uint64` in place of a `uint32`, so that there is room for more flags. Code that only uses the constants and `Has` is as before. Where you keep one as a number, widen it: `uint8(e.Mods)` still compiles and would drop a later modifier, so write `uint32(e.Mods)`, and `uint32(n.States)` is `uint64(n.States)`.
- **radui/a11y** (`RequestKinds` was Experimental): it is a `uint64` in place of a `uint16`. `uint16(n.Refuses)` is `uint64(n.Refuses)`.
- **radui/widget** (`TextFormat` was Experimental): it is a `uint32` in place of a `uint8`. `uint8(e.Format())` is `uint32(e.Format())`, and "every format" is `^widget.TextFormat(0)`, not `0xff`.
- **radui/widget** (`TextRenderingHost` was Experimental): `TextRendering` returns a struct, `widget.TextRendering`, in place of three values. A host with the old method still compiles and is no longer asked, so its text is drawn unhinted in grey. Before: `func (h *host) TextRendering() (text.Hinting, text.Subpixel, text.LCDFilter) { return text.HintingSlight, text.SubpixelRGB, text.LCDFilterLight }`. Now: `func (h *host) TextRendering() widget.TextRendering { return widget.TextRendering{Hinting: text.HintingSlight, Subpixel: text.SubpixelRGB, LCDFilter: text.LCDFilterLight} }`.
- **radui/a11y** (`Node.Row` and `Rows` were Experimental): they are `Node.Pos` and `SetSize`, with the same meaning. `a11y.Node{Row: 3, Rows: 10}` is `a11y.Node{Pos: 3, SetSize: 10}`. `Cell` and `Grid` keep their `Row` and `Rows`.
- **radui/widget** (`ToolWindowOptions` was Experimental): `X` and `Y` are `ScreenX` and `ScreenY`, as in `window.Options`. `widget.ToolWindowOptions{X: 30, Y: 40, Positioned: true}` is `widget.ToolWindowOptions{ScreenX: 30, ScreenY: 40, Positioned: true}`.
- **Deprecated names are gone** (13 of them):
  - `dxf.Options` is `dxf.WriteOptions` (the new name exists since 0.5).
  - `woff.ErrTooBig` and `gifanim.ErrTooBig` are `ErrTooLarge`. `woff.DecodeMetadata(b, n)` is `woff.DecodeOptions(b, &woff.Options{MaxSize: n})`.
  - `jpegmeta.DecodeMax(r, n)` is `(&jpegmeta.Decoder{MaxPixels: n}).Decode(r)`; a negative `MaxPixels` means no limit, where `DecodeMax` took it as the default.
  - `assoc.Register` and `Unregister` without a context are gone; the names are now those of `RegisterContext` and `UnregisterContext` (next point).
  - `widget.ModCommand` is `window.ModPrimary`. For `widget.PlatformShortcut("Ctrl+S")` write `"Primary+S"` in `MenuItem.Shortcut`.
  - `staging.Activation`, `ActivationToken`, `WmDialog` and `Dialog` are the types of the same names in package `wayland`.

What compiles and behaves differently:

- **app/crash** (Experimental before 0.7): the JSON of a `Report` has no `uptime` (it was in nanoseconds). Before, read `uptime`; now take `time` minus `start`, when `start` is there. `Report.Uptime` in Go is unchanged, but it is 0 in a `Report` read from JSON.
- **doc/docx** (`Outline` was Experimental): no border is `TextBox{NoOutline: true}`, not `TextBox{Outline: "none"}`. The old line still compiles and now draws a black border. `Read` sets `NoOutline` and leaves `Outline` "", so test `box.NoOutline` where you compared with "none".
- **doc/odf**: `Sheet.Rows` also has cells with a look and no content. Rows can be longer and there can be more of them, so skip a `Cell` whose `Text`, `Value` and `Formula` are empty where you count content.
- **doc/docx, doc/xlsx, doc/odf**: files whose zip entries overlap are refused, and limits on what a small file can unpack hold in all: a document with very much repeated text or pictures can end with `ErrTooLarge` (in doc/docx, which has no such error, with `ErrFormat`).
- **net/netrc**: files are read as curl 8.23 reads them. A `default` entry that stands first hides the machines after it, and a file with a quoted value that never ends gives nothing (`Lookup` returns `ErrSyntax`). Entries with no login and no password are passed over, keywords count in any case, and only ASCII letters of a host name match in either case.
- **encoding/ics**: a time that a daylight saving change skips or repeats is read as RFC 5545 says: 02:30 on the night the clocks go forward is 03:30, where it was 01:30. `Occurrences` adds the days of a duration as calendar days. A huge `Interval` is an error.
- **intl/po, encoding/urilist, text/ansi**: `po` wraps lines and writes MO headers as GNU gettext does, so a test that compares written bytes needs new files, and `WriteMO` returns `ErrUnsupported` for `<PRI...>` macros. `urilist.FilePath` refuses "%2F". In `ansi`, BEL ends only an OSC sequence.
- **media/ogg, media/opus**: a file cut in a page header ends with `io.EOF`. An Opus seek to before the start is an error.
- **doc/xlsx**: `Rule.Priority` now decides the order of the rules in a written file.
- **app/pack, app/settings**: two `Programs` with one file name are an error. An empty map entry in the settings is kept.
- **sys/proc** (macOS): `EndTree` and `Group.Stop` on a tree with a process that you may not signal wait the grace period and return `fs.ErrPermission`. `Find` and `List` tell more about other users' processes.
- **text/vt**: `Screen.SetCellPixels` scales the images on the screen with the cells. A front end that scaled them itself has to stop.
- **cad, media/mp4**: after about 8 MiB of long texts in one drawing, the rest show as grey bars. A small mp4 file whose tables name the same data again and again is refused with `ErrTooLarge`.
- **radui/widget**: a character typed into a text field runs no menu or action shortcut that is only a character, such as "N". Menus and popovers close when the widget they belong to is removed or hidden. A modal dialog closes an open popover, except the one it was opened from. Enter in a `SpinBox` also clicks the dialog's default button. A password field with `TextField.Suggest` set no longer calls it. A `Slider` reaches `Max` also when that is not a multiple of `Step`. Whole-word search counts letters outside ASCII.
- **radui/widget/lspedit**: a language server's rename, quick fix or edit that names a file in a `.git`, `.hg` or `.svn` folder is refused as a whole. The whole path counts, so a project which itself lies below such a folder (a worktree under `.git`) takes no rename or quick fix at all.
- **radui/window, experimental names**: `App.NewCursor`, `App.ReleaseCursor`, `Window.LockPointer`, `Window.UnlockPointer`, `Window.PointerLocked`, `PointerLockEvent` and `RelativeMotionEvent` are marked Experimental now. There is nothing to write instead: they work as before, but may still change.
- **Screen reader tests:** headings of level 4 to 6 in `RichEditor` are read with their level, its checklist items have check boxes, and the check box of a task in a `DocView` is named after the task.
- **radui/window**: on Windows and macOS too, a hidden window stays hidden when it is minimized, maximized or made fullscreen. Call `Show` to show it.
- **doc/pdf**: a fax image whose `Rows` is less than its `Height` is read to `Height` rows, unless `EndOfBlock` is false. A memory budget worked out from `Rows` is too low now.
- **storage/kv/table**: times are stored to the nanosecond with their offset, and a record with a year outside 0 to 9999 is refused.
- **text/fuzzy**: scores follow fzf 0.76.0, so hits can come in a slightly different order.
- **encoding/feed, encoding/vcard**: two-digit years 50 to 99 are 19xx in a feed. A vCard's `Text` keeps the backslash of an escape it doesn't know, and a line break in a 2.1 card reads as `\n`, not `\r\n`.
- **web/pagemeta, web/html/sanitize**: URLs come out as a browser writes them (lower-case host, no default port), and `data:` URLs only for icons and images in `pagemeta`.
- **net/retry**: a negative `MaxRetryAfter` means no limit; it meant the default.
- **sys/notify** on macOS: in an .app bundle, `Send` returns an error matching `ErrUnavailable` (also `fs.ErrPermission` when the user has refused) where nothing can be shown; it returned nil.
- **auth/oauth2**: a redirect without `state` is refused. **auth/oidc**: access and logout tokens are refused as ID tokens.
- **net/socks**: "tcp4" with an IPv6 literal, and "tcp6" with an IPv4 one, are refused, as `net.Dialer` refuses them.
- **radui/widget**: `WizardPage.Next` is called for every frame, so that the button can follow the choice on the page; keep it quick and without side effects. A reorder inside a list gives its drag's `OnEnd` a `DragNone`.
- **radui/window** on Windows: signing out or shutting down sends a `QuitEvent` and a `CloseEvent` per window. An app that shows a window when it gets them holds up the sign-out until the user decides; one that shows none has 4 seconds to end.
- **radui/a11y** on Windows and macOS: the output of a focused terminal is read by screen readers. An app that announced it itself should stop, or it is heard twice.
- **radui/gfx/gpu** on Windows and macOS: the graphics driver runs in a second process, as on Linux. There it is the app's own program, started once more with the argument `gpu-helper`; it ends in the package's `init` and never gets to `main`. Package variables and `init` functions of other packages can run in it, so whatever writes a file, takes a lock or writes a log belongs in `main`. The list of processes shows the app twice.
