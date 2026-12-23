package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"b.md": "B", "A.md": "A", "Note 10.md": "", "Note 2.md": "",
		"work/plan.md": "plan", "work/x.txt": "not a note", ".hidden/h.md": "", "work/.h.md": "",
	})
	s := &Store{Root: dir}
	tr, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tr.Children[""], ","); got != "work,A.md,b.md,Note 2.md,Note 10.md" {
		t.Errorf("top level %s", got)
	}
	if got := strings.Join(tr.Notes, ","); got != "A.md,Note 10.md,Note 2.md,b.md,work/plan.md" {
		t.Errorf("notes %s", got)
	}
	rel, err := s.Create("work", "plan", "two")
	if err != nil || rel != "work/plan 2.md" {
		t.Fatalf("Create unique: %q %v", rel, err)
	}
	if rel, _ := s.Create("", "../../etc/passwd", ""); rel != "  etc passwd.md" && strings.Contains(rel, "/") {
		t.Errorf("Create escaped the folder: %q", rel)
	}
	if _, err := s.Read("../outside.md"); err == nil {
		t.Error("Read outside the folder succeeded")
	}
	to, err := s.Rename("work/plan.md", "Roadmap")
	if err != nil || to != "work/Roadmap.md" {
		t.Fatalf("Rename: %q %v", to, err)
	}
	if _, err := s.Rename("A.md", "b"); err == nil {
		t.Error("Rename over an existing note succeeded")
	}
	if _, err := s.Move("work", "work"); err == nil {
		t.Error("Move into itself succeeded")
	}
	trashed, err := s.Trash("work/Roadmap.md")
	if err != nil || !strings.HasPrefix(trashed, ".trash/Roadmap ") {
		t.Fatalf("Trash: %q %v", trashed, err)
	}
	tr, _ = s.Scan()
	for _, n := range tr.Notes {
		if strings.Contains(n, "Roadmap") {
			t.Errorf("trashed note still listed")
		}
	}
	back, err := s.Restore(trashed, "work/Roadmap.md")
	if err != nil || back != "work/Roadmap.md" {
		t.Fatalf("Restore: %q %v", back, err)
	}
	if txt, _ := s.Read(back); txt != "plan" {
		t.Errorf("restored text %q", txt)
	}
	// Write keeps no temporary files behind.
	if err := s.Write("A.md", "new"); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".save-") {
			t.Errorf("left %s", e.Name())
		}
	}
}

func TestSearch(t *testing.T) {
	x := NewIndex()
	x.Set("Groceries.md", "milk, bread and eggs")
	x.Set("work/Plan.md", "Ship the notes app. Buy milk on the way.")
	x.Set("Diary.md", "Nothing about food. The quick brown fox.")
	hits := x.Search("milk", 0)
	if len(hits) != 2 {
		t.Fatalf("milk: %v", hits)
	}
	hits = x.Search("groceries milk", 0)
	if len(hits) != 1 || hits[0].Path != "Groceries.md" {
		t.Fatalf("title + body: %v", hits)
	}
	if hits := x.Search(`"brown fox"`, 0); len(hits) != 1 || !strings.Contains(hits[0].Snippet, "brown fox") {
		t.Fatalf("phrase: %v", hits)
	}
	if hits := x.Search(`"fox brown"`, 0); len(hits) != 0 {
		t.Fatalf("phrase order: %v", hits)
	}
	x.Set("Mentions.md", "plan plan plan")
	if hits := x.Search("plan", 0); len(hits) != 2 || hits[0].Path != "work/Plan.md" {
		t.Fatalf("title rank: %v", hits)
	}
	if hits := x.Search("brwn", 0); len(hits) != 0 {
		t.Fatalf("no typo match without ~: %v", hits)
	}
	if hits := x.Search("brwn~", 0); len(hits) != 1 {
		t.Fatalf("typo: %v", hits)
	}
	if hits := x.Search("gro", 0); len(hits) != 1 || hits[0].Path != "Groceries.md" {
		t.Fatalf("prefix while typing: %v", hits)
	}
	if hits := x.Search("milk -bread", 0); len(hits) != 1 || hits[0].Path != "work/Plan.md" {
		t.Fatalf("exclude: %v", hits)
	}
	// Markdown syntax is not indexed: snippets read like the preview and
	// link targets do not match.
	x.Set("Trip.md", "# Trip\n\nFour days in **Lisbon**. See [the guide](https://zzexample.com).\n\n| a | b |\n|---|---|\n| tram | 28 |\n")
	if hits := x.Search("lisbon", 0); len(hits) != 1 || hits[0].Snippet != "Trip Four days in Lisbon. See the guide. a b tram 28" {
		t.Errorf("markdown snippet: %+v", hits)
	}
	if hits := x.Search("zzexample", 0); len(hits) != 0 {
		t.Errorf("link target matched: %v", hits)
	}
	x.Remove("Diary.md")
	if x.Search("fox", 0) != nil {
		t.Error("removed note still found")
	}
}

func TestSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "settings.toml")
	s, err := LoadSettings(p)
	if err != nil || !reflect.DeepEqual(s, DefaultSettings()) {
		t.Fatalf("missing file: %+v %v", s, err)
	}
	s.Theme, s.View, s.FontSize, s.NotesDir = "dark", "preview", 16, "/tmp/n"
	s.Tabs = []string{"a.md", "work/b.md"}
	if err := s.Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSettings(p)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	os.WriteFile(p, []byte("theme = \"purple\"\nfont_size = 400\nview = \"split\"\n"), 0o644)
	got, _ = LoadSettings(p)
	if got.Theme != "system" || got.FontSize != 14 {
		t.Errorf("bad values not fixed: %+v", got)
	}
}

// host is an offscreen window for the app tests.
type host struct{ fb *gfx.Surface }

func (h *host) Size() (int, int)          { return h.fb.W, h.fb.H }
func (h *host) Scale() float64            { return 1 }
func (h *host) Framebuffer() *gfx.Surface { return h.fb }
func (h *host) Present() error            { return nil }
func (h *host) FramePending() bool        { return false }
func (h *host) SetCursor(window.Cursor)   {}

func newTestApp(t *testing.T, files map[string]string) (*App, string) {
	t.Helper()
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	writeFiles(t, dir, files)
	h := &host{fb: gfx.NewSurface(1000, 640)}
	root := widget.NewRoot(h, th)
	root.FollowSystem = false
	set := DefaultSettings()
	set.AutosaveMillis = 100
	a := newApp(root, &Store{Root: dir}, set, "")
	root.Frame()
	return a, dir
}

func snap(t *testing.T, a *App, name string) {
	dir := os.Getenv("RADUI_SNAP")
	if dir == "" {
		return
	}
	a.root.Frame()
	h := a.root.Host().(*host)
	a.root.Paint(h.fb)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pngEncode(f, h.fb)
}

