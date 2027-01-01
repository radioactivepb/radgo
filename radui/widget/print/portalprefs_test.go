package print

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

// portalDicts is what a GTK backend of the portal gives after a choice.
func portalDicts() (settings, pageSetup map[string]any) {
	return map[string]any{
			"printer": "Büro Laser", "n-copies": "3", "collate": "false", "duplex": "horizontal",
			"orientation": "reverse_landscape", "print-pages": "ranges", "page-ranges": "0-2,4",
			"resolution": "600", "use-color": "false",
		}, map[string]any{
			"Name": "iso_a4", "DisplayName": "A4", "PPDName": "A4", "Width": 210.0, "Height": 297.0,
			"MarginTop": 4.0, "MarginBottom": 14.0, "MarginLeft": 6.0, "MarginRight": 6.0,
			"Orientation": "reverse-landscape",
		}
}

func TestPortalSetup(t *testing.T) {
	st, ps := portalDicts()
	got := setupFromPortal(st, ps, false)
	want := &Setup{
		Printer: "Büro Laser", Copies: 3, Collate: Uncollated, Duplex: LongEdge,
		Orientation: ReverseLandscape,
		Paper:       Paper{Name: "iso_a4", DisplayName: "A4", PPDName: "A4", Width: 210, Height: 297},
		Margins:     &Margins{Top: 4, Bottom: 14, Left: 6, Right: 6},
		Pages:       []PageRange{{1, 3}, {5, 5}},
		Portal:      &PortalSetup{Settings: map[string]any{"resolution": "600", "use-color": "false"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("setup %+v, want %+v", got, want)
	}
	// The dictionaries go back as they came, also after JSON.
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var back Setup
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	wantSt, wantPs := portalDicts()
	if gotSt, gotPs := back.portal(false); !reflect.DeepEqual(gotSt, wantSt) || !reflect.DeepEqual(gotPs, wantPs) {
		t.Errorf("dictionaries %v %v, want %v %v", gotSt, gotPs, wantSt, wantPs)
	}
	// The arguments are not the Setup's maps.
	if st2, ps2 := portalDicts(); !reflect.DeepEqual(st, st2) || !reflect.DeepEqual(ps, ps2) {
		t.Errorf("setupFromPortal changed its arguments: %v %v", st, ps)
	}
}

// TestPortalSetupKeeps: what a field can't say stays in Portal and goes
// back to the dialog unchanged.
func TestPortalSetupKeeps(t *testing.T) {
	st := map[string]any{"printer": 7, "n-copies": "0", "collate": "maybe", "duplex": "both",
		"orientation": "sideways", "print-pages": "current", "page-ranges": "x", "paper-format": "iso_a4"}
	ps := map[string]any{"Width": "210", "Height": 297.0, "MarginTop": 4.0, "Name": 4}
	s := setupFromPortal(st, ps, false)
	if want := (&Setup{Portal: &PortalSetup{Settings: st, PageSetup: ps}}); !reflect.DeepEqual(s, want) {
		t.Errorf("setup %+v, want %+v", s, want)
	}
	if gotSt, gotPs := s.portal(false); !reflect.DeepEqual(gotSt, st) || !reflect.DeepEqual(gotPs, ps) {
		t.Errorf("dictionaries %v %v", gotSt, gotPs)
	}
	for _, r := range []string{"", "x", "-1", "0--2", "3-1", "1-", "0-2,", "0-2,x", "+1",
		"0-1-2", "2147483647", "2147483646", "0-99999999999999999999"} {
		if got := parseRanges(r); got != nil {
			t.Errorf("ranges %q: %v", r, got)
		}
	}
}

// TestPortalSetupFieldsWin: a field the app changed speaks against the
// keys kept from before.
func TestPortalSetupFieldsWin(t *testing.T) {
	s := &Setup{
		Paper: Paper{Name: "na_letter", Width: 215.9, Height: 279.4},
		Portal: &PortalSetup{
			Settings: map[string]any{"paper-format": "iso_a4", "paper-width": "210", "paper-height": "297",
				"printer": "old", "quality": "high"},
			PageSetup: map[string]any{"PPDName": "A4", "DisplayName": "A4"},
		},
		Printer: "new",
	}
	st, ps := s.portal(false)
	wantSt := map[string]any{"printer": "new", "quality": "high"}
	wantPs := map[string]any{"Name": "na_letter", "Width": 215.9, "Height": 279.4}
	if !reflect.DeepEqual(st, wantSt) || !reflect.DeepEqual(ps, wantPs) {
		t.Errorf("dictionaries %v %v, want %v %v", st, ps, wantSt, wantPs)
	}
	if len(s.Portal.Settings) != 5 {
		t.Errorf("portal changed the Setup: %v", s.Portal.Settings)
	}
}

func TestPortalSetupEmpty(t *testing.T) {
	for _, s := range []*Setup{nil, {}, {Copies: -1, Duplex: "both", Margins: &Margins{Top: math.NaN()}, Pages: []PageRange{{2, 1}}}} {
		if st, ps := s.portal(false); st != nil || ps != nil {
			t.Errorf("%+v: %v %v, want nothing", s, st, ps)
		}
	}
	if s := setupFromPortal(nil, nil, false); !reflect.DeepEqual(s, &Setup{}) {
		t.Errorf("setup of nothing: %+v", s)
	}
}

// TestPortalSetupKDE: KDE's backend says "yes" and "no", and means the
// short edge by "horizontal".
func TestPortalSetupKDE(t *testing.T) {
	st := map[string]any{"use-color": "yes", "collate": "yes", "duplex": "horizontal", "orientation": "landscape"}
	ps := map[string]any{"PPDName": "A4", "Width": 210.0, "Height": 297.0, "Orientation": "landscape"}
	s := setupFromPortal(st, ps, false)
	if s.Collate != Collated || s.Duplex != ShortEdge {
		t.Fatalf("setup %+v", s)
	}
	gotSt, gotPs := s.portal(kdeAsked("", s))
	if !reflect.DeepEqual(gotSt, st) || !reflect.DeepEqual(gotPs, ps) {
		t.Errorf("dictionaries %v %v", gotSt, gotPs)
	}
	st, ps = (&Setup{Collate: Uncollated, Duplex: LongEdge, Orientation: ReverseLandscape}).portal(true)
	if st["collate"] != "no" || st["duplex"] != "vertical" || ps["Orientation"] != "reverse_landscape" {
		t.Errorf("dictionaries %v %v", st, ps)
	}
	// An answer with no yes or no goes by the desktop.
	if s := setupFromPortal(map[string]any{"duplex": "horizontal"}, nil, true); s.Duplex != ShortEdge {
		t.Errorf("duplex %q", s.Duplex)
	}
	// KDE's backend reads page ranges counted from 1, GTK's from 0; both
	// write them from 0.
	pages := &Setup{Pages: []PageRange{{2, 3}, {5, 5}}}
	for kde, want := range map[bool]string{true: "2-3,5", false: "1-2,4"} {
		if st, _ := pages.portal(kde); st["page-ranges"] != want {
			t.Errorf("kde %v: page-ranges %v, want %v", kde, st["page-ranges"], want)
		}
	}
	for desktop, want := range map[string]bool{"KDE": true, "ubuntu:GNOME": false, "X-Foo:KDE": true, "": false} {
		if got := kdeAsked(desktop, nil); got != want {
			t.Errorf("%q: %v", desktop, got)
		}
	}
}

// TestPortalSetupPaper: the backends want a size and a name.
func TestPortalSetupPaper(t *testing.T) {
	for _, c := range []struct {
		in   Paper
		want map[string]any
	}{
		{Paper{Name: "iso_a4"}, map[string]any{"Name": "iso_a4", "Width": 210.0, "Height": 297.0}},
		{Paper{Width: 100, Height: 148}, map[string]any{"Name": "custom_100x148mm", "Width": 100.0, "Height": 148.0}},
		{Paper{Name: "om_folio"}, map[string]any{"Name": "om_folio"}},
	} {
		if _, ps := (&Setup{Paper: c.in}).portal(false); !reflect.DeepEqual(ps, c.want) {
			t.Errorf("%+v: %v, want %v", c.in, ps, c.want)
		}
	}
	s := setupFromPortal(nil, map[string]any{"Width": math.Inf(1), "MarginTop": math.NaN(), "MarginBottom": -1.0, "MarginLeft": 0.0, "MarginRight": 0.0}, false)
	if _, err := json.Marshal(s); err != nil || s.Margins != nil {
		t.Errorf("setup %+v: %v", s, err)
	}
}
