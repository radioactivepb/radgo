package win32

import (
	"strings"
	"testing"
	"unsafe"
)

// Sizes from the Windows SDK headers (sizeof on x86 and x64). Run the
// tests with GOARCH=386 as well to check the 32-bit layout.
func TestStructSizes(t *testing.T) {
	is64 := unsafe.Sizeof(uintptr(0)) == 8
	pick := func(s32, s64 uintptr) uintptr {
		if is64 {
			return s64
		}
		return s32
	}
	cases := []struct {
		name      string
		got, want uintptr
	}{
		{"POINT", unsafe.Sizeof(Point{}), 8},
		{"RECT", unsafe.Sizeof(Rect{}), 16},
		{"MSG", unsafe.Sizeof(Msg{}), pick(28, 48)},
		{"WNDCLASSEXW", unsafe.Sizeof(WndClassEx{}), pick(48, 80)},
		{"BITMAPINFOHEADER", unsafe.Sizeof(BitmapInfoHeader{}), 40},
		{"BITMAPINFO", unsafe.Sizeof(BitmapInfo{}), 44},
		{"MINMAXINFO", unsafe.Sizeof(MinMaxInfo{}), 40},
		{"TRACKMOUSEEVENT", unsafe.Sizeof(TrackMouseEvent{}), pick(16, 24)},
		{"WINDOWPLACEMENT", unsafe.Sizeof(WindowPlacement{}), 44},
		{"FLASHWINFO", unsafe.Sizeof(FlashWInfo{}), pick(20, 32)},
		{"MONITORINFO", unsafe.Sizeof(MonitorInfo{}), 40},
		{"PAINTSTRUCT", unsafe.Sizeof(PaintStruct{}), pick(64, 72)},
		{"BLENDFUNCTION", unsafe.Sizeof(BlendFunction{}), 4},
		{"COMPOSITIONFORM", unsafe.Sizeof(CompositionForm{}), 28},
		{"CANDIDATEFORM", unsafe.Sizeof(CandidateForm{}), 32},
		{"OPENFILENAMEW", unsafe.Sizeof(OpenFileName{}), pick(88, 152)},
		{"BROWSEINFOW", unsafe.Sizeof(BrowseInfo{}), pick(32, 64)},
		{"GUID", unsafe.Sizeof(GUID{}), 16},
		{"SHELLEXECUTEINFOW", unsafe.Sizeof(ShellExecuteInfo{}), pick(60, 112)},
		{"NOTIFYICONDATAW", unsafe.Sizeof(NotifyIconData{}), pick(956, 976)},
		{"ICONINFO", unsafe.Sizeof(IconInfo{}), pick(20, 32)},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: size %d, want %d", c.name, c.got, c.want)
		}
	}
	if o := unsafe.Offsetof(Msg{}.Pt); o != pick(20, 36) {
		t.Errorf("MSG.pt at %d", o)
	}
	if o := unsafe.Offsetof(NotifyIconData{}.Tip); o != pick(24, 40) {
		t.Errorf("NOTIFYICONDATAW.szTip at %d", o)
	}
	if o := unsafe.Offsetof(NotifyIconData{}.TimeoutOrVersion); o != pick(800, 816) {
		t.Errorf("NOTIFYICONDATAW.uVersion at %d", o)
	}
	if o := unsafe.Offsetof(NotifyIconData{}.BalloonIcon); o != pick(952, 968) {
		t.Errorf("NOTIFYICONDATAW.hBalloonIcon at %d", o)
	}
	if o := unsafe.Offsetof(OpenFileName{}.FlagsEx); o != pick(84, 148) {
		t.Errorf("OPENFILENAMEW.FlagsEx at %d", o)
	}
}

func TestLParamHelpers(t *testing.T) {
	lp := uintptr(0xFFFE_0005) // x = 5, y = -2
	if XLParam(lp) != 5 || YLParam(lp) != -2 {
		t.Fatal(XLParam(lp), YLParam(lp))
	}
	if WheelDelta(uintptr(0xFF88)<<16) != -120 {
		t.Fatal(WheelDelta(uintptr(0xFF88) << 16))
	}
	if LOWORD(0x12345678) != 0x5678 || HIWORD(0x12345678) != 0x1234 {
		t.Fatal("words")
	}
	m := MinMaxInfo{MinTrackSize: Point{3, 4}}
	if p := FromLParam[MinMaxInfo](uintptr(unsafe.Pointer(&m))); p.MinTrackSize.Y != 4 {
		t.Fatal("FromLParam")
	}
	if HRESULT(-2147024809).Error() != "win32: HRESULT 0x80070057" {
		t.Fatal(HRESULT(-2147024809).Error())
	}
}

func TestUTF16z(t *testing.T) {
	u, err := utf16z("aé\U0001F600")
	if err != nil || len(u) != 5 || u[0] != 'a' || u[1] != 0xE9 || u[2] != 0xD83D || u[3] != 0xDE00 || u[4] != 0 {
		t.Fatalf("%x %v", u, err)
	}
	if _, err := utf16z("evil.exe\x00.txt"); err != errNUL {
		t.Fatalf("NUL accepted: %v", err)
	}
}

func TestPutUTF16(t *testing.T) {
	var d [5]uint16
	for i := range d {
		d[i] = 0xAAAA
	}
	if !PutUTF16(d[:], "ab") || d != [5]uint16{'a', 'b', 0, 0, 0} {
		t.Fatalf("%x", d)
	}
	// Four units of room: "abc" and then a pair that does not fit whole.
	if PutUTF16(d[:], "abc\U0001F600") || d != [5]uint16{'a', 'b', 'c', 0, 0} {
		t.Fatalf("pair split: %x", d)
	}
	if !PutUTF16(d[:], "a\U0001F600") || d != [5]uint16{'a', 0xD83D, 0xDE00, 0, 0} {
		t.Fatalf("pair: %x", d)
	}
	if PutUTF16(d[:], "ab\x00cd") || d != [5]uint16{'a', 'b', 0, 0, 0} {
		t.Fatalf("NUL: %x", d)
	}
	if !PutUTF16(d[:], "abcd") || PutUTF16(d[:], "abcde") || d[4] != 0 {
		t.Fatalf("full: %x", d)
	}
	var n NotifyIconData
	n.SetTip(strings.Repeat("x", 200))
	if n.Tip[126] != 'x' || n.Tip[127] != 0 {
		t.Fatal("SetTip")
	}
}
