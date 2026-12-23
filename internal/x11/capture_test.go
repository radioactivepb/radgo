package x11

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

// reply writes a reply to seq with data as its second byte and body
// after the 8-byte header (padded to at least 24 bytes and to 4).
func writeReply(w io.Writer, seq uint16, data byte, body []byte) {
	n := max(len(body), 24)
	n += pad4(n)
	r := make([]byte, 8+n)
	r[0], r[1] = 1, data
	le.PutUint16(r[2:], seq)
	le.PutUint32(r[4:], uint32((n-24)/4))
	copy(r[8:], body)
	w.Write(r)
}

func writeError(w io.Writer, seq uint16, code, major uint8) {
	r := make([]byte, 32)
	r[1] = code
	le.PutUint16(r[2:], seq)
	r[10] = major
	w.Write(r)
}

func TestCaptureRequestsFake(t *testing.T) {
	c := fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		id := le.Uint32(req[4:])
		switch req[0] {
		case opGetGeometry:
			if id != 0x500 {
				writeError(w, seq, ErrCodeDrawable, opGetGeometry)
				return
			}
			b := make([]byte, 24)
			le.PutUint32(b[0:], 0x100)
			le.PutUint16(b[4:], 0xfff6) // x -10
			le.PutUint16(b[6:], 20)
			le.PutUint16(b[8:], 300)
			le.PutUint16(b[10:], 200)
			le.PutUint16(b[12:], 1)
			writeReply(w, seq, 24, b)
		case opGetWindowAttributes:
			if id != 0x500 {
				writeError(w, seq, ErrCodeWindow, opGetWindowAttributes)
				return
			}
			b := make([]byte, 36)
			le.PutUint32(b[0:], 0x21)
			le.PutUint16(b[4:], 1)
			b[18] = IsViewable
			b[19] = 1
			writeReply(w, seq, 2, b)
		case opGetImage:
			wd, ht := int(le.Uint16(req[12:])), int(le.Uint16(req[14:]))
			switch id {
			case 0x500:
				b := make([]byte, 24+wd*ht*4)
				le.PutUint32(b[0:], 0x21)
				for i := range wd * ht {
					le.PutUint32(b[24+4*i:], uint32(i))
				}
				writeReply(w, seq, 24, b)
			case 0x501: // one row short
				b := make([]byte, 24+wd*(ht-1)*4)
				writeReply(w, seq, 24, b)
			case 0x502: // a depth with no pixmap format
				writeReply(w, seq, 15, make([]byte, 24+wd*ht*4))
			default:
				writeError(w, seq, ErrCodeMatch, opGetImage)
			}
		}
	})
	g, err := c.GetGeometry(0x500)
	if err != nil || g != (Geometry{Root: 0x100, Depth: 24, X: -10, Y: 20, W: 300, H: 200, Border: 1}) {
		t.Fatalf("GetGeometry = %+v, %v", g, err)
	}
	var xe *Error
	if _, err := c.GetGeometry(0x999); !errors.As(err, &xe) || xe.Code != ErrCodeDrawable {
		t.Errorf("GetGeometry of nothing: %v", err)
	}
	a, err := c.GetWindowAttributes(0x500)
	if err != nil || a != (WindowAttributes{Visual: 0x21, Class: 1, MapState: IsViewable, OverrideRedirect: true}) {
		t.Fatalf("GetWindowAttributes = %+v, %v", a, err)
	}
	if _, err := c.GetWindowAttributes(0x999); !errors.As(err, &xe) || xe.Code != ErrCodeWindow {
		t.Errorf("GetWindowAttributes of nothing: %v", err)
	}
	img, err := c.GetImageZ(0x500, 0, 0, 3, 2)
	if err != nil || img.Depth != 24 || img.Visual != 0x21 || img.Stride != 12 || len(img.Data) != 24 {
		t.Fatalf("GetImageZ = %+v, %v", img, err)
	}
	if v := le.Uint32(img.Data[12+4:]); v != 4 {
		t.Errorf("pixel (1,1) = %d, want 4", v)
	}
	if _, err := c.GetImageZ(0x501, 0, 0, 3, 2); err == nil {
		t.Error("short reply accepted")
	}
	if _, err := c.GetImageZ(0x502, 0, 0, 3, 2); err == nil {
		t.Error("depth without a format accepted")
	}
	if _, err := c.GetImageZ(0x503, 0, 0, 3, 2); !errors.As(err, &xe) || xe.Code != ErrCodeMatch {
		t.Errorf("GetImageZ off the window: %v", err)
	}
}

