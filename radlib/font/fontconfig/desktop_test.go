package fontconfig

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

var errNotFound = &dbus.CallError{Name: "org.freedesktop.portal.Error.NotFound", Message: "no such setting"}

func TestParsePango(t *testing.T) {
	cases := map[string]DesktopFont{
		"Cantarell 11":                   {"Cantarell", 11},
		"Adwaita Sans 11":                {"Adwaita Sans", 11},
		"Noto Sans Bold Italic 10":       {"Noto Sans", 10},
		"DejaVu Sans Mono, Monospace 12": {"DejaVu Sans Mono", 12},
		"Source Code Pro Semi-Bold 10.5": {"Source Code Pro", 10.5},
		"Sans 13px":                      {"Sans", 0},
		"Inter Variable 11 @wght=400":    {"Inter Variable", 11},
		"Ubuntu":                         {"Ubuntu", 0},
		",Fira Sans 9":                   {"Fira Sans", 9},
		"":                               {},
		"12":                             {},
		"Bold 12":                        {},
	}
	for in, want := range cases {
		got, ok := parsePango(in)
		if got != want || ok != (want.Family != "") {
			t.Errorf("parsePango(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
}

func TestParseQFont(t *testing.T) {
	cases := map[string]DesktopFont{
		"Noto Sans,10,-1,5,400,0,0,0,0,0,0,0,0,0,0,1": {"Noto Sans", 10},
		"Hack,9.5,-1,5,50,0,0,0,0,0":                  {"Hack", 9.5},
		"Pixel Font,-1,14,5,50,0,0,0,0,0":             {"Pixel Font", 0},
		"Ubuntu":                                      {"Ubuntu", 0},
		"":                                            {},
		" ,10":                                        {},
	}
	for in, want := range cases {
		got, ok := parseQFont(in)
		if got != want || ok != (want.Family != "") {
			t.Errorf("parseQFont(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
}

func TestReadDesktopKDE(t *testing.T) {
	fsys := fstest.MapFS{
		"etc/xdg/kdeglobals": {Data: []byte("[General]\nfont=System Font,10,-1,5,400,0,0,0,0,0\nfixed=System Mono,10\nXftAntialias=true\n")},
		"home/u/.config/kdeglobals": {Data: []byte(`# comment
[KDE]
font=Not This,1
[General]
font[$e]=Noto Sans,11,-1,5,400,0,0,0,0,0,0,0,0,0,0,1
font[de]=Localized,9
XftHintStyle=hintslight
XftSubPixel=rgb
[General][Sub]
fixed=Not This Either,1
`)},
	}
	getenv := env(map[string]string{"XDG_CURRENT_DESKTOP": "KDE", "HOME": "/home/u"})
	d, err := ReadDesktop(context.Background(), &DesktopOptions{FS: fsys, Getenv: getenv})
	if err != nil {
		t.Fatal(err)
	}
	want := Desktop{Source: "kde", UI: DesktopFont{"Noto Sans", 11}, Monospace: DesktopFont{"System Mono", 10},
		Rendering: Rendering{Antialias: On, Hinting: On, HintStyle: HintSlight, Subpixel: SubpixelRGB}}
	if *d != want {
		t.Errorf("ReadDesktop = %+v\nwant %+v", *d, want)
	}
	// A kdeglobals over the size limit is not read.
	fsys["home/u/.config/kdeglobals"] = &fstest.MapFile{Data: make([]byte, maxKDEFile+1)}
	d, _ = ReadDesktop(context.Background(), &DesktopOptions{FS: fsys, Getenv: getenv})
	if d.UI.Family != "System Font" {
		t.Errorf("oversized file read: %+v", d)
	}
}

func TestGnomeSettings(t *testing.T) {
	var d Desktop
	for _, kv := range []struct {
		k string
		v any
	}{
		{"font-name", "Cantarell 11"}, {"monospace-font-name", "Source Code Pro 10"},
		{"document-font-name", "Noto Serif 12"}, {"font-antialiasing", "rgba"},
		{"font-hinting", "slight"}, {"font-rgba-order", "bgr"}, {"text-scaling-factor", 1.25},
		{"unknown-key", "x"}, {"font-name", 42}, // wrong type: cleared, not crashed
	} {
		gnomeSetting(kv.k, kv.v, &d)
	}
	want := Desktop{Monospace: DesktopFont{"Source Code Pro", 10}, Document: DesktopFont{"Noto Serif", 12},
		Rendering: Rendering{Antialias: On, Hinting: On, HintStyle: HintSlight, Subpixel: SubpixelBGR}, TextScale: 1.25}
	if d != want {
		t.Errorf("got %+v\nwant %+v", d, want)
	}
	d = Desktop{}
	gnomeSetting("font-antialiasing", "grayscale", &d)
	gnomeSetting("font-rgba-order", "rgb", &d)
	if d.Rendering.Subpixel != SubpixelNone || d.Rendering.Antialias != On {
		t.Errorf("grayscale: %v", d.Rendering)
	}
}

func TestReadPortal(t *testing.T) {
	vals := map[string]any{
		"org.gnome.desktop.interface/font-name":           "Adwaita Sans 11",
		"org.gnome.desktop.interface/monospace-font-name": "Adwaita Mono 11",
		"org.gnome.desktop.interface/font-hinting":        "full",
		"org.kde.kdeglobals.General/font":                 "Noto Sans,10,-1,5,400,0,0,0,0,0",
	}
	read := func(_ context.Context, ns, key string) (any, error) {
		if v, ok := vals[ns+"/"+key]; ok {
			return v, nil
		}
		return nil, errNotFound
	}
	var d Desktop
	found, err := readPortal(context.Background(), read, false, &d)
	if !found || err != nil || d.UI != (DesktopFont{"Adwaita Sans", 11}) || d.Monospace.Family != "Adwaita Mono" || d.Rendering.HintStyle != HintFull {
		t.Errorf("gnome: %v %v %+v", found, err, d)
	}
	d = Desktop{}
	found, err = readPortal(context.Background(), read, true, &d)
	if !found || err != nil || d.UI != (DesktopFont{"Noto Sans", 10}) || d.Monospace.Family != "" {
		t.Errorf("kde: %v %v %+v", found, err, d)
	}
	boom := errors.New("boom")
	found, err = readPortal(context.Background(), func(context.Context, string, string) (any, error) { return nil, boom }, false, &d)
	if found || !errors.Is(err, boom) {
		t.Errorf("error: %v %v", found, err)
	}
}
