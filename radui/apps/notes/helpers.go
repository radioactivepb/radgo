package main

import (
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"git.radon.win/radon/radgo/internal/regfile"
	_ "git.radon.win/radon/radgo/radlib/image/webp"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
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
	img := decodeImage(p)
	// Failures are kept too, so a bad picture is not decoded again on
	// every preview refresh.
	a.images[p] = cachedImage{fi.ModTime(), img}
	return img
}

// maxImagePixels bounds the pictures the preview decodes. A note may
// come from anywhere, and a tiny file can declare a huge picture that
// the decoder would allocate gigabytes for.
const maxImagePixels = 50_000_000

// decodeImage decodes the picture at p, or returns nil if it cannot or
// it is larger than maxImagePixels.
func decodeImage(p string) image.Image {
	f, err := regfile.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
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

// shortcuts is the Help → Keyboard Shortcuts list: each row's keys, in
// window.ParseShortcut form, and what they do. "Primary" is Command on
// macOS and Control elsewhere; tab cycling stays on Control everywhere,
// as Mac apps do.
var shortcuts = []struct{ keys, action string }{
	{"Primary+N", "New note"},
	{"Primary+Shift+N", "New folder"},
	{"Primary+S", "Save now (notes also save by themselves)"},
	{"Primary+Shift+E", "Export the note as PDF"},
	{"Primary+W", "Close the tab"},
	{"Ctrl+Tab, Ctrl+Page Down", "Next tab"},
	{"Ctrl+Shift+Tab, Ctrl+Page Up", "Previous tab"},
	{"Primary+F", "Search notes"},
	{"F2", "Rename"},
	{"Primary+B, Primary+I", "Bold, italic"},
	{"Primary+K", "Link"},
	{"Primary+E", "Editor, preview, or both"},
	{"Primary+\\", "Show or hide the sidebar"},
	{"Primary+/", "This list"},
	{"Primary+Q", "Quit"},
}

// shortcutsMarkdown is the shortcuts list as a Markdown table, each key
// written the platform's way (window.Shortcut.String: "⌘N" on macOS,
// "Ctrl+N" elsewhere).
func shortcutsMarkdown() string {
	var b strings.Builder
	b.WriteString("| Keys | Action |\n|:-----|:-------|\n")
	for _, s := range shortcuts {
		keys := strings.Split(s.keys, ", ")
		for i, k := range keys {
			keys[i] = window.MustParseShortcut(k).String()
		}
		b.WriteString("| " + strings.Join(keys, ", ") + " | " + s.action + " |\n")
	}
	return b.String()
}

// showShortcuts lists the keyboard shortcuts in a dialog.
func (a *App) showShortcuts() {
	view := widget.NewMarkdownView(shortcutsMarkdown())
	d := widget.NewDialog("Keyboard Shortcuts", view)
	d.AddButton("Close", widget.ButtonPrimary, nil)
	a.root.ShowDialog(d)
}

// rebase finds a range of n bytes in cur that an older copy of the
// text had between before and after. cur may differ from the older
// copy by edits on one side of the range: the text on the other side,
// and the rest of the range's own line, must be as they were. It
// returns the range's offset in cur, or false when the range cannot be
// placed (its line was edited, or both sides changed).
func rebase(cur, before, after string, n int) (int, bool) {
	lineHead := before[strings.LastIndexByte(before, '\n')+1:]
	lineTail, _, _ := strings.Cut(after, "\n")
	// Nothing changed before the range: it is where it was.
	if at := len(before); strings.HasPrefix(cur, before) && len(cur) >= at+n {
		if rest, ok := strings.CutPrefix(cur[at+n:], lineTail); ok && (rest == "" || rest[0] == '\n') {
			return at, true
		}
	}
	// Nothing changed after it: it is as far from the end as it was.
	if at := len(cur) - len(after) - n; at >= 0 && strings.HasSuffix(cur, after) {
		if rest, ok := strings.CutSuffix(cur[:at], lineHead); ok && (rest == "" || rest[len(rest)-1] == '\n') {
			return at, true
		}
	}
	return 0, false
}
