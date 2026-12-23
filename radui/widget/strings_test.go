package widget

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// stringsMenuLabels returns the non-separator labels of items.
func stringsMenuLabels(items []*MenuItem) string {
	var l []string
	for _, it := range items {
		if !it.Separator {
			l = append(l, it.Label)
		}
	}
	return strings.Join(l, ",")
}

func TestStringsEnglishComplete(t *testing.T) {
	v := reflect.ValueOf(englishStrings)
	for i := range v.NumField() {
		if v.Field(i).Kind() != reflect.String {
			t.Errorf("Strings.%s is not a string", v.Type().Field(i).Name)
		} else if v.Field(i).String() == "" {
			t.Errorf("Strings.%s has no English default", v.Type().Field(i).Name)
		}
	}
	var nilRoot *Root
	if nilRoot.Strings() != englishStrings {
		t.Error("nil Root's table is not English")
	}
}

func TestStringsOverride(t *testing.T) {
	r, _ := newTestRoot(t, 300, 200, NewLabel("x"))
	if r.Strings() != englishStrings {
		t.Fatal("new Root's table is not English")
	}
	r.SetStrings(Strings{Undo: "Rückgängig", Cancel: "Abbrechen"})
	got := r.Strings()
	if got.Undo != "Rückgängig" || got.Cancel != "Abbrechen" || got.Redo != "Redo" || got.OK != "OK" {
		t.Errorf("filled table %+v", got)
	}
	r.SetStrings(Strings{})
	if r.Strings() != englishStrings {
		t.Error("SetStrings(Strings{}) did not restore English")
	}
}

func TestStringsEditMenus(t *testing.T) {
	area := NewTextArea()
	code := NewCodeEditor()
	r, _ := newTestRoot(t, 400, 300, Column(area, code))
	r.SetStrings(Strings{Undo: "Rückgängig", SelectAll: "Alles auswählen"})
	want := "Rückgängig,Redo,Cut,Copy,Paste,Alles auswählen"
	if got := stringsMenuLabels(area.EditMenu()); got != want {
		t.Errorf("TextArea menu %q, want %q", got, want)
	}
	if got := stringsMenuLabels(code.EditMenu()); got != want {
		t.Errorf("CodeEditor menu %q, want %q", got, want)
	}
}

func TestStringsDialogs(t *testing.T) {
	r, _ := newTestRoot(t, 500, 400, NewLabel("x"))
	d := NewDialog("Delete?", NewLabel("Really?"))
	c := d.AddCancelButton("", nil)
	own := d.AddCancelButton("Keep", nil)
	if c.Text() != "Cancel" {
		t.Errorf("unshown cancel %q", c.Text())
	}
	r.SetStrings(Strings{Cancel: "Abbrechen", OK: "Gut"})
	r.ShowDialog(d)
	if c.Text() != "Abbrechen" || own.Text() != "Keep" {
		t.Errorf("shown cancel %q, own %q", c.Text(), own.Text())
	}
	// A change of table relabels a showing dialog, but not a label
	// the app changed since.
	r.SetStrings(Strings{Cancel: "Annuler"})
	if c.Text() != "Annuler" {
		t.Errorf("relabelled cancel %q", c.Text())
	}
	c.SetText("Never mind")
	r.SetStrings(Strings{Cancel: "Abbrechen"})
	if c.Text() != "Never mind" {
		t.Errorf("app's label replaced: %q", c.Text())
	}
	d.Close()

	r.SetStrings(Strings{Cancel: "Abbrechen", OK: "Gut"})
	a := r.Alert("Done", "Saved.", nil)
	if a.Default == nil || a.Default.Text() != "Gut" {
		t.Errorf("Alert button %v", a.Default)
	}
	a.Close()
	cf := r.Confirm("Delete?", "Really?", "", "", nil)
	if cf.Default == nil || cf.Default.Text() != "Gut" {
		t.Errorf("Confirm button %v", cf.Default)
	}
	if tr := r.AccessTree("w"); find(tr, a11y.RoleButton, "Abbrechen") == nil {
		t.Errorf("Confirm has no Abbrechen button\n%s", dump(tr))
	}
	cf.Close()
	cf = r.Confirm("Delete?", "Really?", "Löschen", "Behalten", nil)
	if cf.Default.Text() != "Löschen" {
		t.Errorf("given confirm label %q", cf.Default.Text())
	}
	cf.Close()
	p := r.Prompt("Name", "", "a", "", nil)
	if p.Default == nil || p.Default.Text() != "Gut" {
		t.Errorf("Prompt button %v", p.Default)
	}
	p.Close()
}