func TestImageStride(t *testing.T) {
	c := &Conn{Setup: &Setup{Formats: []Format{{1, 1, 32}, {16, 16, 32}, {24, 24, 8}, {32, 32, 32}, {12, 0, 32}, {20, 1, 8}, {4, 12, 8}, {8, 8, 24}, {2, 4, 0}}}}
	for _, tc := range []struct {
		depth          uint8
		w, stride, bpp int
		ok             bool
	}{
		{1, 33, 8, 1, true},
		{16, 3, 8, 16, true},
		{24, 3, 9, 24, true},
		{32, 5, 20, 32, true},
		{12, 5, 0, 0, false},
		{8, 5, 0, 0, false},
		{20, 5, 0, 0, false}, // bpp below depth
		{4, 5, 0, 0, false},  // bpp 12
		{2, 5, 0, 0, false},  // pad 0
	} {
		s, b, ok := c.ImageStride(tc.depth, tc.w)
		if s != tc.stride || b != tc.bpp || ok != tc.ok {
			t.Errorf("ImageStride(%d, %d) = %d %d %v, want %d %d %v", tc.depth, tc.w, s, b, ok, tc.stride, tc.bpp, tc.ok)
		}
	}
}

// TestX11CaptureE2E draws into a window on a real X server (Xvfb, with
// RADUI_E2E=1 and DISPLAY set) and reads it back with the capture
// requests.
func TestX11CaptureE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := c.Screen()
	if s.RootDepth != 24 {
		t.Skipf("root depth %d", s.RootDepth)
	}
	win, err := c.NewID()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateWindow(win, s.Root, 30, 40, 16, 8, 0, 0, Values{{CWOverrideRedirect, 1}}); err != nil {
		t.Fatal(err)
	}
	defer c.DestroyWindow(win)
	if err := c.MapWindow(win); err != nil {
		t.Fatal(err)
	}
	gc, err := c.NewID()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateGC(gc, win); err != nil {
		t.Fatal(err)
	}
	defer c.FreeGC(gc)
	stride, _, ok := c.ImageStride(24, 16)
	if !ok {
		t.Skip("no depth-24 pixmap format")
	}
	px := make([]byte, stride*8)
	for i := 0; i+4 <= len(px); i += 4 {
		le.PutUint32(px[i:], 0x123456)
	}
	// Map, then draw until the window is viewable and holds the colour.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := c.PutImage(win, gc, 16, 8, 0, 0, 24, px); err != nil {
			t.Fatal(err)
		}
		if err := c.Sync(); err != nil {
			t.Fatal(err)
		}
		a, err := c.GetWindowAttributes(win)
		if err != nil {
			t.Fatal(err)
		}
		if a.MapState == IsViewable {
			img, err := c.GetImageZ(win, 0, 0, 16, 8)
			if err == nil && le.Uint32(img.Data[4*5+img.Stride*3:])&0xffffff == 0x123456 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("window never showed its pixels")
		}
		time.Sleep(20 * time.Millisecond)
	}
	g, err := c.GetGeometry(win)
	if err != nil || g.W != 16 || g.H != 8 || g.Depth != 24 {
		t.Fatalf("GetGeometry = %+v, %v", g, err)
	}
	x, y, err := c.TranslateCoordinates(win, s.Root, 0, 0)
	if err != nil || x != 30 || y != 40 {
		t.Fatalf("TranslateCoordinates = %d, %d, %v", x, y, err)
	}
	img, err := c.GetImageZ(s.Root, 30, 40, 16, 8)
	if err != nil {
		t.Fatal(err)
	}
	if v := le.Uint32(img.Data[img.Stride*7+4*15:]) & 0xffffff; v != 0x123456 {
		t.Errorf("root pixel = %#x", v)
	}
	var xe *Error
	if _, err := c.GetImageZ(win, 10, 0, 16, 8); !errors.As(err, &xe) || xe.Code != ErrCodeMatch {
		t.Errorf("GetImageZ off the window: %v", err)
	}
}
