package x11

import (
	"slices"
	"testing"
)

// SetData without text: TARGETS lists only TARGETS, TIMESTAMP and the
// extra targets; text targets are refused, extra ones served; Get and
// Owned see no text.
func TestSelectionSetDataNoText(t *testing.T) {
	f, s := newSelServer(t)
	html := f.A("text/html")
	if err := s.SetData(false, "", false, map[uint32][]byte{html: []byte("<b>x</b>")}); err != nil {
		t.Fatal(err)
	}
	ts, err := s.Targets(false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint32{f.A("TARGETS"), f.A("TIMESTAMP"), html}; !slices.Equal(ts, want) {
		t.Errorf("targets %v, want %v", ts, want)
	}
	if d, err := s.Read(false, html); err != nil || string(d) != "<b>x</b>" {
		t.Errorf("Read html %q %v", d, err)
	}
	if _, err := s.Read(false, f.A("UTF8_STRING")); err == nil {
		t.Error("Read text from a selection without text")
	}
	if _, err := s.Read(false, f.A("TARGETS")); err == nil {
		t.Error("Read TARGETS as data")
	}
	if _, ok := s.Owned(false); ok {
		t.Error("Owned reports text")
	}
	if _, err := s.Get(false); err != ErrNoSelection {
		t.Errorf("Get: %v", err)
	}
	_, _, _, ok := s.convertOwned(&s.own[0], AtomString)
	if ok {
		t.Error("STRING served without text")
	}

	// With text, both kinds.
	if err := s.SetData(false, "hi", true, map[uint32][]byte{html: []byte("<b>hi</b>")}); err != nil {
		t.Fatal(err)
	}
	ts, _ = s.Targets(false)
	if !slices.Contains(ts, f.A("UTF8_STRING")) || !slices.Contains(ts, html) {
		t.Errorf("targets with text %v", ts)
	}
	if d, err := s.Read(false, f.A("UTF8_STRING")); err != nil || string(d) != "hi" {
		t.Errorf("Read text %q %v", d, err)
	}
	if txt, err := s.Get(false); err != nil || txt != "hi" {
		t.Errorf("Get %q %v", txt, err)
	}
}
