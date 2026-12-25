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
	ranges := func(r ...PageRange) *Setup { return &Setup{Pages: r} }
	paper := func(w, h float64) *Setup { return &Setup{Paper: Paper{Width: w, Height: h}} }
	name := func(n string) *Setup { return &Setup{Paper: Paper{Name: n}} }
	for _, c := range []struct {
		name string
		in   *Setup
		want macPrefs
	}{
		{"nil", nil, macPrefs{}},
		{"empty", &Setup{}, macPrefs{}},
		{"all fields", &Setup{
			Printer: "Büro Laser", Copies: 3, Collate: Uncollated, Duplex: LongEdge,
			Orientation: ReverseLandscape, Pages: []PageRange{{1, 3}},
			Paper: Paper{Name: "iso_a4", Width: 210, Height: 297},
		}, macPrefs{printer: "Büro Laser", copies: 3, collate: 2, orient: 2, duplex: 2,
			first: 1, last: 3, paperW: a4W, paperH: a4H, paper: "iso-a4"}},
		{"collate", &Setup{Collate: Collated}, macPrefs{collate: 1}},
		{"one sided", &Setup{Duplex: OneSided}, macPrefs{duplex: 1}},
		{"short edge", &Setup{Duplex: ShortEdge}, macPrefs{duplex: 3}},
		{"reverse portrait", &Setup{Orientation: ReversePortrait}, macPrefs{orient: 1}},
		{"copies capped", &Setup{Copies: 100000}, macPrefs{copies: maxCopies}},
		{"one page", ranges(PageRange{5, 5}), macPrefs{first: 5, last: 5}},
		{"several ranges", ranges(PageRange{8, 9}, PageRange{2, 2}, PageRange{4, 5}), macPrefs{first: 2, last: 9}},
		{"swapped size", paper(297, 210), macPrefs{paperW: a4W, paperH: a4H}},
		{"inner hyphen", name("na_number-10"), macPrefs{paper: "na-number-10"}},
		{"other name", name("custom_100x148mm"), macPrefs{}},
		{"bare class", name("iso_"), macPrefs{}},

		{"unknown constants", &Setup{Collate: "maybe", Orientation: "sideways", Duplex: "both"}, macPrefs{}},
		{"negative copies", &Setup{Copies: -2}, macPrefs{}},
		{"page 0", ranges(PageRange{0, 2}), macPrefs{}},
		{"backwards", ranges(PageRange{1, 2}, PageRange{3, 1}), macPrefs{}},
		{"huge page", ranges(PageRange{1, math.MaxInt32}), macPrefs{}},
		{"NaN", paper(math.NaN(), 297), macPrefs{}},
		{"Inf", paper(210, math.Inf(1)), macPrefs{}},
		{"huge", paper(1e300, 297), macPrefs{}},
		{"negative", paper(-210, 297), macPrefs{}},
	} {
		if got := macPrefsFromSetup(c.in); !sameMacPrefs(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestMacPrefsSetup(t *testing.T) {
	for _, c := range []struct {
		name string
		in   macPrefs
		want Setup
	}{
		{"zero", macPrefs{}, Setup{}},
		{"all fields",
			macPrefs{printer: "P", copies: 2, collate: 1, orient: 2, duplex: 3, first: 1, last: 3,
				paperW: 72, paperH: 144, paper: "na-number-10"},
			Setup{Printer: "P", Copies: 2, Collate: Collated, Orientation: Landscape, Duplex: ShortEdge,
				Pages: []PageRange{{1, 3}}, Paper: Paper{Name: "na_number-10", Width: 25.4, Height: 50.8}}},
		{"one page", macPrefs{collate: 2, orient: 1, duplex: 2, first: 5, last: 5},
			Setup{Collate: Uncollated, Orientation: Portrait, Duplex: LongEdge, Pages: []PageRange{{5, 5}}}},
		{"out of range",
			macPrefs{copies: -1, collate: 3, orient: 3, duplex: 4, first: 3, last: 1,
				paperW: math.NaN(), paperH: math.Inf(1), paper: "A4"},
			Setup{}},
		{"copies capped", macPrefs{copies: 100000}, Setup{Copies: maxCopies}},
	} {
		if s := c.in.setup(); !reflect.DeepEqual(*s, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, *s, c.want)
		}
	}
}

func TestMacPrefsRoundTrip(t *testing.T) {
	for _, p := range []macPrefs{
		{},
		{printer: "P", copies: 1, collate: 1, orient: 1, duplex: 1, first: 1, last: 1,
			paperW: a4W, paperH: a4H, paper: "iso-a4"},
		{copies: maxCopies, collate: 2, orient: 2, duplex: 3, first: 3, last: math.MaxInt32 - 1,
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
