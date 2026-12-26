# Upgrading from radgo 0.6 to 1.0

For an app that requires radgo 0.6.x. From an older release, read [upgrading-from-0.2.1.md](upgrading-from-0.2.1.md) first; coming from radlib-go or radui-go, start with [MIGRATING.md](../MIGRATING.md).

1.0 has the API of 0.7 but for what is [listed below](#what-10-changes-after-07). The 0.7 releases get no fixes any more.

## Steps

Import paths and the Go version that `go.mod` asks for do not change.

```bash
go get git.radon.win/radon/radgo@v1.0.0 && go mod tidy
go vet ./...
```

Then run your tests and use the app.

## What can stop compiling

The [0.7 part of upgrading-from-0.2.1.md](upgrading-from-0.2.1.md#07) lists what breaks from 0.6, under "What breaks", and what to write instead. From 0.7.0 to 1.0, nothing that was Stable stops compiling; [some of it behaves differently](#what-10-changes-after-07).

These Experimental packages changed on the way to becoming Stable (`image/svg` changed too and stays Experimental, [below](#what-10-changes-after-07)):

- **sys/mpris** (from 0.7.0 or older): `Options.OnVolume`, `OnShuffle` and `OnLoop` return an error, which refuses the change; end an old callback with `return nil`. `OnSetVolume`, `OnSetShuffle` and `OnSetLoop` are gone: give their functions to `OnVolume`, `OnShuffle` and `OnLoop`. `Metadata.TrackNumber` and `DiscNumber` are `int`. `New` refuses an `Options.Bus` that already has a player.
- **sys/mimeinfo** and **sys/icontheme**: `CheckInterval` is gone. An app that used it writes `5 * time.Second`.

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

These packages were Experimental in 0.6 and are Stable now, so from 1.0 they change only in compatible ways ([API.md](../API.md#compatibility-and-deprecation), which also lists [what the promise leaves out](../API.md#what-the-promise-leaves-out)):

- `radlib/app/crash`, `app/logging`, `app/settings`
- `radlib/auth/oauth2`, `auth/oidc`, `auth/sasl`
- `radlib/crypto/age`
- `radlib/encoding/feed`, `terminfo`, `urilist`, `uuid`, `vcard`
- `radlib/image/tiff`, `xcursor`
- `radlib/intl/po`
- `radlib/media/audio`, `flac`, `mp3`, `opus`, `vorbis`, `wav`
- `radlib/net/download`, `ftp`, `netrc`, `retry`, `socks`, `webdav`
- `radlib/storage/lru`
- `radlib/sys/icontheme`, `idle`, `launcher`, `mimeinfo`, `mpris`, `notify`, `power`, `proc`, `pty`, `serial`, `sound`, `sysinfo`, `term`, `thumbnail`, `trash`, `tray`, `volume`
- `radlib/text/ansi`, `columns`, `editorconfig`, `fuzzy`, `vt`, `vt/keys`
- `radlib/web/html/sanitize`, `web/pagemeta`
- `radui/gfx/gpu`

Some names in them are still marked Experimental, among them: `Item.Key` and the `Explicit` fields of `encoding/feed`; `ansi.Cut`; `StartDetached`, `End`, `Ancestors`, `CleanEnviron` and `Holders` of `sys/proc`, with their types; `Cache.AddTTL` and `Unlocked.AddTTL` of `storage/lru`; `Config.PasswordCredentials` and `ParseRedirect` of `auth/oauth2`; `Verifier.Verify` of `auth/oidc`; `Decoder` of `media/opus`; `Port.Drain` of `sys/serial`; `Options.Path` of `net/netrc`; `Options.ListHidden` of `net/ftp`; `DiscoverService` of `net/webdav`; `Eject` and `Watch` of `sys/volume`; `ReadSensors` of `sys/sysinfo`, with its types; `Sleeping`, `Resumed` and `Event.Slept` of `sys/power`; the backends `Portal` and `Balloon`, `Options.StartOnClick`, `IsActivation` and `ActivationArg` of `sys/notify`; in `text/vt` the calls that follow a shell's redraw (such as `ResizeAtRedraw`, `SetShellEditing` and `PtySized`), `CachedHistory`, `PromptMark.Out` and others; `Renderer.WindowRenderer` of `gfx/gpu`; and in `sys/tray` `OnMenu`, `CloseMenu`, `WaitForHost`, `OnScroll`, the status and the attention icon. Many single names in `radui/widget`, `radui/window` and other packages that were already Stable lost their mark too.

The whole list is [What is Stable in 1.0](stable-in-1.0.md). What is still marked Experimental, a package or a name, can change in any minor release. A package says so under "Status" in its documentation, and a name in its own comment.

## What 1.0 changes after 0.7

Counted from 0.7.0. If you are on 0.7.1 or later, some of it is in your version already.

- `radlib/auth/oauth2`: for a server reached over plain http that is not on this machine (such as `http://keycloak:8080` between containers), set `Config.AllowInsecureAuth`, or better use https. `Config` values from `ServerMetadata.Config` or `oidc.Provider.OAuth2Config` need it set as well.
- `radlib/auth/oauth2`: a `Config` from `ServerMetadata.Config` has `RequireIssuer` set when the server says that it sends `iss`; `AuthorizeLoopback` then refuses a redirect without it.
- `radlib/auth/oidc`: `Provider.UserInfo` refuses an endpoint over plain http that is not on this machine with `oauth2.ErrInsecureAuth`; set `Provider.AllowInsecureAuth`, which `OAuth2Config` copies, or better use https. `UserInfo`, `Discover`, `RemoteKeySet` and `oauth2.FetchMetadata` no longer follow a redirect from https to plain http.
- `radlib/net/ftp`: set `Options.TLS` to `ftp.ExplicitTLS`. For a server without TLS, or a connection through `Options.Dial` without TLS, set `Options.AllowInsecureAuth`; the password then goes in clear text. An `Options.Account` counts as a password, also with an anonymous user. To see whether a `Conn` must be dialled again, test `errors.Is(err, ftp.ErrClosed)`.
- `radlib/sys/serial`: write `errors.Is(err, serial.ErrPortLost)` in place of `err == io.EOF`. `io.ReadAll` and `io.Copy` now return the error of a lost port, where they ended without one.
- `radlib/storage/kv/table`: to drop a unique index, rename it or make it one that is not unique, append a migration that returns each record as it is. A `Query.After` from another index, or from before the index was built again, gives `ErrAfter`: start again from the first page.
- `radlib/net/download`: a download cut short is continued from a URL with another query only when the server gives a strong `ETag`. With only a date it starts over.
- `radlib/doc/pdf`: `Reader.DecodeImage` decodes JBIG2 images, where it returned an `*UnsupportedFilterError`; a damaged one gives another error, such as `ErrMalformed`, and no longer matches `errors.ErrUnsupported`. ASCII85 data and PNG predictors that pass `Options.MaxStreamSize` give `ErrTooLarge`.
- `radlib/web/pagemeta`: a user name and password in the page's URL are no longer in the `Page`'s URL and links, nor the password in `StatusError.URL`.
- `radlib/sys/trash`: in a Flatpak or Snap, `Move` with a ctx that ended returns an error that matches ctx's and no longer `ErrNoTrash`; the item may have been moved.
- `radlib/sys/power`: on systems other than Linux, macOS and Windows, `Read` returns `ErrUnsupported` with a status without a battery (`Percent` -1), where the error was nil. On every system `Watch` no longer takes a stall of a few seconds for a sleep, and on Linux without logind `Inhibit` returns `ErrUnsupported`.
- `radlib/sys/volume`: `Unmount` and `Eject` unmount every mount of a file system. `Eject` returns `ErrBusy` for a drive with swap, LVM or RAID in use on it, and for one that says it is busy, where it returned nil. A cancelled `Mount`, `Unmount` or `Eject` matches only the context's error, not `ErrUnsupported` as well.
- `radlib/sys/notify`: after `Close`, `Withdraw` and `Capabilities` return `ErrClosed`, as `Send` does.
- `radlib/sys/appctl` (Experimental): `AskQuit` and `BringToFront` take a `proc.Process`; `proc.Find(pid)` gives one.
- `radlib/image/svg` (Experimental), only for programs that read or change an `Element`: `Children` and `Content` are iterators now (`for c := range e.Children()`), and the field `Attr` is gone; read attributes with `Attrib` or `EachAttr`. Edit with `SetAttrib`, `RemoveAttrib`, `AppendChild`, `InsertBefore`, `RemoveChild`, `Remove`, `AppendText` and `SetText`, not by appending to the fields.
- `radlib/image/svg` (Experimental): `Render` and `RenderNode` no longer use the canvas's opacity and blend mode, which only some content followed; to fade a drawing, call them between `SaveLayer` and `Restore`. A document of more than 256 MB gives `ErrTooLarge` and isn't cut off any more. An SVG without size and viewBox is 300 by 150, not 100 by 100.
- `radlib/text/vt`: `Screen.CellText` gives "" for the right half of a wide character, where it gave "\x00". `CSI 2 J`, `CSI 3 J` and entering the alternate screen let go of pictures that nothing shows any more, also those with an id; a program that wants to place one again sends it again.
- `radlib/web/css/property`: negative stroke widths and dashes are invalid.
- `radlib/sys/sandbox` (Experimental): `Any` is false for a classic snap.
- `radlib/sys/idle`: under Plasma and other Wayland desktops `Time` gives `ErrUnsupported` instead of 0. Use `Watch` there.
- `radui/widget/terminal/keymap` (Experimental): `Key` has a second parameter, the text the key typed; pass "" for none.
- `radui/widget/lspedit` (Experimental): a `.jj` folder, or a git repository under another name, is refused as `.git` is.
- `radui/gfx` and `radlib/image/gfx`: `Surface.Frozen` (Experimental) is gone; only the renderer needed it. Drawing on a frozen `Surface` ends the promise of `Freeze` by itself. After writing to `Pix` directly, call `Freeze` again before the next frame that draws it.
- `radlib/sys/winname` (Experimental): `MaxPath` is gone; an app that used it writes 1024.
- `radlib/net/retry`, `net/download`, `net/doh`, `net/websocket` and `app/build` (since 0.7.3): the text of an error holds the status code and Go's words for it, not the server's. Test `StatusCode`, not the text.
- `radlib/image/exif`: `Orient` keeps an `*image.Gray` or `*image.Gray16` as it is where it returned an `*image.NRGBA`. An app that asserts the result to `*image.NRGBA` draws it into one with `image/draw`.

## New

- `radlib/image/svg`: with `Options.Parent`, an SVG inside a web page inherits from the page (`currentColor`, fonts, language), and the page's rules see what is around it.
- `radui/widget/terminal/keymap` (Experimental) turns `window`'s key events into the keys of `text/vt/keys`.
- `app/pack`: `App.AdHocSign` signs a macOS .app ad hoc on any system.
- `cad` (Experimental): mirrored text.
