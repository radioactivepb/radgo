package widget

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// stringsLocaleTag parses s or fails the test.
func stringsLocaleTag(t *testing.T, s string) locale.Tag {
	t.Helper()
	tag, err := locale.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return tag
}

// stringsLocalePatterns are the fields that are MessageFormat
// patterns, with arguments to format them with.
var stringsLocalePatterns = map[string]message.Args{
	"FindPosition":              {"current": 3, "total": 12, "more": ""},
	"FindMatches":               {"count": 12, "more": "+"},
	"FindReplaced":              {"count": 2},
	"CursorCount":               {"count": 2},
	"TasksRunning":              {"count": 3},
	"SaturationBrightnessValue": {"saturation": 0.5, "brightness": 0.25},
}

// stringsLocaleArgs lists the argument names of a pattern, sorted: the
// identifiers just inside an opening brace (a plural's sub-messages
// hold text, not identifiers, in every shipped table).
func stringsLocaleArgs(p string) []string {
	var names []string
	for i := 0; i < len(p); i++ {
		if p[i] != '{' {
			continue
		}
		j := i + 1
		for j < len(p) && p[j] != ',' && p[j] != '}' && p[j] != '{' {
			j++
		}
		n := strings.TrimSpace(p[i+1 : j])
		ident := n != "" && strings.IndexFunc(n, func(r rune) bool {
			return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		}) < 0
		if ident && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names
}

// TestStringsTranslations checks every shipped table: complete, plain
// fields with no braces, and each pattern parses, takes the English
// pattern's arguments and formats for counts of every plural category.
func TestStringsTranslations(t *testing.T) {
	en := reflect.ValueOf(englishStrings)
	typ := en.Type()
	for name := range stringsLocalePatterns {
		if _, ok := typ.FieldByName(name); !ok {
			t.Fatalf("no field %s", name)
		}
	}
	for key, tab := range translations {
		v := reflect.ValueOf(*tab)
		f, err := message.New(key, message.Options{})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		for i := range v.NumField() {
			name, s := typ.Field(i).Name, v.Field(i).String()
			if s == "" {
				t.Errorf("%s: Strings.%s not translated", key, name)
				continue
			}
			args, pattern := stringsLocalePatterns[name]
			if !pattern {
				if strings.ContainsAny(s, "{}") {
					t.Errorf("%s: plain Strings.%s has braces: %q", key, name, s)
				}
				continue
			}
			if got, want := stringsLocaleArgs(s), stringsLocaleArgs(en.Field(i).String()); !slices.Equal(got, want) {
				t.Errorf("%s: Strings.%s arguments %v, English %v", key, name, got, want)
			}
			for _, n := range []int{1, 2, 3, 5, 11, 21, 22, 25, 101, 10000, 1000000} {
				a := message.Args{}
				for k, val := range args {
					a[k] = val
				}
				if _, ok := a["count"]; ok {
					a["count"] = n
				}
				if _, err := f.Format(s, a); err != nil {
					t.Errorf("%s: Strings.%s with %d: %v", key, name, n, err)
				}
			}
		}
	}
}

func TestStringsForLocales(t *testing.T) {
	for _, c := range []struct{ tag, undo string }{
		{"de", "Rückgängig"},
		{"de-AT", "Rückgängig"},
		{"de-CH-u-nu-latn", "Rückgängig"},
		{"pt-PT", "Desfazer"},
		{"pt-BR", "Desfazer"},
		{"zh", "撤销"},
		{"zh-CN", "撤销"},
		{"zh-Hans-SG", "撤销"},
		{"zh-TW", "Undo"},   // Traditional script: no table
		{"zh-Hant", "Undo"}, // likewise
		{"sr-Latn", "Undo"},
		{"ru-RU", "Отменить"},
		{"ru-Latn", "Undo"}, // not the usual script
		{"en", "Undo"},
		{"en-GB", "Undo"},
		{"und", "Undo"},
		{"xx", "Undo"},
	} {
		if got := StringsFor(stringsLocaleTag(t, c.tag)).Undo; got != c.undo {
			t.Errorf("%s: Undo %q, want %q", c.tag, got, c.undo)
		}
	}
	if StringsFor(locale.Tag{}) != englishStrings {
		t.Error("zero Tag is not English")
	}
	// A table is filled: a field a translation lacked would be English.
	de := StringsFor(stringsLocaleTag(t, "de"))
	v := reflect.ValueOf(de)
	for i := range v.NumField() {
		if v.Field(i).String() == "" {
			t.Errorf("de: %s empty", v.Type().Field(i).Name)
		}
	}
}

// TestStringsLocaleRoot follows Root.Locale: SetLocale relabels showing
// widgets, SetStrings overrides on top of the locale's table, and
// SetStrings(Strings{}) goes back to the locale's.
func TestStringsLocaleRoot(t *testing.T) {
	area := NewTextArea()
	r, _ := newTestRoot(t, 500, 400, area)
	d := NewDialog("Delete?", NewLabel("Really?"))
	c := d.AddCancelButton("", nil)
	r.ShowDialog(d)
	if c.Text() != "Cancel" {
		t.Fatalf("English cancel %q", c.Text())
	}
	r.SetLocale(stringsLocaleTag(t, "de-DE"))
	if c.Text() != "Abbrechen" {
		t.Errorf("German cancel %q", c.Text())
	}
	if got := stringsMenuLabels(area.EditMenu()); got != "Rückgängig,Wiederholen,Ausschneiden,Kopieren,Einfügen,Alles auswählen" {
		t.Errorf("German menu %q", got)
	}
	r.SetStrings(Strings{Undo: "Zurück"})
	s := r.Strings()
	if s.Undo != "Zurück" || s.Redo != "Wiederholen" {
		t.Errorf("override over German: %q %q", s.Undo, s.Redo)
	}
	r.SetLocale(stringsLocaleTag(t, "fr"))
	if s := r.Strings(); s.Undo != "Zurück" || s.Redo != "Rétablir" || c.Text() != "Annuler" {
		t.Errorf("override over French: %q %q, cancel %q", s.Undo, s.Redo, c.Text())
	}
	r.SetStrings(Strings{})
	if r.Strings() != StringsFor(stringsLocaleTag(t, "fr")) {
		t.Error("SetStrings(Strings{}) did not go back to the locale's table")
	}
	// A whole English table hides the locale's.
	r.SetStrings(StringsFor(stringsLocaleTag(t, "en")))
	if r.Strings() != englishStrings || c.Text() != "Cancel" {
		t.Errorf("English override: cancel %q", c.Text())
	}
	d.Close()
}

// TestStringsLocaleFindCounts checks the FindBar's counts follow the
// locale's plural forms and are shown again when the locale changes.
func TestStringsLocaleFindCounts(t *testing.T) {
	f, c, r := newFindCode(t, strings.Repeat("ab ", 5)+"\n")
	r.SetLocale(stringsLocaleTag(t, "ru"))
	f.Open()
	f.SetQuery("ab")
	r.Frame()
	if f.count.Text() != "1 из 5" {
		t.Fatalf("ru position %q", f.count.Text())
	}
	c.Select(0, 0)
	f.refresh()
	c.Select(1, 1) // no match selected
	f.refresh()
	if f.count.Text() != "5 совпадений" {
		t.Errorf("ru count %q", f.count.Text())
	}
	r.SetLocale(stringsLocaleTag(t, "pl"))
	if f.count.Text() != "5 wyników" {
		t.Errorf("pl count after SetLocale %q", f.count.Text())
	}
	r.SetLocale(stringsLocaleTag(t, "en"))
	if f.count.Text() != "5 matches" {
		t.Errorf("en count %q", f.count.Text())
	}
	r.SetStrings(Strings{FindMatches: "{count, plural, one {# hit} other {# hits"}) // bad: English
	if f.count.Text() != "5 matches" {
		t.Errorf("bad pattern %q", f.count.Text())
	}
	r.SetStrings(Strings{FindMatches: "{count} hits", FindReplaced: "{count} done"})
	if f.count.Text() != "5 hits" {
		t.Errorf("app pattern %q", f.count.Text())
	}
	f.OpenReplace()
	f.repl.SetText("x")
	if n := f.ReplaceAll(); n != 5 || f.count.Text() != "5 done" {
		t.Errorf("replaced %d, %q", n, f.count.Text())
	}
	r.SetLocale(stringsLocaleTag(t, "de"))
	r.SetStrings(Strings{})
	if f.count.Text() != "5 ersetzt" {
		t.Errorf("de replaced %q", f.count.Text())
	}
}

func TestStringsLocaleAccess(t *testing.T) {
	cp := NewColorPicker(gfx.RGB(0, 0, 0), nil)
	r, _ := newTestRoot(t, 600, 600, cp)
	cp.SetHSV(colorspace.HSV{H: 0, S: 0.5, V: 0.25, Alpha: 1})
	tr := r.AccessTree("w")
	n := find(tr, a11y.RoleSlider, "Saturation and brightness")
	if n == nil || n.Description != "saturation 50%, brightness 25%" {
		t.Fatalf("English plane %+v\n%s", n, dump(tr))
	}
	r.SetLocale(stringsLocaleTag(t, "de"))
	tr = r.AccessTree("w")
	n = find(tr, a11y.RoleSlider, "Sättigung und Helligkeit")
	if n == nil || n.Description != "Sättigung 50\u00a0%, Helligkeit 25\u00a0%" {
		t.Errorf("German plane %+v\n%s", n, dump(tr))
	}
}

// TestStringsLocaleEnv: until SetLocale, built-in text follows the
// messages locale (LANGUAGE, LC_ALL, LC_MESSAGES, LANG) and dates
// LC_TIME; after it, both follow the locale given.
func TestStringsLocaleEnv(t *testing.T) {
	for _, c := range []struct {
		env        map[string]string
		text, date string
	}{
		{map[string]string{"LANG": "de_DE.UTF-8"}, "Abbrechen", "de-DE"},
		{map[string]string{"LANG": "de_DE.UTF-8", "LC_MESSAGES": "en_US.UTF-8"}, "Cancel", "de-DE"},
		{map[string]string{"LANG": "en_US.UTF-8", "LC_TIME": "de_DE.UTF-8"}, "Cancel", "de-DE"},
		{map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "fr_FR.UTF-8"}, "Annuler", "en-US"},
		{map[string]string{"LANG": "en_GB.UTF-8", "LANGUAGE": "it:en"}, "Annulla", "en-GB"},
		{map[string]string{"LANG": "C", "LANGUAGE": "it"}, "Cancel", "en-US-u-va-posix"},
		{map[string]string{"LC_ALL": "ru_RU.UTF-8", "LC_MESSAGES": "en_US.UTF-8"}, "Отмена", "ru-RU"},
	} {
		for _, k := range []string{"LANG", "LANGUAGE", "LC_ALL", "LC_MESSAGES", "LC_TIME"} {
			t.Setenv(k, c.env[k])
		}
		r, _ := newTestRoot(t, 200, 100, NewLabel("x"))
		if got := r.Strings().Cancel; got != c.text {
			t.Errorf("%v: text %q, want %q", c.env, got, c.text)
		}
		if got := r.Locale().String(); got != c.date {
			t.Errorf("%v: locale %s, want %s", c.env, got, c.date)
		}
		r.SetLocale(stringsLocaleTag(t, "pl"))
		if got := r.Strings().Cancel; got != "Anuluj" {
			t.Errorf("%v: after SetLocale(pl) text %q", c.env, got)
		}
	}
}
