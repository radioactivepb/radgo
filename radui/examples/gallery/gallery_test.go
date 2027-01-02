package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// start builds the program offscreen.
func start(t *testing.T) (*gallery, *widgettest.Harness) {
	t.Helper()
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	h := widgettest.New(t, nil, &widgettest.Options{Width: 980, Height: 700, Theme: th})
	g := newGallery(h.Root(), th)
	h.Root().SetContent(g.content)
	h.Frame()
	return g, h
}

// TestEveryPage shows every page in light and dark, and left to right
// and right to left, and writes PNGs of whole pages to $RADUI_SNAP
// when set.
func TestEveryPage(t *testing.T) {
	g, h := start(t)
	snap := os.Getenv("RADUI_SNAP")
	if snap != "" {
		h.Resize(980, 2400)
	}
	for _, look := range []struct {
		name   string
		scheme widget.Scheme
		dir    widget.Direction
	}{{"light", widget.Light, widget.DirLTR}, {"dark", widget.Dark, widget.DirRTL}} {
		h.Root().FollowSystem = false
		h.Root().SetTheme(g.light.WithScheme(look.scheme))
		h.Root().SetDirection(look.dir)
		for _, title := range g.titles() {
			if !g.open(title) {
				t.Fatalf("no page %q", title)
			}
			h.Advance(0)
			h.Frame()
			if snap != "" {
				name := strings.ReplaceAll(strings.ToLower(title), " ", "-")
				f, err := os.Create(filepath.Join(snap, name+"-"+look.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, h.Image()); err != nil {
					t.Fatal(err)
				}
				f.Close()
			}
		}
	}
}

// TestCodeShown checks that every demo shows the body of its function.
func TestCodeShown(t *testing.T) {
	seen := map[string]string{}
	for _, p := range pages() {
		for _, d := range p.demos {
			code := sourceOf(d.build)
			if !strings.Contains(code, "widget.") && !strings.Contains(code, "chart.") &&
				!strings.Contains(code, "dock.") && !strings.Contains(code, "terminal.") &&
				!strings.Contains(code, "effect") && !strings.Contains(code, "videoview.") &&
				!strings.Contains(code, "emojipicker.") && !strings.Contains(code, "inspect.") &&
				!strings.Contains(code, "updateprompt.") {
				t.Errorf("%s, %s: no code of its own: %q", p.title, d.title, code)
			}
			if strings.HasPrefix(code, "\t") || strings.HasSuffix(code, "}\n") {
				t.Errorf("%s, %s: the braces or their indent are shown: %q", p.title, d.title, code)
			}
			if other, ok := seen[code]; ok {
				t.Errorf("%s, %s shows the same code as %s", p.title, d.title, other)
			}
			seen[code] = p.title + ", " + d.title
		}
	}
}

// notShown lists the constructors of package widget and the packages
// under it that no page shows, and why.
var notShown = map[string]string{
	"widget.NewRoot":               "made once for a window; this program's is in main.go",
	"widget.NewDialogRoot":         "for programs with no window",
	"widget.NewTheme":              "made once for a window; this program's is in main.go",
	"widget.NewThemeFonts":         "a theme with the program's own fonts",
	"widget.NewDocumentController": "takes over the window's title and close button",
	"widget.NewStateKeeper":        "restores state between runs, nothing to see",
	"lspedit.Attach":               "needs a language server",
	"lspedit.NewServers":           "needs a language server",
	"lspedit.NewWorkspace":         "needs a language server",
	"playerview.New":               "needs a video file: radui/examples/player",
	"spellcheck.New":               "needs a dictionary",
	"tray.New":                     "an icon in the system's tray, not in a window",
	"tray.NewBadge":                "the tray icon's badge",
}

// TestEveryWidget fails when a widget is added to package widget, or to
// a package under it, and no page shows its code.
func TestEveryWidget(t *testing.T) {
	var shown strings.Builder
	for _, p := range pages() {
		for _, d := range p.demos {
			shown.WriteString(sourceOf(d.build) + "\n")
		}
	}
	root := os.DirFS("../../widget")
	var names []string
	for _, pattern := range []string{"*.go", "*/*.go"} {
		m, err := fs.Glob(root, pattern)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, m...)
	}
	found := map[string]bool{}
	for _, name := range names {
		dir := path.Dir(name)
		if strings.HasSuffix(name, "_test.go") || dir == "widgettest" || dir == "testdata" || dir == "internal" {
			continue
		}
		src, err := fs.ReadFile(root, name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		pkg := file.Name.Name
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok || f.Recv != nil || !(strings.HasPrefix(f.Name.Name, "New") || f.Name.Name == "Attach") {
				continue
			}
			full := pkg + "." + f.Name.Name
			found[full] = true
			used := strings.Contains(shown.String(), full+"(") || strings.Contains(shown.String(), full+"[")
			why, skipped := notShown[full]
			switch {
			case !used && !skipped:
				t.Errorf("%s: no page shows it. Add a demo, or a line in notShown saying why not.", full)
			case used && skipped:
				t.Errorf("%s is shown, so take it out of notShown (%q)", full, why)
			}
		}
	}
	if len(found) < 100 {
		t.Errorf("found only %d constructors: is the search broken?", len(found))
	}
	for name := range notShown {
		if !found[name] {
			t.Errorf("notShown has %s, which is gone", name)
		}
	}
}

