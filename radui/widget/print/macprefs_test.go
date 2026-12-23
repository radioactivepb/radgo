package print

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

const (
	a4W, a4H         = 210 * 72 / 25.4, 297 * 72 / 25.4
	letterW, letterH = 612.0, 792.0
)

// sameMacPrefs compares p and q, allowing the paper size the rounding of
// its trip through millimetres.
func sameMacPrefs(p, q macPrefs) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	ok := near(p.paperW, q.paperW) && near(p.paperH, q.paperH)
	p.paperW, p.paperH, q.paperW, q.paperH = 0, 0, 0, 0
	return ok && p == q
}

func TestMacPrefsFromSetup(t *testing.T) {
	set := func(kv ...any) *Setup { return &Setup{Settings: pairs(kv)} }
	page := func(kv ...any) *Setup { return &Setup{PageSetup: pairs(kv)} }
	ranges := func(r any) *Setup { return set("print-pages", "ranges", "page-ranges", r) }
	for _, c := range []struct {
		name string
		in   *Setup
		want macPrefs
	}{
		{"nil", nil, macPrefs{}},
		{"empty", &Setup{}, macPrefs{}},
		{"all keys", &Setup{
			Settings: map[string]any{
				"printer": "Büro Laser", "n-copies": "3", "collate": "false",
				"orientation": "reverse-landscape", "duplex": "horizontal",
				"print-pages": "ranges", "page-ranges": "0-2",
			},
			PageSetup: map[string]any{"Name": "iso_a4", "Width": 210.0, "Height": 297.0},
		}, macPrefs{printer: "Büro Laser", copies: 3, collate: 2, orient: 2, duplex: 2,
			first: 1, last: 3, paperW: a4W, paperH: a4H, paper: "iso-a4"}},
		{"collate", set("collate", "true"), macPrefs{collate: 1}},
		{"simplex", set("duplex", "simplex"), macPrefs{duplex: 1}},
		{"short edge", set("duplex", "vertical"), macPrefs{duplex: 3}},
		{"reverse_", set("orientation", "reverse_portrait"), macPrefs{orient: 1}},
		{"page setup first", &Setup{
			Settings:  map[string]any{"orientation": "portrait"},
			PageSetup: map[string]any{"Orientation": "reverse_landscape"},
		}, macPrefs{orient: 2}},
		{"copies capped", set("n-copies", "100000"), macPrefs{copies: maxCopies}},
		{"one page", ranges("4"), macPrefs{first: 5, last: 5}},
		{"several ranges", ranges("7-8,1,3-4"), macPrefs{first: 2, last: 9}},
		{"highest page", ranges("2147483646"), macPrefs{first: math.MaxInt32, last: math.MaxInt32}},
		{"ranges unused", set("print-pages", "all", "page-ranges", "0-2"), macPrefs{}},
		{"no print-pages", set("page-ranges", "0-2"), macPrefs{}},
		{"swapped size", page("Width", 297.0, "Height", 210.0), macPrefs{paperW: a4W, paperH: a4H}},
		{"inner hyphen", page("Name", "na_number-10"), macPrefs{paper: "na-number-10"}},
		{"other name", page("Name", "custom_100x148mm"), macPrefs{}},
		{"bare class", page("Name", "iso_"), macPrefs{}},

		{"wrong types", &Setup{
			Settings: map[string]any{"printer": 7, "n-copies": 2.0, "collate": true,
				"orientation": 1, "duplex": 2, "print-pages": true, "page-ranges": 4},
			PageSetup: map[string]any{"Width": "210", "Height": 297.0, "Name": 4, "Orientation": []any{}},
		}, macPrefs{}},
		{"nonsense", set("n-copies", "0", "collate", "maybe", "orientation", "sideways",
			"duplex", "both"), macPrefs{}},
		{"negative copies", set("n-copies", "-2"), macPrefs{}},
		{"huge copies", set("n-copies", "99999999999999999999"), macPrefs{}},
		{"NaN", page("Width", math.NaN(), "Height", 297.0), macPrefs{}},
		{"Inf", page("Width", 210.0, "Height", math.Inf(1)), macPrefs{}},
		{"huge", page("Width", 1e300, "Height", 297.0), macPrefs{}},
		{"tiny", page("Width", -210.0, "Height", 297.0), macPrefs{}},
	} {
		if got := macPrefsFromSetup(c.in); !sameMacPrefs(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	for _, r := range []any{"", "x", "-1", "0--2", "3-1", "1-", "0-2,", "0-2,x", "+1",
		"0-1-2", "2147483647", "0-99999999999999999999", nil} {
		if got := macPrefsFromSetup(ranges(r)); got != (macPrefs{}) {
			t.Errorf("ranges %v: %+v", r, got)
		}
	}
}

func pairs(kv []any) map[string]any {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func TestMacPrefsSetup(t *testing.T) {
	all := map[string]any{"print-pages": "all"}
	none := map[string]any{}
	for _, c := range []struct {
		name           string
		in             macPrefs
		settings, page map[string]any
	}{
		{"zero", macPrefs{}, all, none},
		{"all fields",
			macPrefs{printer: "P", copies: 2, collate: 1, orient: 2, duplex: 3, first: 1, last: 3,
				paperW: 72, paperH: 144, paper: "na-number-10"},
			map[string]any{"printer": "P", "n-copies": "2", "collate": "true", "orientation": "landscape",
				"duplex": "vertical", "print-pages": "ranges", "page-ranges": "0-2"},
			map[string]any{"Orientation": "landscape", "Width": 25.4, "Height": 50.8, "Name": "na_number-10"}},
		{"one page", macPrefs{collate: 2, orient: 1, duplex: 2, first: 5, last: 5},
			map[string]any{"collate": "false", "orientation": "portrait", "duplex": "horizontal",
				"print-pages": "ranges", "page-ranges": "4"},
			map[string]any{"Orientation": "portrait"}},
		{"out of range",
			macPrefs{copies: -1, collate: 3, orient: 3, duplex: 4, first: 3, last: 1,
				paperW: math.NaN(), paperH: math.Inf(1), paper: "A4"},
			all, none},
		{"copies capped", macPrefs{copies: 100000},
			map[string]any{"n-copies": "999", "print-pages": "all"}, none},
	} {
		s := c.in.setup()
		if !reflect.DeepEqual(s.Settings, c.settings) {
			t.Errorf("%s: settings %v, want %v", c.name, s.Settings, c.settings)
		}
		if !reflect.DeepEqual(s.PageSetup, c.page) {
			t.Errorf("%s: page setup %v, want %v", c.name, s.PageSetup, c.page)
		}
	}
}

func TestMacPrefsRoundTrip(t *testing.T) {
	for _, p := range []macPrefs{
		{},
		{printer: "P", copies: 1, collate: 1, orient: 1, duplex: 1, first: 1, last: 1,
			paperW: a4W, paperH: a4H, paper: "iso-a4"},
		{copies: maxCopies, collate: 2, orient: 2, duplex: 3, first: 3, last: math.MaxInt32,
			paperW: letterW, paperH: letterH, paper: "na-letter"},
		{duplex: 2, paper: "jis-b5"},
		{paper: "om-folio"},
		{paper: "roc-16k"},
		{paper: "prc-32k"},
	} {
		s := p.setup()
		if got := macPrefsFromSetup(s); !sameMacPrefs(got, p) {
			t.Errorf("round trip %+v, want %+v", got, p)
		}
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var back Setup
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if got := macPrefsFromSetup(&back); !sameMacPrefs(got, p) {
			t.Errorf("JSON round trip %+v, want %+v", got, p)
		}
	}
}

// TestMacPrefsFromWindowsSetup: a Setup kept from a Windows print starts
// the macOS dialog with the same choices.
func TestMacPrefsFromWindowsSetup(t *testing.T) {
	s := winPrintA4At600.setup(devPrefs{printer: "P", copies: 2, collate: 1, landscape: 1, duplex: dmDupVertical, paper: 9})
	got := macPrefsFromSetup(s)
	// The DC's size is in whole device units, so it is only near A4.
	if math.Abs(got.paperW-a4W) > 1 || math.Abs(got.paperH-a4H) > 1 {
		t.Errorf("paper %g x %g", got.paperW, got.paperH)
	}
	got.paperW, got.paperH = 0, 0
	want := macPrefs{printer: "P", copies: 2, collate: 1, orient: 2, duplex: 2, paper: "iso-a4"}
	if got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}