func TestAppEditAndSave(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{
		"Shopping.md":     "# Shopping\n\n- [ ] milk\n- [x] bread\n\nSee [the plan](work/Plan.md).\n",
		"work/Plan.md":    "# Plan\n\nShip it.\n",
		"work/Ideas.md":   "# Ideas\n",
		"Journal/2026.md": "# 2026\n",
	})
	if a.cur != "Journal/2026.md" {
		t.Fatalf("first note opened: %q", a.cur)
	}
	a.open("Shopping.md")
	snap(t, a, "notes-split")
	// Typing autosaves after the pause.
	a.editor.Select(len(a.editor.Text()), len(a.editor.Text()))
	a.editor.Replace(len(a.editor.Text()), len(a.editor.Text()), "More text.\n")
	if b, _ := os.ReadFile(filepath.Join(dir, "Shopping.md")); strings.Contains(string(b), "More text") {
		t.Fatal("saved before the autosave pause")
	}
	time.Sleep(150 * time.Millisecond)
	a.root.Frame()
	if b, _ := os.ReadFile(filepath.Join(dir, "Shopping.md")); !strings.Contains(string(b), "More text") {
		t.Fatal("not autosaved")
	}
	if a.status.Text() != "Saved" {
		t.Errorf("status %q", a.status.Text())
	}
	// Ticking a task in the preview edits the editor and the file.
	a.preview.SetMarkdown(a.editor.Text())
	a.root.Frame()
	var box *widget.Checkbox
	widget.Walk(a.preview, func(w widget.Widget) bool {
		if c, ok := w.(*widget.Checkbox); ok && box == nil {
			box = c
		}
		return true
	})
	r := box.WindowRect()
	click(a.root, r.X+r.W/2, r.Y+r.H/2)
	if !strings.Contains(a.editor.Text(), "- [x] milk") {
		t.Fatalf("task tick did not reach the editor: %q", a.editor.Text())
	}
	a.flush()
	if b, _ := os.ReadFile(filepath.Join(dir, "Shopping.md")); !strings.Contains(string(b), "- [x] milk") {
		t.Fatal("task tick not saved")
	}
	// A link to another note opens it.
	a.followLink("work/Plan.md")
	if a.cur != "work/Plan.md" {
		t.Fatalf("link: %q", a.cur)
	}
	a.followLink("../Shopping.md")
	if a.cur != "Shopping.md" {
		t.Fatalf("relative link: %q", a.cur)
	}
}

func TestAppNotesLifecycle(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"work/Plan.md": "# Plan\n"})
	a.sidebarTree.SelectNode("work")
	rel := a.newNote()
	if rel != "work/Untitled.md" || a.cur != rel {
		t.Fatalf("new note %q, open %q", rel, a.cur)
	}
	if s, e := a.editor.Selection(); a.editor.Text()[s:e] != "Untitled" {
		t.Errorf("title not selected: %q", a.editor.Text()[s:e])
	}
	// Rename through the prompt.
	a.renameSelected()
	typeText(a.root, "Meeting")
	press(a.root, window.KeyEnter)
	if a.cur != "work/Meeting.md" {
		t.Fatalf("after rename open %q", a.cur)
	}
	if _, err := os.Stat(filepath.Join(dir, "work", "Meeting.md")); err != nil {
		t.Fatal(err)
	}
	// Delete, then undo from the toast.
	a.deleteCurrent()
	if a.cur == "work/Meeting.md" || a.index.Has("work/Meeting.md") {
		t.Fatalf("still open after delete: %q", a.cur)
	}
	var undo *widget.Button
	for _, l := range a.root.Layers() {
		widget.Walk(l.Widget, func(w widget.Widget) bool {
			if b, ok := w.(*widget.Button); ok && b.Text() == "Undo" {
				undo = b
			}
			return true
		})
	}
	if undo == nil {
		t.Fatal("no Undo toast")
	}
	undo.Click()
	if a.cur != "work/Meeting.md" {
		t.Fatalf("undo did not restore and open: %q", a.cur)
	}
	snap(t, a, "notes-lifecycle")
}

func TestAppSearchAndExternalChange(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{
		"Recipes.md": "# Recipes\n\nPancakes need milk.\n",
		"Todo.md":    "# Todo\n\nBuy milk.\n",
		"Other.md":   "# Other\n",
	})
	a.search.SetText("milk")
	time.Sleep(200 * time.Millisecond)
	a.root.Frame()
	if len(a.hits) != 2 || a.results.Hidden() || !a.sidebarTree.Hidden() {
		t.Fatalf("search: %d hits", len(a.hits))
	}
	snap(t, a, "notes-search")
	a.search.Clear()
	if !a.results.Hidden() {
		t.Error("results still shown after clearing")
	}
	// An outside edit to the open, unedited note reloads it.
	a.open("Other.md")
	os.WriteFile(filepath.Join(dir, "Other.md"), []byte("# Other\n\nchanged elsewhere\n"), 0o644)
	a.externalChange()
	if !strings.Contains(a.editor.Text(), "changed elsewhere") {
		t.Fatalf("not reloaded: %q", a.editor.Text())
	}
	// A new file from outside shows in the tree and the index.
	os.WriteFile(filepath.Join(dir, "New.md"), []byte("# New\nzebra\n"), 0o644)
	a.externalChange()
	if !a.index.Has("New.md") || len(a.index.Search("zebra", 0)) != 1 {
		t.Fatal("outside note not indexed")
	}
	// With local edits, an outside change asks instead of reloading.
	a.editor.Replace(0, 0, "local ")
	os.WriteFile(filepath.Join(dir, "Other.md"), []byte("theirs\n"), 0o644)
	a.externalChange()
	if !strings.HasPrefix(a.editor.Text(), "local ") {
		t.Fatal("local edits lost")
	}
	if len(a.root.Layers()) == 0 {
		t.Fatal("no conflict toast")
	}
}

