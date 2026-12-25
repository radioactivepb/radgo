package emojipicker

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A picker that is not shown lets go of the fonts of the theme it was
// last drawn with (widget's #352), and still searches what the new
// theme's fonts can draw.
func TestHiddenLetsGoOfFonts352(t *testing.T) {
	var alive atomic.Int32
	theme := func(s widget.Scheme) *widget.Theme {
		font := func(path string) *text.Font {
			b, err := os.ReadFile("../../internal/" + path)
			if err != nil {
				t.Fatal(err)
			}
			f, err := text.Parse(b)
			if err != nil {
				t.Fatal(err)
			}
			alive.Add(1)
			runtime.AddCleanup(f, func(int) { alive.Add(-1) }, 0)
			return f
		}
		// A few colour emoji, so that the picker has something to find.
		regular := []*text.Font{font("testfont/testdata/inter-regular.otf"), font("termscene/testdata/NotoColorEmojiCOLR.subset.ttf")}
		return widget.NewThemeFonts(s, regular,
			[]*text.Font{font("testfont/testdata/inter-bold.otf")},
			[]*text.Font{font("testfont/testdata/dejavu-sans-mono.ttf")})
	}
	p := New(nil)
	tabs := widget.NewTabs().AddTab("Emoji", p).AddTab("Empty", widget.NewSpacer())
	h := widgettest.New(t, tabs, &widgettest.Options{Width: 800, Height: 700})
	h.Root().SetTheme(theme(widget.Light))
	h.Frame()
	p.SetQuery("face")
	found := len(p.items)
	if found == 0 {
		t.Fatal("the test fonts draw no emoji named face")
	}
	p.SetQuery("")
	h.Frame()
	tabs.Select(1)
	h.Frame()
	h.Root().SetTheme(theme(widget.Dark))
	h.Frame()

	for end := time.Now().Add(5 * time.Second); alive.Load() > 4 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		runtime.GC()
	}
	if n := alive.Load(); n > 4 {
		t.Errorf("%d fonts are still in memory, want the 4 of the theme shown", n)
	}
	p.SetQuery("face")
	if n := len(p.items); n != found {
		t.Errorf("a search while not shown found %d emoji, want %d", n, found)
	}
	runtime.KeepAlive(p)
}