func TestStringsAccessNames(t *testing.T) {
	cal := NewCalendar(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), nil)
	cal.Locale = "en"
	pal := NewCommandPalette([]Command{{Title: "Open"}})
	cp := NewColorPicker(gfx.RGB(10, 20, 30), nil)
	r, _ := newTestRoot(t, 600, 900, Column(cal, pal, cp))
	if tr := r.AccessTree("w"); find(tr, a11y.RoleButton, "Next month") == nil ||
		find(tr, a11y.RoleDialog, "Command palette") == nil {
		t.Fatalf("English names missing\n%s", dump(tr))
	}
	r.SetStrings(Strings{
		NextMonth: "Nächster Monat", CommandPalette: "Befehlspalette",
		Hue: "Farbton", CommandPlaceholder: "Befehl eingeben", NoMatchingCommands: "Nichts",
	})
	tr := r.AccessTree("w")
	for _, n := range []struct {
		role a11y.Role
		name string
	}{{a11y.RoleButton, "Nächster Monat"}, {a11y.RoleButton, "Previous month"}, {a11y.RoleDialog, "Befehlspalette"}} {
		if find(tr, n.role, n.name) == nil {
			t.Errorf("no %v %q\n%s", n.role, n.name, dump(tr))
		}
	}
	if cp.hue.Label != "Farbton" || cp.alpha.Label != "Opacity" {
		t.Errorf("colour picker names %q, %q", cp.hue.Label, cp.alpha.Label)
	}
	if pal.field.Placeholder != "Befehl eingeben" || pal.empty.Text() != "Nichts" || pal.list.Label != "Commands" {
		t.Errorf("palette %q %q %q", pal.field.Placeholder, pal.empty.Text(), pal.list.Label)
	}
	// A widget joining a Root takes its table.
	cp2 := NewColorPicker(gfx.RGB(0, 0, 0), nil)
	if cp2.hue.Label != "Hue" {
		t.Errorf("detached picker %q", cp2.hue.Label)
	}
	r.SetContent(cp2)
	if cp2.hue.Label != "Farbton" {
		t.Errorf("attached picker %q", cp2.hue.Label)
	}
}

func TestStringsToastClose(t *testing.T) {
	r, _ := newTestRoot(t, 500, 400, NewLabel("x"))
	r.SetStrings(Strings{Close: "Schließen"})
	r.ShowToast(Toast{Text: "Saved"})
	r.Layout()
	if tr := r.AccessTree("w"); find(tr, a11y.RoleButton, "Schließen") == nil {
		t.Errorf("toast close not named\n%s", dump(tr))
	}
}

func TestStringsSwatchesTaskDatePicker(t *testing.T) {
	cp := NewColorPicker(gfx.RGB(10, 20, 30), nil)
	cp.SetSwatches([]gfx.Color{gfx.RGB(255, 0, 0)})
	dv := NewDocView(Block{Kind: BlockList, Children: []Block{
		{Kind: BlockItem, Task: true, Children: []Block{{Kind: BlockParagraph, Spans: []Span{Plain("Buy milk")}}}},
	}})
	dp := NewDatePicker(time.Time{}, nil)
	own := NewDatePicker(time.Time{}, nil)
	own.Placeholder = "When?"
	r, _ := newTestRoot(t, 600, 900, Column(cp, dv, dp, own))
	if tr := r.AccessTree("w"); find(tr, a11y.RoleList, "Swatches") == nil || find(tr, a11y.RoleCheckBox, "Done") == nil {
		t.Fatalf("English names missing\n%s", dump(tr))
	}
	if dp.Text() != "Pick a date" {
		t.Errorf("placeholder %q", dp.Text())
	}
	r.SetStrings(Strings{Swatches: "Farbfelder", Done: "Erledigt", PickADate: "Datum wählen"})
	tr := r.AccessTree("w")
	if find(tr, a11y.RoleList, "Farbfelder") == nil || find(tr, a11y.RoleCheckBox, "Erledigt") == nil {
		t.Errorf("translated names missing\n%s", dump(tr))
	}
	if dp.Text() != "Datum wählen" || own.Text() != "When?" {
		t.Errorf("placeholders %q, %q", dp.Text(), own.Text())
	}
	// A placeholder the app changes stays; back to English otherwise.
	dp.Placeholder = "Termin"
	r.SetStrings(Strings{})
	if dp.Text() != "Termin" {
		t.Errorf("app placeholder relabelled: %q", dp.Text())
	}
	dp2 := NewDatePicker(time.Time{}, nil)
	r.SetContent(dp2)
	r.SetStrings(Strings{PickADate: "Datum wählen"})
	if dp2.Text() != "Datum wählen" {
		t.Errorf("attached picker %q", dp2.Text())
	}
}