func TestAppEmptyFolderAndFormatting(t *testing.T) {
	a, dir := newTestApp(t, nil)
	if a.cur != "" {
		t.Fatalf("open %q in an empty folder", a.cur)
	}
	snap(t, a, "notes-empty")
	a.editor.Focus()
	typeText(a.root, "Hello world")
	if a.cur != "Hello world.md" {
		t.Fatalf("typing did not create a note: %q", a.cur)
	}
	a.editor.Select(6, 11)
	a.wrap("**", "**", "bold")
	if a.editor.Text() != "Hello **world**" {
		t.Fatalf("bold: %q", a.editor.Text())
	}
	a.wrap("**", "**", "bold") // selection is now "world": toggles off
	if a.editor.Text() != "Hello world" {
		t.Fatalf("toggle: %q", a.editor.Text())
	}
	a.editor.Select(0, 0)
	a.linePrefix("# ")
	if !strings.HasPrefix(a.editor.Text(), "# Hello") {
		t.Fatalf("heading: %q", a.editor.Text())
	}
	a.flush()
	if b, _ := os.ReadFile(filepath.Join(dir, "Hello world.md")); !strings.HasPrefix(string(b), "# Hello") {
		t.Fatalf("file %q", b)
	}
	a.setView("preview")
	a.setView("editor")
	a.toggleSidebar()
	snap(t, a, "notes-editor-only")
}

func TestAppContinueLists(t *testing.T) {
	a, _ := newTestApp(t, map[string]string{"L.md": "- item"})
	a.editor.Focus()
	n := len(a.editor.Text())
	a.editor.Select(n, n)
	press(a.root, window.KeyEnter)
	typeText(a.root, "two")
	if got := a.editor.Text(); got != "- item\n- two" {
		t.Fatalf("Enter on a list item: %q", got)
	}
	press(a.root, window.KeyEnter)
	press(a.root, window.KeyEnter) // an empty item ends the list
	if got := a.editor.Text(); got != "- item\n- two\n" {
		t.Fatalf("Enter on an empty item: %q", got)
	}
}

func click(r *widget.Root, x, y float64) {
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
}

func press(r *widget.Root, k window.Key) {
	r.Handle(window.KeyEvent{Key: k, Pressed: true})
	r.Handle(window.KeyEvent{Key: k, Pressed: false})
}

func typeText(r *widget.Root, s string) { r.Handle(window.TextEvent{Text: s}) }

func pressMods(r *widget.Root, k window.Key, m window.Mods) {
	r.Handle(window.KeyEvent{Key: k, Mods: m, Pressed: true})
	r.Handle(window.KeyEvent{Key: k, Mods: m, Pressed: false})
}

