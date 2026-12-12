//go:build linux

package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/internal/wltest"
)

// TestIMEE2E drives text-input-v3 through a fake input method on a
// wlroots compositor (see TestClipboardE2E for the setup).
func TestIMEE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY to a sway headless session")
	}
	im, err := wltest.NewInputMethod()
	if err != nil {
		t.Skip(err)
	}
	defer im.Close()
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "ime"})
	if err != nil {
		t.Fatal(err)
	}
	w.Framebuffer().Clear(gfxWhite)
	w.Present()
	drain := func(d time.Duration) []IMEEvent {
		var got []IMEEvent
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			for ev := range a.PollTimeout(20 * time.Millisecond) {
				if e, ok := ev.(IMEEvent); ok {
					got = append(got, e)
				}
			}
		}
		return got
	}
	drain(300 * time.Millisecond)

	w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 10, CaretH: 16, Surrounding: "héllo", Cursor: 6, Anchor: 6})
	drain(30 * time.Millisecond)
	st, ok := im.WaitActive(2*time.Second, true)
	if !ok {
		t.Fatal("input method never activated")
	}
	if st.Surrounding != "héllo" || st.Cursor != 6 || st.Anchor != 6 {
		t.Errorf("surrounding %q %d %d", st.Surrounding, st.Cursor, st.Anchor)
	}

	im.Preedit("かな", 3, 3)
	im.Commit()
	got := drain(200 * time.Millisecond)
	if len(got) != 1 || got[0].Preedit != "かな" || got[0].CursorBegin != 3 || got[0].Commit != "" {
		t.Fatalf("preedit events %+v", got)
	}

	im.DeleteSurrounding(1, 0)
	im.CommitString("仮名")
	im.Commit()
	got = drain(200 * time.Millisecond)
	if len(got) != 1 || got[0].Commit != "仮名" || got[0].DeleteBefore != 1 || got[0].Preedit != "" {
		t.Fatalf("commit events %+v", got)
	}

	// Password fields are marked sensitive.
	w.EnableTextInput(TextInputSpec{CaretH: 16, Password: true})
	drain(30 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	if st := im.State(); st.ContentPurpose != 8 || st.Surrounding != "" {
		t.Errorf("password state %+v", st)
	}

	w.DisableTextInput()
	drain(30 * time.Millisecond)
	if _, ok := im.WaitActive(2*time.Second, false); !ok {
		t.Error("input method still active after disable")
	}
}
