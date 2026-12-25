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

The [0.7 part of upgrading-from-0.2.1.md](upgrading-from-0.2.1.md#07) lists what breaks from 0.6, under "What breaks", and what to write instead. From 0.7.0 to 1.0, nothing that was Stable breaks.

One Experimental package changed on the way to becoming Stable:

- **sys/mpris** (from 0.7.0 or older): `Options.OnVolume`, `OnShuffle` and `OnLoop` return an error, which refuses the change; end an old callback with `return nil`. `OnSetVolume`, `OnSetShuffle` and `OnSetLoop` are gone: give their functions to `OnVolume`, `OnShuffle` and `OnLoop`. `Metadata.TrackNumber` and `DiscNumber` are `int`. `New` refuses an `Options.Bus` that already has a player.

## What behaves differently

The same part lists what compiles and behaves differently, counted from 0.6.3. If you are on 0.6.2 or older, also read the changes on the way there.

- From 0.6.0 (changed in 0.6.1):
  - **A main loop of your own** should call `Root.Step(nil)` for each new window before the next poll, as `Run` does. Without it, Narrator on Windows can say "new line" after each letter typed.
  - **Macs without the graphics card** draw only what changed, as Linux does. An app that changes something without saying so (`Invalidate`, or its own damage) can now show old pixels there.
- From 0.6.1 or older (changed in 0.6.2):
  - **In an AppImage**, `os.Args[0]` is the program's path inside the image; what was typed is in `$ARGV0`. The names radgo takes from it by default are the program's, not the AppImage's file name. An AppImage needs `/bin/sh`.
  - **Fonts:** `font/sysfont` no longer picks a condensed or expanded face, such as Arial Narrow for Arial, where the family has one of normal width.
- From 0.6.2 or older (changed in 0.6.3): see [Upgrading](../release/v0.6.3-notes.md#upgrading) in the 0.6.3 notes.

The [CHANGELOG](../CHANGELOG.md) has every fix.

## What you can now rely on

These packages were Experimental in 0.6 and are Stable now, so from 1.0 they change only in compatible ways ([API.md](../API.md#compatibility-and-deprecation)):

- `radlib/app/crash`, `app/logging`, `app/settings`
- `radlib/auth/oauth2`, `auth/oidc`, `auth/sasl`
- `radlib/crypto/age`
- `radlib/encoding/feed`, `terminfo`, `urilist`, `uuid`, `vcard`
- `radlib/image/tiff`, `xcursor`
- `radlib/intl/po`
- `radlib/media/audio`, `flac`, `mp3`, `opus`, `vorbis`, `wav`
- `radlib/net/download`, `ftp`, `netrc`, `retry`, `socks`, `webdav`
- `radlib/storage/lru`
- `radlib/sys/proc`, `serial`, `sound`, `term`, `trash`, `tray`
- `radlib/text/ansi`, `columns`, `editorconfig`, `fuzzy`
- `radlib/web/html/sanitize`, `web/pagemeta`

Some names in them are still marked Experimental, among them: `Item.Key` and the `Explicit` fields of `encoding/feed`; `ansi.Cut`; `StartDetached`, `End`, `Ancestors`, `CleanEnviron` and `Holders` of `sys/proc`, with their types; `Cache.AddTTL` and `Unlocked.AddTTL` of `storage/lru`; `Config.PasswordCredentials` and `ParseRedirect` of `auth/oauth2`; `Decoder` of `media/opus`; `Port.Drain` of `sys/serial`; `Options.Path` of `net/netrc`; `Options.ListHidden` of `net/ftp`; `DiscoverService` of `net/webdav`; and in `sys/tray` `OnMenu`, `CloseMenu`, `WaitForHost`, `OnScroll`, the status and the attention icon. Many single names in `radui/widget`, `radui/window` and other packages that were already Stable lost their mark too.

The whole list is [What is Stable in 1.0](stable-in-1.0.md). What is still marked Experimental, a package or a name, can change in any minor release. A package says so under "Status" in its documentation, and a name in its own comment.

## New

- `radui/widget/terminal/keymap` (Experimental) turns `window`'s key events into the keys of `text/vt/keys`.
- `app/pack`: `App.AdHocSign` signs a macOS .app ad hoc on any system.
- `cad` (Experimental): mirrored text.
