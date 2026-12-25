# Upgrading from radgo 0.6 to 1.0

For an app that requires radgo 0.6.x. From an older release, read [upgrading-from-0.2.1.md](upgrading-from-0.2.1.md) first; coming from radlib-go or radui-go, start with [MIGRATING.md](../MIGRATING.md).

## Steps

Import paths and the Go version that `go.mod` asks for do not change.

```bash
go get git.radon.win/radon/radgo@v1.0.0 && go mod tidy
go vet ./...
```

Then run your tests and use the app.

## What can stop compiling

- **`text/vt/keys`** (Experimental): a key is a `keys.Code` in place of a `uint32`, and some names and signatures changed with that. [The list](upgrading-from-0.2.1.md#07) says what to write instead.
- **Struct literals without field names** of `cad/drawing.Text` (new `Backwards` and `UpsideDown`) and of `pack.App` (new `AdHocSign`). Name the fields.

No other exported name was removed or changed its signature since 0.6.0.

## What behaves differently

If you were on 0.6.0 (0.6.1):

- **A main loop of your own** should call `Root.Step(nil)` for each new window before the next poll, as `Run` does. Without it, Narrator on Windows can say "new line" after each letter typed.
- **Macs without the graphics card** draw only what changed, as Linux does. An app that changes something without saying so (`Invalidate`, or its own damage) can now show old pixels there.

If you were on 0.6.0 or 0.6.1 (0.6.2):

- **In an AppImage**, `os.Args[0]` is the program's path inside the image; what was typed is in `$ARGV0`. The names radgo takes from it by default are the program's, not the AppImage's file name. An AppImage needs `/bin/sh`.
- **Fonts:** `font/sysfont` no longer picks a condensed or expanded face, such as Arial Narrow for Arial, where the family has one of normal width.

New after 0.6.2:

- `app/pack`: two `App.Programs` with one file name are an error. One replaced the other.
- `app/settings`: a map entry with nothing to write in it is saved as an empty table. It was left out.
- `media/opus`: `SeekFrame` refuses a negative frame, as the other decoders do. It went to the start.
- `media/ogg`: a file cut inside a page header ends like one cut inside a page, unless the reader is strict.

The [CHANGELOG](../CHANGELOG.md) has every fix.

## What you can now rely on

These packages lost their Experimental mark, so from 1.0 they change only in compatible ways ([API.md](../API.md#compatibility-and-deprecation)):

- `radlib/app/crash`, `app/logging`, `app/settings`
- `radlib/crypto/age`, `encoding/terminfo`, `text/editorconfig`
- `radlib/media/audio`, `flac`, `mp3`, `opus`, `vorbis`, `wav`
- `radlib/sys/serial`, `sys/sound`, `sys/term`, `sys/trash`, `sys/objc`
- `radlib/sys/ffi`, on macOS only, and not its `Stub` names or the type of `RTLD_DEFAULT`

Many single names in `radui/widget`, `radui/window` and other Stable packages lost theirs too.

What is still marked Experimental, a package or a name, can change in any minor release. A package says so under "Status" in its documentation, and a name in its own comment.

## New

- `radui/widget/terminal/keymap` (Experimental) turns `window`'s key events into the keys of `text/vt/keys`.
- `app/pack`: `App.AdHocSign` signs a macOS .app ad hoc on any system.
- `cad` (Experimental): mirrored text.
