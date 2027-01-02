# 8. Theme and settings

The program is [radui/examples/tour/08-theme](../../radui/examples/tour/08-theme/main.go). Run it with `go run ./radui/examples/tour/08-theme`.

<img src="../../radui/examples/tour/08-theme/testdata/window.png" width="420" alt="The list in the dark theme with a teal accent">

A window follows the desktop: light or dark, and its accent colour. To give the app a colour of its own, restyle the theme with tokens. Both schemes come from them.

```go
t := root.Theme()
tk := t.Tokens()
tk.Accent = gfx.RGB(0, 121, 107) // teal
root.SetTheme(t.WithTokens(tk))
```

Where the desktop states an accent colour, it wins while the window follows the system. Set `root.KeepAccent` to keep yours. To let the user choose light or dark, stop following.

```go
case "dark":
	root.SetFollowSystem(false)
	root.SetTheme(root.Theme().WithScheme(widget.Dark))
```

[app/settings](../../radlib/app/settings/README.md) keeps the choice: a struct of yours in a file in the user's configuration folder.

```go
prefs, err := settings.Open(dirs.Default().AppID(appID, "packing"), defaultPrefs, nil)
```

```go
if err := prefs.Update(func(p *Prefs) { p.Appearance = choice.value }); err != nil {
```

Previous: [Files](07-files.md). Next: [Packaging](09-packaging.md).
