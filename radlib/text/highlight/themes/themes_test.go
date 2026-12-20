package themes

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/highlight"
)

func TestAll(t *testing.T) {
	for _, info := range List() {
		th, err := Get(info.Name)
		if err != nil {
			t.Fatalf("%s: %v", info.Name, err)
		}
		if th.Dark != info.Dark {
			t.Errorf("%s: Dark = %v", info.Name, th.Dark)
		}
		def := th.Default()
		kw := th.Style([]string{"source.go", "keyword.control.go"})
		if kw.Foreground == def.Foreground {
			t.Errorf("%s: keywords look like plain text", info.Name)
		}
		if g, err := Get(info.Title); err != nil || g.Name != th.Name {
			t.Errorf("%s: by title: %v", info.Name, err)
		}
	}
	if _, err := Get("nope"); err != ErrUnknown {
		t.Errorf("unknown: %v", err)
	}
	if highlight.Hex(DarkPlus().Default().Background) != "#1e1e1e" {
		t.Errorf("dark+ background %s", highlight.Hex(DarkPlus().Default().Background))
	}
	if !ForMode(true).Dark || ForMode(false).Dark {
		t.Error("ForMode")
	}
}
