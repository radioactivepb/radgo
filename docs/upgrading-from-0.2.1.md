# Upgrading from radgo 0.2.1 to 0.4

For an app that requires `git.radon.win/radon/radgo v0.2.1`. From 0.3, only [0.4](#04) applies. Coming from radlib-go or radui-go, start with [upgrading-from-0.5.md](upgrading-from-0.5.md) (0.5) or [MIGRATING.md](../MIGRATING.md) (2.0).

> **Written before 0.4.0 was tagged**, against branch `v0.4` at `3291ae51`. The 0.4 changes below can still grow.

## Steps

Import paths do not change.

```bash
go get git.radon.win/radon/radgo@v0.4.0 && go mod tidy
go vet ./...
```

Before the v0.4.0 tag exists, give a commit of branch `v0.4` instead of `v0.4.0` (`@3291ae51`). `@v0.4` does not work: Go reads it as "the newest v0.4.x tag", not as the branch name.

Then run your tests and use the app. Most of what changed is behaviour.

## What can stop compiling

Only Experimental packages broke:

- `radlib/image/svg`: `Filter.Primitives` and `Primitive` are removed. A filter is now a typed `filtergraph.Graph`.
- `radlib/sys/hotkey`, Windows only: `Manager` is no longer comparable (no `==`, no map key).

And if you were on 0.3, because these did not exist in 0.2.1:

- `radlib/text/linkify`: `DefaultSchemes` is a function. Write `linkify.DefaultSchemes()`; to link other schemes, set `Options.Schemes`.
- `radlib/doc/xlsx`: `Rule.Operator` and `Validation.Operator` are an `Operator`, `Validation.Type` a `ValidationType`, `Validation.ErrorStyle` an `ErrorStyle` and `Threshold.Type` a `ThresholdType`. String literals still compile; a `string` variable needs a conversion, such as `xlsx.Operator(s)`.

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

This includes the 0.3.1 fixes. [CHANGELOG.md](../CHANGELOG.md) has everything.

- Double click and Ctrl+arrows work on real words in Thai, Lao, Khmer and Myanmar, and a double click on the right half of a word's last letter now selects that word.
- On Windows, pictures dragged from Edge or Chrome arrive as pictures. On macOS, dragged images follow the pointer and can be dropped in Finder.
- `media/matroska` `Track.Duration` no longer counts the samples hidden at the start, and `CodecDelay` is rounded correctly.
- `media/ogg`: in a cut file, packets from before the start now have times below zero.
- A renderer of your own for `image/svg` trees has to draw the new `Glyph` nodes (colour emoji).
- `storage/kv` can reopen a database that a crash left half created.

Only if you were on 0.3, because these did not exist in 0.2.1:

- **`RichEditor` formats Markdown as you type, and this is on by default.** Set `Autoformat = false` if your app should keep the typed characters.
- Pasting from Word and Google Docs into `RichEditor` keeps formatting and lists.
- `net/mailmsg` header lines with encoded words are at most 76 characters.
- `sys/service`: `Config.Systemd` no longer accepts `ReloadSignal`. Use `Config.Reload`.

Text rendering is due to change again before 0.4.0 (hinting and subpixel text), so wait for the release before you regenerate pixel-comparison images.
