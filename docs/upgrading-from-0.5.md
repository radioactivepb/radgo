# Upgrading from radlib-go and radui-go 0.5 to radgo 0.5

For an app whose go.mod requires `git.radon.win/radon/radlib-go` or `radui-go` at **v0.5.x**, with no `/v2` in the import paths.

The version numbers look like a step back and are not. After 0.5 the old libraries went to 1.0, 1.1 to 1.3, 2.0 and 2.0.1. Then both moved into radgo, which restarted at 0.x: 2.0.1 became radgo 0.2.1, 2.1 became 0.3 and 2.2 became 0.4. radgo 0.5 came next and is not the old 0.5; it broke nothing that 0.4 has but literals of `cad/drawing.Layer` without field names, so the lists below, made for 0.4.0, still hold (what behaves differently since: [upgrading-from-0.2.1.md](upgrading-from-0.2.1.md#05)). So this upgrade crosses two rounds of deliberate API breaks (1.0 and 2.0) in one go.

If your app already imports `.../radlib-go/v2`, use [MIGRATING.md](../MIGRATING.md). If it already imports radgo, use [upgrading-from-0.2.1.md](upgrading-from-0.2.1.md).

## Before you start

- Start from a clean working tree, and run your tests on the old versions, so you know which failures are not from the upgrade.
- Use Go 1.26.12 or a later 1.26 release, which radgo's CI uses. The `go` line in your go.mod does not need to change.
- radgo is private. Keep `GOPRIVATE=git.radon.win`, and make sure the token your CI uses can read `radon/radgo`.

## Steps

### 1. Change the import paths

| Before | After |
|---|---|
| `git.radon.win/radon/radlib-go/...` | `git.radon.win/radon/radgo/radlib/...` |
| `git.radon.win/radon/radui-go/...` | `git.radon.win/radon/radgo/radui/...` |

Package names stay the same. `git add` any new files first, because the script only reads tracked ones. Run this in your app's module root. It needs git and GNU sed (on macOS, install `gnu-sed` and use `gsed`).

```bash
#!/usr/bin/env bash
set -euo pipefail
# Drop the old requires first: a rewritten require line would be invalid.
for p in $(go mod edit -json | grep -oE 'git\.radon\.win/radon/(radlib|radui)-go' | sort -u); do
	go mod edit -droprequire="$p" -dropreplace="$p"
done
git grep -lIE 'git\.radon\.win/radon/(radlib|radui)-go[/"]' -- '*.go' | while IFS= read -r f; do
	sed -i -E 's#git\.radon\.win/radon/(radlib|radui)-go([/"])#git.radon.win/radon/radgo/\1\2#g' "$f"
	printf '%s\n' "$f"
done | xargs -r gofmt -l -w
```

`scripts/radgo-rewrite.sh` in radgo is for `/v2` paths and does not change 0.5 ones.

### 2. Fetch radgo

```bash
go get git.radon.win/radon/radgo@v0.5.0 && go mod tidy
```

One version now covers both libraries.

### 3. Fix what no longer compiles

```bash
go vet ./...
GOOS=windows go vet ./...
GOOS=darwin go vet ./...
```

Leave out the Windows and macOS lines if your app does not build for them. Use `vet`, not `build`, so that test files are checked too. Vet does not show every error at once, so fix and run again until it is quiet. The breaks an app is most likely to meet are below; [all of them](#all-api-breaks) are listed further down.

#### `widget.NewDialog` takes no buttons

```go
// before
ok := widget.NewPrimaryButton("Save", func() {
	if !save() {
		return // stay open
	}
	dlg.Close()
})
cancel := widget.NewButton("Cancel", func() { dlg.Close() })
dlg = widget.NewDialog("Save preset", body, cancel, ok)

// after
dlg = widget.NewDialog("Save preset", body)
dlg.AddButton("Cancel", widget.ButtonNormal, nil) // nil just closes
dlg.AddButton("Save", widget.ButtonPrimary, func() bool {
	return save() // true closes the dialog
})
```

`AddButton` returns the `*Button`, so you can still call `SetDisabled` on it. If a handler already calls `dlg.Close()` itself, the smallest change is to keep its body and `return false`. As before, the first primary button is the one Enter clicks. `AddCancelButton` is new: it also makes Escape run the same click.

#### `notify.New` and `tray.New` take a context and a pointer

```go
// before
n, err := notify.New(notify.Options{AppName: "App"})

// after
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
n, err := notify.New(ctx, &notify.Options{AppName: "App"})
```

The context bounds the setup calls only.

#### `dbus.Conn.Close` returns an error

`c.Close()` and `defer c.Close()` still compile. Using the method as a `func()` does not, which mostly shows up in tests:

```go
t.Cleanup(c.Close)                 // before
t.Cleanup(func() { c.Close() })    // after
```

#### Other RadUI changes

| Before | After |
|---|---|
| `a11y.Open(opts)` | `a11y.Open(ctx, &opts)` (apps that use `widget.Run` never call it) |
| `tree.Label = func(n T) string {...}` | `tree.RowLabel = ...`; `tree.Label` is now the tree's accessible name (a string) |
| `grid.Grow = []float64{...}` | `grid.ColGrow = ...`; `grid.Grow` is now the grid's flex share |

### 4. Check the things outside your Go code

- **Licence notices.** There is one module now. A script that copies the licences of linked modules gets one directory, `git.radon.win-radon-radgo/` (or however you name it), with `LICENSE`, `NOTICE` and `LICENSES/`. Update any check that looks for the two old names, and any hand-written third-party notice that names radlib-go and radui-go or their versions.
- **WHATWG.** `radui/widget` contains `radlib/text/textenc`, whose tables come from the WHATWG Encoding Standard (CC BY 4.0). Its notice in `radlib/text/textenc/NOTICE` has to be kept too.
- **Credit FreeType.** `radui/text` hints text by rules and constants taken from FreeType, under the FreeType License. A program built with RadUI has to mention the FreeType Project in its documentation or its About window, for example: "This software is based in part on the work of the FreeType Team (https://freetype.org)." The full text is in [NOTICE](../NOTICE), section U6.
- **Offline builds** (Flatpak, vendoring): regenerate the vendored modules.
- **Scripts and CI** that clone or name the old repos.

### 5. Test

Run your tests, then start the app and use it. Much of what changed is behaviour that compiles either way.

## Changes that still compile

These are the ones an app is most likely to notice. The full lists are at the end of this section.

**Limits** (radlib 1.0). In size and count limits, zero now means the documented default and a negative value means no limit. In 0.5 some packages read a negative value as "the default", and `media/ogg` and `net/sse` read zero as "refuse everything". If you pass -1 to mean "default", pass 0.

**How things look**

- Text in one colour is drawn with gamma-correct coverage, and small text has slightly darker stems (not on macOS). Tests that compare pixels need new images, or `Theme.NoTextGamma` and `NoStemDarkening`.
- Bold text in variable fonts is now really bold, so it can measure differently.
- On Linux the default UI font is the one set in the desktop's settings.
- Built-in text (dialog buttons, context menus, accessible names) follows the system language. Call `Root.SetStrings(widget.StringsFor(tag))` with an English tag to keep English, and do that in tests that compare this text.
- Line wrapping can differ near the limit, mainly next to right-to-left text. Right-to-left layouts now mirror many more widgets.
- **0.4:** text in windows follows the desktop's hinting and subpixel settings on Linux, and ClearType on Windows. `Theme.NoTextHinting` and `Theme.NoSubpixelText` turn that off.

**Input and windows**

- **Windows:** input methods compose inline, only in a text field with text input on. A custom widget that takes typed text and never calls `Window.EnableTextInput` gets no IME text.
- **Windows:** menus, dropdowns and tooltips are native popups. `Root.NativePopups = false` draws them inside the window as before.
- **Windows:** `NewApp` no longer locks the goroutine to its OS thread. Call `runtime.LockOSThread` yourself if your own COM or GL code relied on it.
- **macOS:** `widget.MenuBar` goes into the system menu bar. `bar.InWindow = true` keeps it in the window.
- The loop's own wake-up events no longer reach `Root.OnEvent`.
- A composition in progress is committed to its own field when the focus moves.

**System services**

- **Windows:** `sys/keyring`, `sys/autostart`, `sys/idle`, `sys/power`, `sys/hotkey`, `sys/notify`, `sys/tray`, `sys/pty` and `sys/assoc` now work. Before, most returned `ErrUnsupported` or `ErrUnavailable` (`power.Read` returned an empty status with no error, `assoc` could open files but not register types, and `sys/pty` is new). Code that calls them there now shows icons, stores secrets and writes to the user's registry.
- **Windows secrets:** if your app fell back to its own file when the keyring was unsupported, it now asks an empty Credential Manager and saved logins look lost. Read the old file once, store it in the keyring, check it reads back, then remove the file.
- `sys/keyring` and `sys/notify` give up after 25 s when `CallTimeout` is zero. A deadline on the context given to `notify.New` is shared by the portal and the fallback; without one, each gets 5 s.
- `radui/platform/wayland`: if you bind a protocol yourself, send its destructor requests with `Proxy.SendDestructor`. Otherwise object ids are never used again.
- `sys/dbus` drops a message over 1 MiB and keeps the connection (`Conn.MaxMessage`), and sends invalid UTF-8 as U+FFFD.
- Wayland: the values of `ContentHintHidden` and `ContentHintSensitive` were swapped to match the protocol.

**Data and errors**

- `doc/pdf` decodes `CCITTFaxDecode` (fax) streams. An app that skipped them as unsupported now gets the pixels, or an error after real work, so count them in a budget of your own.
- Many readers of untrusted input now have limits, and several errors are now sentinel errors. Compare with `errors.Is`, not `==`, and do not match on error text.
- `encoding/yaml`, `toml` and `cbor` `Marshal` now fail on invalid UTF-8, and `plist` and `ini` on strings they used to change silently. Check the error before you replace a settings file.
- `yaml`, `toml` and `plist` `Unmarshal` reject an integer that a float target cannot hold exactly.
- `auth/jwt` refuses a date given as a JSON string.
- `storage/kv` files from 0.5 open unchanged. Once your app calls the new `NextSequence`, a 0.5 build can no longer read that bucket, so you cannot roll back.
- On Windows a `storage/kv` database is now locked: a second open, in the same process or another, returns `ErrLocked`.
- After `storage/kv` `Close`, every method returns `ErrClosed`.

Then there are the newer 0.3 and 0.4 changes, such as word selection and text rendering: see [upgrading-from-0.2.1.md](upgrading-from-0.2.1.md#04).

Full lists, oldest first:

- 1.0: [RadLib](../release/archive/radlib/v1.0.0-notes.md), [RadUI](../release/archive/radui/v1.0.0-notes.md)
- 1.1: [RadLib](../release/archive/radlib/v1.1.0-notes.md), [RadUI](../release/archive/radui/v1.1.0-notes.md)
- 1.2: [RadLib](../release/archive/radlib/v1.2.0-notes.md), [RadUI](../release/archive/radui/v1.2.0-notes.md)
- 1.3: [RadLib](../release/archive/radlib/v1.3.0-notes.md), [RadUI](../release/archive/radui/v1.3.0-notes.md)
- 2.0: [RadLib](../release/archive/radlib/v2.0.0-notes.md), [RadUI](../release/archive/radui/v2.0.0-notes.md)
- 0.2.1 and later: [CHANGELOG.md](../CHANGELOG.md)

## All API breaks

Every incompatible change between radlib-go v0.5.1 with radui-go v0.5.2 and radgo 0.4.0, as reported by `golang.org/x/exp/cmd/apidiff` on linux/amd64. From v0.5.0 the list is the same or shorter for you. Code that only compiles on Windows or macOS is checked by step 3.

### Packages apps commonly use

| Package | Break |
|---|---|
| `radui/widget` | `NewDialog` takes no buttons; `Tree.Label` and `Grid.Grow` changed type (see above) |
| `radui/a11y` | `Open(ctx, *Options)` |
| `radui/platform/wayland` | `ContentHintHidden` is 0x40 and `ContentHintSensitive` 0x80 |
| `sys/notify`, `sys/tray` | `New(ctx, *Options)`; in `sys/notify`, `RecommendedCallTimeout` is now `DefaultCallTimeout` (also in `sys/keyring`, if you took it from 1.x) |
| `sys/dbus` | `(*Conn).Close` returns `error` |
| `sys/portal` | `Inhibit` and the `Inhibit*` constants use `InhibitFlags`; convert a `uint32` with `portal.InhibitFlags(v)` |

### Everything else in RadLib

All paths are under `git.radon.win/radon/radgo/radlib/`.

| Package | Break | What to do |
|---|---|---|
| `auth/jose` | `Encrypt` takes `*EncryptOptions`; nil is an error | add `&` |
| `compress/brotli`, `compress/zstd` | `NewReader` (and zstd's `NewReaderDict`, `NewReaderOptions`) returns `*Reader` | nothing if you store it as `io.Reader` or `io.ReadCloser` |
| `compress/bzip2` | `NewWriter(w, *WriterOptions)`; `Encode(src, *WriterOptions)` returns an error | level `n` becomes `&bzip2.WriterOptions{Level: n}` |
| `compress/ppmd` | the writer functions take `*WriterOptions` or `*WriterIOptions`; `WriterI.Order`, `MemSize`, `Restore` removed | add `&`; use `WriterI.Params()` |
| `compress/xz`, `compress/zstd` | `SeekableReader` no longer embeds `Reader` | use its own methods |
| `crypto/blake2b` | `New256(key)` and `New512(key)` return an error too | pass `nil` for no key |
| `crypto/pkcs12` | `Decode` returns key, certificate, error | `DecodeChain` for the chain |
| `doc/pdf` | `UnsupportedFilterError` is returned as a pointer | `var target *pdf.UnsupportedFilterError` with `errors.As` |
| `encoding/sqlite` | `OpenFile(path, *Options)` | pass `nil` |
| `image/svg` | `Filter.Primitives` and `Primitive` removed; a filter is now a typed `filtergraph.Graph` (this package did work in 0.5) | use the graph |
| `intl/collate` | `DefaultLocale` is a constant | pass the locale to `New` |
| `intl/message` | `New(tag, Options{})`; `Option` and `Lenient()` removed | `Options{Lenient: true}` |
| `intl/plural` | `Rules.Samples` removed | `Rules.Sample(c)` |
| `text/atom` | renamed to `text/intern`, same API | change the import |
| `video/av1` | `TransferCharacteris` and `ReducedStillPict` renamed to `TransferCharacteristics` and `ReducedStillPicture` | rename |

### Packages that were unfinished sketches in 0.5

Their functions panicked or returned "unsupported", so a working app is unlikely to use them.

- Not importable now: `container/btree`, `encoding/jsonpatch`, `encoding/jsonpointer`, `font/fontset`, `image/gfx/displaylist`, `image/incremental`, `net/httpencoding`, `script/js`, `script/js/parser`, `web/csp`, `web/dom`, `web/eventloop`, `web/layout`, `web/wpt`, `web/wpt/server`, `web/wpt/cmd/wptimport`.
- Implemented since, with a different API: `encoding/msgpack` (the low-level `Append...`, `Reader` and `Writer` are gone), `text/diff` (the merge API is gone), `math/geom` (`CubicBez.IntersectCubic` and `ErrUnsupported` removed, `DefaultMaxIntersections` lowered), `font/fontconfig` (`ErrLimit` removed), `image/bmp` and `image/ico` (`Decoder.MaxPixels` is an `int`), `encoding/jsonc`, `text/fuzzy` and `text/glob` (some types are no longer comparable with `==`; in 0.4 `glob.SyntaxError.Pos` became `Offset`).

## Also new in 0.4

Read the [0.4.0 release notes](../release/v0.4.0-notes.md) for the rest. An app is most likely to notice:

- Text on Linux and the BSDs is hinted and follows the desktop's subpixel order, so pixel comparisons of windows need new images, or `Theme.NoTextHinting` and `Theme.NoSubpixelText`.
- `app/instance` and `AppOptions.SingleInstance` work on Windows.
- `widget/print` and `sys/elevate` work on macOS.
