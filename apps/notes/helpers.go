package main

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path"
	"runtime"
	"strings"
	"time"

	_ "git.radon.win/radon/radlib-go/image/webp"
	"git.radon.win/radon/radui-go/text"
	"git.radon.win/radon/radui-go/widget"
)

func textOpts(w float64) text.Options { return text.Options{MaxWidth: w, Truncate: true} }

// imageCache keeps decoded pictures by path and modification time.
type cachedImage struct {
	mod time.Time
	img image.Image
}

// loadImage decodes a picture a note links to, relative to the note's
// folder (PNG, JPEG, GIF, WebP). Remote images are not fetched.
func (a *App) loadImage(src any) image.Image {
	s, _ := src.(string)
	if s == "" || strings.Contains(s, "://") {
		return nil
	}
	rel := s
	if !strings.HasPrefix(rel, "/") {
		rel = path.Join(path.Dir(a.cur), rel)
	}
	rel = strings.TrimPrefix(path.Clean(rel), "/")
	p, err := a.store.abs(rel)
	if err != nil {
		return nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return nil
	}
	if a.images == nil {
		a.images = map[string]cachedImage{}
	}
	if c, ok := a.images[p]; ok && c.mod.Equal(fi.ModTime()) {
		return c.img
	}
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	a.images[p] = cachedImage{fi.ModTime(), img}
	return img
}

// saveSettingsSoon writes the settings after changes settle.
func (a *App) saveSettingsSoon() {
	if a.setPath == "" {
		return
	}
	if a.setTimer != nil {
		a.setTimer()
	}
	a.setTimer = a.root.After(500*time.Millisecond, func() {
		a.setTimer = nil
		a.saveSettings()
	})
}

func (a *App) saveSettings() {
	if a.setPath == "" {
		return
	}
	if err := a.set.Save(a.setPath); err != nil {
		a.say("Cannot save settings: " + err.Error())
	}
}

// fsEvent notes that the folder changed; the app looks after a quiet
// moment, since editors write files in several steps.
func (a *App) fsEvent(name string) {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if strings.HasPrefix(base, ".save-") || strings.Contains(name, "/"+trashDir+"/") || strings.HasSuffix(name, "/"+trashDir) {
		return
	}
	if a.scanTimer != nil {
		a.scanTimer()
	}
	a.scanTimer = a.root.After(250*time.Millisecond, func() {
		a.scanTimer = nil
		a.externalChange()
	})
}

const guide = `# Markdown guide

Notes are plain Markdown files. The preview follows as you type.

## Text

*Italic* with one star, **bold** with two, ~~struck~~ with tildes,
` + "`code`" + ` in backticks, and [links](https://example.com).
Link to another note by its file name: [My note](My%20note.md).

## Lists

- Bullets start with a dash
  - Indent two spaces to nest
1. Numbers work too

- [ ] Tasks have a box
- [x] Tick it in the preview and the file changes

## Blocks

> Quotes start with >.

` + "```go\nfunc main() {}\n```" + `

| Tables | use pipes |
|--------|----------:|
| left   |     right |

---

Images: ![alt text](picture.png), next to the note.
`

// openGuide opens the Markdown guide, writing it as a note the first
// time.
func (a *App) openGuide() {
	const rel = "Markdown guide.md"
	if !a.index.Has(rel) {
		if err := a.store.Write(rel, guide); err != nil {
			a.say("Cannot write the guide: " + err.Error())
			return
		}
		a.rescan()
	}
	a.open(rel)
}

// shortcuts is the Help → Keyboard Shortcuts table, in Markdown.
const shortcuts = `| Keys | Action |
|:-----|:-------|
| Ctrl+N | New note |
| Ctrl+Shift+N | New folder |
| Ctrl+S | Save now (notes also save by themselves) |
| Ctrl+Shift+E | Export the note as PDF |
| Ctrl+W | Close the tab |
| Ctrl+Tab, Ctrl+Page Down | Next tab |
| Ctrl+Shift+Tab, Ctrl+Page Up | Previous tab |
| Ctrl+F | Search notes |
| F2 | Rename |
| Ctrl+B, Ctrl+I | Bold, italic |
| Ctrl+K | Link |
| Ctrl+E | Editor, preview, or both |
| Ctrl+\ | Show or hide the sidebar |
| Ctrl+/ | This list |
| Ctrl+Q | Quit |
`

// macKeys says whether shortcut labels are written for macOS, where
// App.key uses Command (widget.ModCommand) in place of Control.
var macKeys = runtime.GOOS == "darwin"

// platformKeys writes the shortcuts in s, given with Ctrl, for this
// platform: on macOS Ctrl becomes ⌘, except for tab cycling, which
// stays on Control. Menu bar labels go through it too, because a
// MenuItem's Shortcut binds the key it names: "Ctrl+E" there would bind
// Control-E on a Mac.
func platformKeys(s string) string {
	if !macKeys {
		return s
	}
	s = strings.ReplaceAll(s, "Ctrl+", "⌘")
	s = strings.ReplaceAll(s, "⌘Tab", "Ctrl+Tab")
	s = strings.ReplaceAll(s, "⌘Shift+Tab", "Ctrl+Shift+Tab")
	s = strings.ReplaceAll(s, "⌘Page", "Ctrl+Page")
	return s
}

// showShortcuts lists the keyboard shortcuts in a dialog.
func (a *App) showShortcuts() {
	view := widget.NewMarkdownView(platformKeys(shortcuts))
	var d *widget.Dialog
	ok := widget.NewButton("Close", func() { d.Close() })
	ok.Kind = widget.ButtonPrimary
	d = widget.NewDialog("Keyboard Shortcuts", view, ok)
	a.root.ShowDialog(d)
}
