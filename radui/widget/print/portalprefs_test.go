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
		"Orientation": "reverse_landscape",
	}
}

func TestPortalSetup(t *testing.T) {
	st, ps := portalDicts()
	got := setupFromPortal(st, ps)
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
	if gotSt, gotPs := back.portal(); !reflect.DeepEqual(gotSt, wantSt) || !reflect.DeepEqual(gotPs, wantPs) {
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
	s := setupFromPortal(st, ps)
	if want := (&Setup{Portal: &PortalSetup{Settings: st, PageSetup: ps}}); !reflect.DeepEqual(s, want) {
		t.Errorf("setup %+v, want %+v", s, want)
	}
	if gotSt, gotPs := s.portal(); !reflect.DeepEqual(gotSt, st) || !reflect.DeepEqual(gotPs, ps) {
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
	st, ps := s.portal()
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
		if st, ps := s.portal(); st != nil || ps != nil {
			t.Errorf("%+v: %v %v, want nothing", s, st, ps)
		}
	}
	if s := setupFromPortal(nil, nil); !reflect.DeepEqual(s, &Setup{}) {
		t.Errorf("setup of nothing: %+v", s)
	}
}