// Built-in text of the widgets merged into 0.3 alongside #268: Banner,
// Chip, Breadcrumb, Toolbar overflow, TaskView and FindBar.
func TestStrings21Widgets(t *testing.T) {
	banner := NewBanner(BannerWarning, "Changed on disk")
	chip := NewChip("tag")
	chip.OnRemove = func() {}
	crumbs := NewBreadcrumb("home", "user", "projects", "radui", "widget", "docs", "notes", "drafts")
	tb := NewToolbar(NewButton("One", nil), NewButton("Two", nil))
	tb.SetOverflow(true)
	tv := NewTaskView()
	tv.ShowIdle = true
	ed := NewCodeEditor()
	ed.SetText("abc")
	fb := NewFindBar(ed, nil)
	r, _ := newTestRoot(t, 300, 600, Column(banner, chip, crumbs, tb, tv, Grow(fb, 1)))
	r.Layout()
	tr := r.AccessTree("w")
	if n := find(tr, a11y.RoleAlert, "Changed on disk"); n == nil || n.Description != "Warning" ||
		find(tr, a11y.RoleButton, "Remove") == nil || find(tr, a11y.RoleButton, "Close") == nil {
		t.Fatalf("English names missing\n%s", dump(tr))
	}
	if tb.more.Label != "More" || tv.cancel.Text() != "Cancel" || fb.query.Placeholder != "Find" || fb.replAllB.Text() != "Replace All" {
		t.Fatalf("English labels: %q %q %q %q", tb.more.Label, tv.cancel.Text(), fb.query.Placeholder, fb.replAllB.Text())
	}
	r.SetStrings(Strings{
		Close: "Schließen", BannerWarning: "Warnung", Remove: "Entfernen", More: "Mehr",
		Cancel: "Abbrechen", Find: "Suchen", ReplaceAll: "Alle ersetzen", ShowReplace: "Ersetzen zeigen",
		MatchCase: "Groß/klein", NoResults: "Keine Treffer",
	})
	r.Layout()
	tr = r.AccessTree("w")
	if n := find(tr, a11y.RoleAlert, "Changed on disk"); n == nil || n.Description != "Warnung" ||
		find(tr, a11y.RoleButton, "Entfernen") == nil || find(tr, a11y.RoleButton, "Schließen") == nil {
		t.Errorf("translated names missing\n%s", dump(tr))
	}
	if crumbs.first > 0 {
		if find(tr, a11y.RoleButton, "Mehr") == nil {
			t.Errorf("breadcrumb more not translated\n%s", dump(tr))
		}
	}
	if tb.more.Label != "Mehr" || tv.cancel.Text() != "Abbrechen" {
		t.Errorf("toolbar %q, task view %q", tb.more.Label, tv.cancel.Text())
	}
	if fb.query.Placeholder != "Suchen" || fb.query.Label != "Suchen" || fb.replAllB.Text() != "Alle ersetzen" ||
		fb.expand.Label != "Ersetzen zeigen" || fb.toggles[0].Label != "Groß/klein" || fb.prev.Label != "Previous match" ||
		fb.closeB.Label != "Schließen" {
		t.Errorf("find bar %q %q %q %q %q %q", fb.query.Placeholder, fb.replAllB.Text(), fb.expand.Label,
			fb.toggles[0].Label, fb.prev.Label, fb.closeB.Label)
	}
	// The count's messages follow the table too.
	fb.Open()
	fb.query.SetText("zzz")
	fb.refresh()
	if fb.count.Text() != "Keine Treffer" {
		t.Errorf("count %q", fb.count.Text())
	}
	r.SetStrings(Strings{})
	if fb.count.Text() != "No results" || tv.cancel.Text() != "Cancel" {
		t.Errorf("back to English: count %q, cancel %q", fb.count.Text(), tv.cancel.Text())
	}
	// A Cancel label the app set stays.
	tv.CancelButton().SetText("Stop")
	r.SetStrings(Strings{Cancel: "Abbrechen"})
	if tv.cancel.Text() != "Stop" {
		t.Errorf("app label relabelled: %q", tv.cancel.Text())
	}
}

// The inline rename field of a List (#270) is named from the table.
func TestStringsRename(t *testing.T) {
	l := NewList(2, func(i int) string { return []string{"a", "b"}[i] })
	l.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 300, 200, l)
	r.SetStrings(Strings{Rename: "Umbenennen"})
	l.Focus()
	if !l.BeginEdit(0) {
		t.Fatal("BeginEdit")
	}
	if l.rename.field.Label != "Umbenennen" {
		t.Errorf("rename field %q", l.rename.field.Label)
	}
}