func TestAppTabs(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{
		"A.md":      "# A\n",
		"B.md":      "# B\n",
		"work/C.md": "# C\n",
	})
	paths := func() string { return strings.Join(a.tabPaths, ",") }
	if paths() != "A.md" || a.tabs.Len() != 1 {
		t.Fatalf("first tab: %q", paths())
	}
	a.open("B.md")
	a.open("work/C.md")
	if paths() != "A.md,B.md,work/C.md" || a.tabs.Selected() != 2 {
		t.Fatalf("tabs %q sel %d", paths(), a.tabs.Selected())
	}
	a.open("A.md") // already open: selects its tab
	if a.tabs.Len() != 3 || a.tabs.Selected() != 0 {
		t.Fatalf("reopen: %q sel %d", paths(), a.tabs.Selected())
	}
	// Ctrl+Tab and Ctrl+Shift+Tab cycle, even with the editor focused.
	a.editor.Focus()
	pressMods(a.root, window.KeyTab, window.ModCtrl)
	if a.cur != "B.md" {
		t.Fatalf("ctrl+tab: %q", a.cur)
	}
	pressMods(a.root, window.KeyTab, window.ModCtrl|window.ModShift)
	pressMods(a.root, window.KeyTab, window.ModCtrl|window.ModShift)
	if a.cur != "work/C.md" {
		t.Fatalf("ctrl+shift+tab wraps: %q", a.cur)
	}
	// Edits show the unsaved dot until saved; the caret is kept per tab.
	a.editor.Replace(3, 3, "see ")
	if !a.tabs.Modified(2) {
		t.Error("no unsaved dot")
	}
	a.editor.Select(5, 5)
	a.flush()
	if a.tabs.Modified(2) {
		t.Error("dot after save")
	}
	a.open("A.md")
	a.open("work/C.md")
	if s, _ := a.editor.Selection(); s != 5 {
		t.Errorf("caret not kept: %d", s)
	}
	// Renaming the folder retitles and repoints the tab.
	a.flush()
	to, err := a.store.Rename("work", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	a.moved("work", to)
	if a.tabPaths[2] != "jobs/C.md" || a.cur != "jobs/C.md" {
		t.Fatalf("after move: %q cur %q", paths(), a.cur)
	}
	// Ctrl+W saves and closes, showing the neighbour.
	a.editor.Replace(0, 0, "x")
	pressMods(a.root, window.KeyW, window.ModPrimary)
	if b, _ := os.ReadFile(filepath.Join(dir, "jobs/C.md")); !strings.HasPrefix(string(b), "x# C") {
		t.Errorf("closing a tab did not save it: %q", b)
	}
	if paths() != "A.md,B.md" || a.cur != "B.md" {
		t.Fatalf("after close: %q cur %q", paths(), a.cur)
	}
	// Deleting a note closes its tab; the tabs are kept in settings.
	a.sidebarTree.SelectNode("B.md")
	a.deleteCurrent()
	if paths() != "A.md" || a.cur != "A.md" {
		t.Fatalf("after delete: %q cur %q", paths(), a.cur)
	}
	if strings.Join(a.set.Tabs, ",") != "A.md" {
		t.Errorf("settings tabs %q", a.set.Tabs)
	}
	snap(t, a, "notes-tabs")
	// Closing the last tab leaves the empty state with the bar hidden.
	a.closeTab(0)
	if a.cur != "" || !a.tabs.Hidden() {
		t.Errorf("last tab: cur %q hidden %v", a.cur, a.tabs.Hidden())
	}
	// With no tab left, Command-W closes the window on macOS (the window
	// handed the key to the app, so its own Close item never sees it).
	closed := 0
	a.closeWindow = func() { closed++ }
	a.noTabCloses = true
	pressMods(a.root, window.KeyW, window.ModPrimary)
	if closed != 1 {
		t.Errorf("Command-W with no tabs: closed %d, want 1", closed)
	}
}

// notesPreviewTop is where the preview starts inside its scroll view's
// content (its padding).
func notesPreviewTop(a *App) float64 {
	return a.preview.WindowRect().Y - a.previewView.WindowRect().Y + a.previewView.Offset().Y
}

