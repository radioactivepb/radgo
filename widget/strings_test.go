package widget

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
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
