package gfx

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestColorText(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Color
		out  string
	}{
		{"#000", RGB(0, 0, 0), "#000000"},
		{"#F80", RGB(0xff, 0x88, 0), "#ff8800"},
		{"#f808", RGBA(0xff, 0x88, 0, 0x88), "#ff880088"},
		{"#1a2B3c", RGB(0x1a, 0x2b, 0x3c), "#1a2b3c"},
		{"#1a2b3c00", RGBA(0x1a, 0x2b, 0x3c, 0), "#1a2b3c00"},
		{"#ffffffff", RGB(255, 255, 255), "#ffffff"},
	} {
		c, err := ParseColor(tc.in)
		if err != nil || c != tc.want {
			t.Errorf("ParseColor(%q) = %v, %v; want %v", tc.in, c, err, tc.want)
		}
		if s := c.String(); s != tc.out {
			t.Errorf("%q: String = %q, want %q", tc.in, s, tc.out)
		}
		if back, err := ParseColor(c.String()); err != nil || back != c {
			t.Errorf("%q: round trip gave %v, %v", tc.in, back, err)
		}
	}
	for _, bad := range []string{"", "#", "fff", "#ff", "#fffff", "#fffffff", "#ggg", "#12345g", "#fff ", " #fff", "#ff00ff000"} {
		c := RGB(1, 2, 3)
		if err := c.UnmarshalText([]byte(bad)); !errors.Is(err, ErrColorSyntax) {
			t.Errorf("UnmarshalText(%q) error = %v", bad, err)
		}
		if c != RGB(1, 2, 3) {
			t.Errorf("UnmarshalText(%q) changed the colour to %v", bad, c)
		}
	}
}

func TestColorJSON(t *testing.T) {
	type theme struct {
		Accent Color
		Stops  []Color
	}
	in := theme{RGB(0, 150, 136), []Color{RGBA(255, 0, 0, 128), Transparent}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Accent":"#009688","Stops":["#ff000080","#00000000"]}`; string(b) != want {
		t.Fatalf("json = %s, want %s", b, want)
	}
	var out theme
	if err := json.Unmarshal(b, &out); err != nil || fmt.Sprint(out) != fmt.Sprint(in) {
		t.Fatalf("round trip = %v, %v", out, err)
	}
}

func FuzzColorText(f *testing.F) {
	f.Add("#fff")
	f.Add("#01234567")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := ParseColor(s)
		if err != nil {
			return
		}
		back, err := ParseColor(c.String())
		if err != nil || back != c {
			t.Fatalf("%q -> %v -> %q -> %v, %v", s, c, c.String(), back, err)
		}
	})
}
