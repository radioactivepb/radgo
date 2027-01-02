package window

import (
	"errors"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb/compose"
)

// TestComposing: the table is read beside the program, once, and a key that
// comes before it is there waits for it, so no sequence is lost.
func TestComposing(t *testing.T) {
	old := loadCompose
	defer func() { loadCompose = old }()
	start, loads := make(chan bool), 0
	loadCompose = func() (*compose.Table, error) {
		<-start
		loads++
		var tab compose.Table
		return &tab, tab.Parse(strings.NewReader(`<dead_acute> <e> : "é"`))
	}
	var c composing
	c.Reset()
	if res, _ := c.Feed('e'); res != compose.Ignored || c.Active() {
		t.Error("a key does something without a table")
	}
	c.load()
	c.load()
	if c.Reset(); c.Active() {
		t.Error("active before any key")
	}
	go func() { start <- true }()
	if res, _ := c.Feed(xkb.KeysymFromName("dead_acute")); res != compose.Composing || !c.Active() {
		t.Errorf("the accent gives %v", res)
	}
	if res, s := c.Feed('e'); res != compose.Composed || s != "é" {
		t.Errorf("the letter gives %v, %q", res, s)
	}
	if loads != 1 {
		t.Errorf("read %d times", loads)
	}

	loadCompose = func() (*compose.Table, error) { return nil, errors.New("none") }
	c = composing{}
	c.load()
	for range 2 {
		if res, _ := c.Feed('e'); res != compose.Ignored {
			t.Errorf("without a table a key gives %v", res)
		}
	}
}
