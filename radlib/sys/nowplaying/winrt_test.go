package nowplaying

import (
	"reflect"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

// TestSMTCHandlerIIDs checks the delegate IIDs the Windows backend
// computes against the ones the Windows SDK headers give.
func TestSMTCHandlerIIDs(t *testing.T) {
	for sig, want := range map[string]string{
		sigButtonHandler:   "{0557e996-7b23-5bae-aa81-ea0d671143a4}",
		sigPositionHandler: "{44e34f15-bdc0-50a7-ace4-39e91fb753f1}",
		sigShuffleHandler:  "{17ecea80-27e4-5dae-abb4-c858ad1c5307}",
		sigRepeatHandler:   "{a6214bde-02d5-55b3-ab0d-c6031be70da1}",
	} {
		if got := wincom.FormatGUID(wincom.ParameterizedIID(sig)); got != want {
			t.Errorf("%s: %s, want %s", sig, got, want)
		}
	}
}

func TestInt64Args(t *testing.T) {
	v := int64(-2) // 0xFFFFFFFF_FFFFFFFE
	if got := int64Args(v, 4); !reflect.DeepEqual(got, []uintptr{0xFFFFFFFE, 0xFFFFFFFF}) {
		t.Errorf("32-bit: %#x", got)
	}
	v = 0x1_0000_0002
	if got := int64Args(v, 4); !reflect.DeepEqual(got, []uintptr{2, 1}) {
		t.Errorf("32-bit: %#x", got)
	}
	// The 64-bit form is only used, and only fits, where uintptr does.
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := int64Args(v, 8); len(got) != 1 || uint64(got[0]) != uint64(v) {
			t.Errorf("64-bit: %#x", got)
		}
	}
}

func TestTicks(t *testing.T) {
	if got := ticks(3*time.Second + 250*time.Nanosecond); got != 30_000_002 {
		t.Errorf("ticks = %d", got)
	}
	if got := fromTicks(30_000_002); got != 3*time.Second+200*time.Nanosecond {
		t.Errorf("fromTicks = %v", got)
	}
	if fromTicks(1<<62) != time.Duration(1<<63-1) || fromTicks(-1<<62) != time.Duration(-1<<63) {
		t.Error("fromTicks does not saturate")
	}
}

func TestButtonCommand(t *testing.T) {
	want := map[int32]cmdKind{0: cmdPlay, 1: cmdPause, 2: cmdStop, 4: cmdSkipForward, 5: cmdSkipBackward, 6: cmdNext, 7: cmdPrevious}
	for b := int32(-1); b <= 10; b++ {
		k, ok := buttonCommand(b)
		w, wok := want[b]
		if ok != wok || k != w {
			t.Errorf("button %d: %v %v", b, k, ok)
		}
	}
}

func TestSMTCEnums(t *testing.T) {
	if toSMTCStatus(Stopped) != 2 || toSMTCStatus(Playing) != 3 || toSMTCStatus(Paused) != 4 {
		t.Error("status")
	}
	if toSMTCLoop(LoopNone) != 0 || toSMTCLoop(LoopTrack) != 1 || toSMTCLoop(LoopPlaylist) != 2 {
		t.Error("loop")
	}
	if fromSMTCLoop(2) != LoopPlaylist || fromSMTCLoop(7).valid() {
		t.Error("fromSMTCLoop")
	}
	if toSMTCType(Music) != 1 || toSMTCType(Video) != 2 {
		t.Error("type")
	}
}

func TestArtFilePath(t *testing.T) {
	for in, want := range map[string]string{
		"file:///C:/Music/cover.jpg":           `C:\Music\cover.jpg`,
		"file:///c:/a%20b/c.png":               `c:\a b\c.png`,
		"file://localhost/D:/x.png":            `D:\x.png`,
		"FILE:///C:/x.png":                     `C:\x.png`,
		"file://server/share/x.png":            "",
		"file:////server/share/x.png":          "",
		"file:///C://server/x.png":             "",
		"file:///C:x.png":                      "",
		"file:///x.png":                        "",
		"https://example.com/C:/x.png":         "",
		"file:///C:/a%00b.png":                 "",
		"file:///%5C%5Cserver%5Cshare%5Cx.png": "",
	} {
		if got := artFilePath(in); got != want {
			t.Errorf("artFilePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// Only the Session's own window gets the ID, and only a usable one.
func TestWindowAppID(t *testing.T) {
	for _, c := range []struct {
		o    Options
		want string
	}{
		{Options{DesktopEntry: "org.example.Player"}, "org.example.Player"},
		{Options{}, ""},
		{Options{DesktopEntry: "Example Player"}, ""},
		{Options{DesktopEntry: "org.example.Player", Window: 1}, ""},
	} {
		if got := windowAppID(&c.o); got != c.want {
			t.Errorf("windowAppID(%q, window %d) = %q, want %q", c.o.DesktopEntry, c.o.Window, got, c.want)
		}
	}
}