func TestAppScrollSync(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "## Section %d\n\nSome text for section %d that runs on for a while.\n\n", i, i)
	}
	a, _ := newTestApp(t, map[string]string{"Long.md": sb.String()})
	a.root.Frame()
	// Opening the note changed the preview, which starts the hold; let
	// a short one run out before any scrolling (the hold starts at the
	// change, not at the next scroll).
	a.scrollSync.Hold = 20 * time.Millisecond
	time.Sleep(30 * time.Millisecond)
	// Scroll the editor to section 20: the preview shows section 20.
	src := a.editor.Text()
	at := strings.Index(src, "## Section 20\n")
	off := a.editor.Offset().Y
	a.editor.ScrollTo(gfx.Point{Y: a.editor.TextRect(at).Y + off})
	a.root.Frame()
	b, _, ok := a.preview.BlockAt(gfx.Point{X: 50, Y: a.previewView.Offset().Y - notesPreviewTop(a) + 4})
	if !ok || !strings.HasPrefix(src[b.Source:], "## Section 20") {
		got := ""
		if ok {
			got = src[b.Source:min(len(src), b.Source+20)]
		}
		t.Fatalf("preview top shows %q", got)
	}
	// Scroll the preview to section 30: the editor follows.
	at30 := strings.Index(src, "## Section 30\n")
	bl, r, ok := a.preview.SourceBlock(at30)
	if !ok || bl.Source != at30 {
		t.Fatal("no block for section 30")
	}
	a.previewView.ScrollTo(gfx.Point{Y: notesPreviewTop(a) + r.Y})
	a.root.Frame()
	if top := a.editor.TextAt(gfx.Point{X: 8, Y: 2}); top < at30-2 || top > at30+20 {
		t.Fatalf("editor top at %d (%q), want near %d", top, src[top:min(len(src), top+20)], at30)
	}
	// Off: no syncing.
	a.set.ScrollSync = false
	a.editor.ScrollTo(gfx.Point{})
	if a.previewView.Offset().Y == 0 {
		t.Error("preview followed with sync off")
	}
}

func TestAppHighlight(t *testing.T) {
	a, _ := newTestApp(t, map[string]string{"A.md": "# A\n\n```go\nfunc f() {}\n```\n"})
	if a.syntax == nil {
		t.Fatal("grammars did not load")
	}
	if a.editor.Styler() == nil || a.preview.Highlight == nil {
		t.Fatal("highlighting is not on by default")
	}
	if a.syntax.editor.Theme() != a.syntax.light {
		t.Error("light UI should use the light syntax theme")
	}
	a.set.Theme = "dark"
	a.applySettings()
	if a.syntax.editor.Theme() != a.syntax.dark {
		t.Error("dark UI kept the light syntax theme")
	}
	a.set.Highlight = false
	a.applySettings()
	if a.editor.Styler() != nil || a.preview.Highlight != nil {
		t.Error("highlighting still on after turning it off")
	}
	a.set.Highlight = true
	a.applySettings()
	if a.editor.Styler() == nil {
		t.Error("highlighting did not come back")
	}
	// The highlighter was put back: it must hold the text once.
	if a.syntax.editor.ScopesAt(7, 0) != nil {
		t.Error("highlighter holds the text twice after re-attaching")
	}
}

const testAff = "SET UTF-8\nTRY esianrtolcdugmphbyfvkwzESIANRTOLCDUGMPHBYFVKWZ\n"
const testDic = "6\nthe\ncat\nsat\non\nmat\nsee\n"