// TestSwitches clicks the switches at the top, and checks that they
// change the theme, the size and the direction.
func TestSwitches(t *testing.T) {
	g, h := start(t)
	click := func(name string) {
		t.Helper()
		e := h.Find(a11y.RoleRadioButton, name)
		if !e.Exists() {
			t.Fatalf("no switch %q", name)
		}
		e.Click()
		h.Frame()
	}
	r := h.Root()
	click("Dark")
	if r.Theme().Scheme != widget.Dark || r.FollowSystem {
		t.Errorf("Dark: scheme %v, following the system %v", r.Theme().Scheme, r.FollowSystem)
	}
	click("Light")
	if r.Theme().Scheme != widget.Light {
		t.Error("Light did not change the theme back")
	}
	click("150%")
	if r.UIScale() != 1.5 {
		t.Errorf("150%%: scale %v", r.UIScale())
	}
	click("100%")
	click("Right to left")
	if r.Direction() != widget.DirRTL {
		t.Error("Right to left did not mirror")
	}
	click("Left to right")
	click("System")
	if !r.FollowSystem {
		t.Error("System does not follow the system")
	}
	if !g.open("tables and trees") || g.open("no such page") {
		t.Error("open does not find pages by name")
	}
}

var topSwitch = map[string]bool{"System": true, "Light": true, "Dark": true, "100%": true,
	"125%": true, "150%": true, "200%": true, "Left to right": true, "Right to left": true}

// TestEveryButton presses every button, check box and switch of every
// page, and Escape after each, to find callbacks that panic.
func TestEveryButton(t *testing.T) {
	g, h := start(t)
	pressed := 0
	for _, title := range g.titles() {
		g.open(title)
		h.Frame()
		for _, role := range []a11y.Role{a11y.RoleButton, a11y.RoleCheckBox, a11y.RoleToggleButton, a11y.RoleRadioButton, a11y.RoleLink} {
			for i := 0; ; i++ {
				all := h.FindAll(role, "")
				if i >= len(all) {
					break
				}
				e := all[i]
				// It would start a shell of the machine's.
				if e.Name() == "Start a shell" || !e.Enabled() {
					continue
				}
				// The switches at the top are TestSwitches'.
				if topSwitch[e.Name()] {
					continue
				}
				// As a screen reader presses, which needs no place on
				// the screen.
				e.Do(a11y.Click)
				h.Frame()
				h.Press(window.KeyEscape, 0)
				g.open(title)
				h.Frame()
				pressed++
			}
		}
	}
	if pressed < 100 {
		t.Errorf("only %d presses: is the search broken?", pressed)
	}
	t.Logf("%d presses", pressed)
}

// TestDarkLater: code has the colours of the dark theme whether that was
// chosen before its page was first shown or after.
func TestDarkLater(t *testing.T) {
	for _, title := range []string{"Code and differences", "Markdown and rich text"} {
		var shots [2]image.Image
		for i := range shots {
			g, h := start(t)
			h.Resize(980, 1600)
			if i == 1 {
				g.open(title)
				h.Frame()
			}
			g.root.FollowSystem = false
			g.root.SetTheme(g.light.WithScheme(widget.Dark))
			g.open(title)
			h.Settle(50)
			shots[i] = h.Image()
		}
		if err := widgettest.Compare(shots[0], shots[1], widgettest.Tolerance{}); err != nil {
			t.Errorf("%s: %v", title, err)
		}
	}
}
