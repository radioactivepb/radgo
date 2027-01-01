# API consistency audit

Checked on radgo 1.4 development (January 2027): the Stable packages'
exported functions and error values against [API.md](../API.md).

## Findings

| Area | Result |
| --- | --- |
| Error messages | Sentinels carry their package's prefix, directly or through the error they wrap. |
| `Get` prefixes | Only where an outside API is mirrored (Wayland requests, D-Bus properties, `term.GetState`) or the method does more than read (`lru.Cache.GetOrLoad`, `keyring.Keyring.GetPassword`, `desktopentry.Group.GetLocale`, `url.Params.GetAll`). Keep. |
| Context | Most packages take `ctx` first. `net/sftp` and parts of `net/ssh` have `Name` and `NameContext` pairs instead. `ssh.DialAgent` and `wayland.Dial` take no context. Nor does `sys/dbus.Dial`, which gives up after two seconds; `dbus.DialContext` takes one, with the bus address. |
| Options | `New(required, *Options)` almost everywhere. The `intl` constructors take a value on purpose (API.md). So do `window.App.NewWindow` and `window.Window.NewPopup`. |
| Lifecycle | Types that hold a resource have `Close() error`. The UI types (`window`, `widget`, `a11y`) and `highlight.Highlighter` have `Close()`. |
| Ownership | API.md asks each package to say whether it keeps a caller's slices. This is not machine-checked and was not reviewed package by package. |

## Common operations that take more steps than they should

- File dialogs answer through a callback whose `Err` also reports cancel
  ([example](../radui/widget/cookbook_example_test.go)).
- Settings are wired to settings rows by hand, control by control.
- There is no HTTP client helper: apps combine `net/http` and `net/retry`.
  This is deliberate (do not duplicate the standard library).

## Wishes for 2.0

Breaking changes are collected here and nowhere else.

| Wish | Why | How to move |
| --- | --- | --- |
| `sftp` and `ssh`: one method per operation, `ctx` first | Matches the rest of radgo; the short form cannot be cancelled | Add `context.Background()` or the caller's context; drop the `Context` suffix |
| `sys/dbus` and `wayland` `Dial`, `ssh.DialAgent`: take `ctx` | Matches the rest of radgo; connecting cannot be cancelled by the caller | Pass a context |
| `window.NewWindow` and `NewPopup`: `*Options`, nil for defaults | Matches API.md | Add `&` |