func TestAppSpell(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"A.md": "Teh cat sat on `qqzv` see [the mat](http://zzq.com/xx) and https://zzw.org\n\n```\nqqzv\n```\n"})
	dicts := filepath.Join(dir, "dicts")
	os.MkdirAll(dicts, 0o755)
	os.WriteFile(filepath.Join(dicts, "xx_YY.aff"), []byte(testAff), 0o644)
	os.WriteFile(filepath.Join(dicts, "xx_YY.dic"), []byte(testDic), 0o644)
	if _, err := openDictionary("zz_ZZ", []string{dicts}); err == nil {
		t.Fatal("found a dictionary that is not there")
	}
	d, err := openDictionary("xx-YY", []string{dicts})
	if err != nil {
		t.Fatal(err)
	}
	words := filepath.Join(dir, "conf", "words.txt")
	os.MkdirAll(filepath.Dir(words), 0o755)
	os.WriteFile(words, []byte("# mine\nRadon\n"), 0o644)
	a.setDictionary(d, words)
	if !d.Check("Radon") {
		t.Error("personal words not loaded")
	}

	marked := func() []string {
		var out []string
		lines := strings.Split(a.editor.Text(), "\n")
		for i, l := range lines {
			for _, st := range a.editor.Styler().StyleLine(i, l) {
				if st.Wavy.A != 0 {
					out = append(out, l[st.Start:st.End])
				}
			}
		}
		return out
	}
	// Code, link targets and bare URLs are skipped; "and" is not in the
	// test dictionary.
	if got := strings.Join(marked(), ","); got != "Teh,and" {
		t.Errorf("marked %q, want Teh,and", got)
	}

	snap(t, a, "spell")

	// The context menu offers the fix, then the usual edit items.
	a.editor.Select(1, 1)
	items := a.editorMenu()
	if len(items) == 0 || items[0].Label != "The" {
		t.Fatalf("menu starts with %v", items)
	}
	if items[len(items)-1].Label != "Select All" {
		t.Error("edit items missing from the menu")
	}
	items[0].Action()
	if !strings.HasPrefix(a.editor.Text(), "The cat") {
		t.Errorf("fix not applied: %q", a.editor.Text()[:10])
	}

	// Add to Dictionary saves the word.
	i := strings.Index(a.editor.Text(), "and")
	a.editor.Select(i, i)
	for _, it := range a.editorMenu() {
		if strings.HasPrefix(it.Label, "Add") {
			it.Action()
		}
	}
	if got := marked(); len(got) != 0 {
		t.Errorf("still marked: %q", got)
	}
	if b, _ := os.ReadFile(words); string(b) != "Radon\nand\n" {
		t.Errorf("word list %q", b)
	}

	// Spelling without colours still skips code.
	a.set.Highlight = false
	a.applySettings()
	if a.editor.Styler() == nil || a.preview.Highlight != nil {
		t.Fatal("spelling should stay on without highlighting")
	}
	a.editor.Replace(0, 3, "Thw")
	if got := strings.Join(marked(), ","); got != "Thw" {
		t.Errorf("without highlighting marked %q", got)
	}
	for i, l := range strings.Split(a.editor.Text(), "\n") {
		for _, st := range a.editor.Styler().StyleLine(i, l) {
			if st.Color.A != 0 || st.Bold {
				t.Errorf("colours shown with highlighting off: %+v", st)
			}
		}
	}

	a.set.SpellCheck = false
	a.applySettings()
	if a.editor.Styler() != nil {
		t.Error("styler left with both off")
	}
	if items := a.editorMenu(); items[0].Label == "The" {
		t.Error("spelling items with spell checking off")
	}
}

func TestSpellLanguages(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANGUAGE", "")
	t.Setenv("LANG", "de_AT.UTF-8")
	if got := strings.Join(spellLanguages(""), " "); got != "de_AT de en_US" {
		t.Errorf("got %q", got)
	}
	if got := strings.Join(spellLanguages("en-GB"), " "); got != "en_GB de_AT de en_US" {
		t.Errorf("got %q", got)
	}
}

func TestAppExportPDF(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"Trip.md": "# Trip\n\nPack the **tent**. See [map](https://example.com/map).\n\n## Food\n\n```go\nx := 1\n```\n"})
	a.set.Theme = "dark"
	a.applySettings()
	out := filepath.Join(dir, "out", "Trip.pdf")
	os.MkdirAll(filepath.Dir(out), 0o755)
	if err := a.exportPDF(out); err != nil {
		t.Fatal(err)
	}
	rd, err := pdf.OpenFile(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	pg, _ := rd.Page(0)
	txt, _ := pg.Text()
	for _, want := range []string{"Trip", "Pack the tent", "Food", "x := 1", "1 / 1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("PDF text lacks %q: %q", want, txt)
		}
	}
	if a.root.Theme().Scheme != widget.Dark {
		t.Error("exporting changed the window's theme")
	}
}

// Only web and mail links are handed to the desktop.
func TestWebLink(t *testing.T) {
	for dest, want := range map[string]bool{
		"https://example.com/a?b#c": true, "http://example.com": true, "mailto:a@example.com": true,
		"HTTPS://example.com": true,
		"file:///etc/passwd":  false, "smb://host/share": false, "vscode://x/y": false,
		"-a Calculator ://": false, "--help://x": false, "javascript://x": false, "https://": false, "://x": false,
	} {
		if got := webLink(dest); got != want {
			t.Errorf("webLink(%q) = %v, want %v", dest, got, want)
		}
	}
}

func TestLookSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.toml")
	os.WriteFile(p, []byte("font_size = 15\n[look]\naccent = \"#009688\"\nradius = 9\n"), 0o644)
	s, err := LoadSettings(p)
	if err != nil || s.Look.Accent != gfx.RGB(0, 150, 136) || s.Look.Radius != 9 {
		t.Fatalf("look: %+v %v", s.Look, err)
	}
	a, _ := newTestApp(t, map[string]string{"a.md": "# A\n"})
	a.set.Look, a.set.FontSize = s.Look, s.FontSize
	a.applySettings()
	th := a.root.Theme()
	if th.Tokens().Accent != s.Look.Accent || th.Radius != 9 || th.FontSize != 15 || !a.root.KeepAccent {
		t.Fatalf("theme: tokens %+v radius %v font %v keep %v", th.Tokens(), th.Radius, th.FontSize, a.root.KeepAccent)
	}
	// Taking the look out of the settings goes back to the built-in one.
	a.set.Look = widget.Tokens{}
	a.applySettings()
	if acc := a.root.Theme().Tokens().Accent; acc != (gfx.Color{}) || a.root.KeepAccent {
		t.Fatalf("after reset: accent %v keep %v", acc, a.root.KeepAccent)
	}
	if b, _ := toml.Marshal(DefaultSettings()); strings.Contains(string(b), "look") {
		t.Errorf("default settings write an empty [look]:\n%s", b)
	}
}

// The menu bar binds its shortcut labels with "Primary" (Command on
// macOS, which App.key uses there, Control elsewhere), so Control-E on
// a Mac must not switch the view; tab cycling stays on Control
// everywhere. window's tests cover how Primary resolves on each
// platform; this checks the app's labels on the platform it runs on.
func TestMenuShortcutsPrimary(t *testing.T) {
	a, _ := newTestApp(t, map[string]string{"A.md": "# A\n"})
	press := func(b *widget.MenuBar, k window.Key, m window.Mods) bool {
		return b.Shortcut(&widget.KeyEvent{Key: k, Mods: m, Pressed: true})
	}
	other := window.ModSuper
	if window.ModPrimary == window.ModSuper {
		other = window.ModCtrl
	}
	b := a.menuBar()
	a.setView("editor")
	if press(b, window.KeyE, other) || press(b, window.KeyQ, other) || a.set.View != "editor" {
		t.Errorf("non-primary shortcuts bound (view %q)", a.set.View)
	}
	if !press(b, window.KeyE, window.ModPrimary) || a.set.View != "split" {
		t.Errorf("Primary+E did not run Editor and Preview (view %q)", a.set.View)
	}
	if !press(b, window.KeyTab, window.ModCtrl) || press(b, window.KeyTab, window.ModSuper) {
		t.Error("tab cycling must stay on Control")
	}
	// The labels are the platform's (macOS: symbols such as ⌃⇧⇥ and
	// ⌃⇞, #82); window's tests check those, so take them from String.
	label := func(s string) string { return window.MustParseShortcut(s).String() }
	md := shortcutsMarkdown()
	for _, want := range []string{
		label("Primary+Shift+N") + " | New folder",
		label("Ctrl+Shift+Tab") + ", " + label("Ctrl+Page Up") + " | Previous tab",
		label("Primary+\\") + " | Show or hide",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("shortcuts list lacks %q:\n%s", want, md)
		}
	}
	if window.ModPrimary == window.ModCtrl && !strings.Contains(md, "| Ctrl+Shift+N | New folder |") {
		t.Errorf("shortcuts list:\n%s", md)
	}
}
