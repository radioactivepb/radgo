package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// A large image budget is for commands that ask for a large image: another
// one, finished or not, gets no more memory than with the default (#265).
func TestUnfinishedImageCommandMemory(t *testing.T) {
	mb := bytes.Repeat([]byte("A"), 1<<20)
	for _, tc := range []struct {
		name, start string
		chunk       string // before each MiB after the first
		max         int    // MiB
	}{
		{"one pixel", "\x1b_Ga=t,f=32,s=1,v=1;", "", 86},
		{"png", "\x1b_Ga=t,f=100,s=8000,v=8000;", "", 86},
		{"no control data", "\x1b_G", "", 86},
		{"empty control data", "\x1b_;", "", 86},
		{"another command", "\x1b_Xf=32,s=8000,v=8000;", "", 86},
		{"sixel", "\x1bPq", "", 86},
		{"larger than the budget", "\x1b_Ga=t,f=32,s=9999,v=9999;", "", 86},
		{"placement", "\x1b_Ga=p,f=32,s=8000,v=8000;", "", 86},
		{"file", "\x1b_Ga=t,t=f,f=32,s=8000,v=8000;", "", 86},
		{"chunks", "\x1b_Ga=t,f=32,s=1,v=1,m=1;", "\x1b\\\x1b_Gm=1;", 88},
		{"5000 x 5000", "\x1b_Ga=t,f=32,s=5000,v=5000;", "", 128},
	} {
		s := NewScreen(80, 24, &Options{MaxImageBytes: 320 << 20})
		feed(s, tc.start)
		peak := 0
		for range 150 {
			s.Write(mb)
			peak = max(peak, len(s.parser.str)+len(s.gfx.pendingBuf))
			feed(s, tc.chunk)
		}
		if peak > tc.max<<20 {
			t.Errorf("%s: held %d MiB, want at most %d", tc.name, peak>>20, tc.max)
		}
		if n := cap(s.parser.str); n > keepStr {
			t.Errorf("%s: %d MiB kept of a string that is dropped", tc.name, n>>20)
		}
		// The next command is not affected.
		var reply []byte
		s.reply = func(b []byte) { reply = append(reply, b...) }
		feed(s, "\x1b\\\x1b_Gm=0;\x1b\\\x1b_Ga=q,i=9,f=32,s=1,v=1;/////w==\x1b\\")
		if !strings.Contains(string(reply), "i=9;OK") {
			t.Errorf("%s: then a pixel: reply %q", tc.name, reply)
		}
	}
}

// A command that is too long is answered, and ends an image sent in chunks.
func TestTooLongImageCommandAnswered(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("3 GB under -race and one goroutine: runs without it")
	}
	big := strings.Repeat("A", 90<<20)
	const pixel = "\x1b_Ga=q,i=9,f=32,s=1,v=1;/////w==\x1b\\"
	for _, tc := range []struct{ name, in, want string }{
		{"one command", "\x1b_Ga=T,i=5,f=100;" + big + "\x1b\\", "\x1b_Gi=5;EFBIG:image too large\x1b\\"},
		{"quiet", "\x1b_Ga=T,i=5,f=100,q=2;" + big + "\x1b\\", ""},
		{"no id", "\x1b_Ga=T,f=100;" + big + "\x1b\\", ""},
		{"last chunk", "\x1b_Ga=T,i=5,f=100,m=1;AAAA\x1b\\\x1b_Gm=0;" + big + "\x1b\\", "\x1b_Gi=5;EFBIG:image too large\x1b\\"},
		{"another APC", "\x1b_X" + big + "\x1b\\", ""},
		{"control data", "\x1b_Gi=5," + big + "\x1b\\", ""},
	} {
		var reply []byte
		s := NewScreen(80, 24, &Options{MaxImageBytes: 320 << 20, OnReply: func(b []byte) { reply = append(reply, b...) }})
		feed(s, tc.in+pixel)
		if got, want := string(reply), tc.want+"\x1b_Gi=9;OK\x1b\\"; got != want {
			t.Errorf("%s: reply %q, want %q", tc.name, got, want)
		}
	}
}

// Control data costs no more than its size to look at.
func TestLongKittyControlData(t *testing.T) {
	for _, end := range []string{"", ";AAAA"} {
		s := NewScreen(80, 24, nil)
		in := []byte("\x1b_Ga=q,i=1" + strings.Repeat(",", 10<<20) + end + "\x1b\\")
		if n := allocDuring(func() { s.Write(in) }); n > 20<<20 {
			t.Errorf("%d MiB allocated for 10 MiB of control data", n>>20)
		}
	}
}

// zlib data is inflated no further than the image it is for can need.
func TestSmallImageInflatesLittle(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	for range 200 {
		zw.Write(make([]byte, 1<<20))
	}
	zw.Close()
	for _, format := range []int{32, 100} {
		c := &kittyCmd{format: format, w: 1, h: 1, compress: 'z'}
		if _, err := decodeImage(c, z.Bytes(), 320<<20); err != errImageTooLarge {
			t.Errorf("f=%d: err = %v, want EFBIG", format, err)
		}
		if c.work > maxPayload+1 {
			t.Errorf("f=%d: inflated %d MiB", format, c.work>>20)
		}
	}
}

// Pixels over 64 MiB still come through when the budget has room for them:
// plain, compressed, in one command and in chunks.
func TestLargeRawImageInCommand(t *testing.T) {
	if testing.Short() || testutil.RaceEnabled {
		t.Skip("large: 3 GB under -race, and one goroutine")
	}
	const w, h = 4500, 4000 // 72 MB
	pix := make([]byte, w*h*4)
	x := uint32(1)
	for i := range pix { // zlib can't make these smaller
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		pix[i] = byte(x)
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.NoCompression)
	zw.Write(pix)
	zw.Close()
	for _, tc := range []struct {
		ctrl  string
		data  []byte
		chunk int
	}{
		{"", pix, 0},
		{",o=z", z.Bytes(), 0},
		{"", pix, 4096},
		{",o=z", z.Bytes(), 90 << 20},
	} {
		var reply []byte
		s := NewScreen(80, 24, &Options{MaxImageBytes: 320 << 20, OnReply: func(b []byte) { reply = append(reply, b...) }})
		b64 := base64.StdEncoding.EncodeToString(tc.data)
		ctrl := fmt.Sprintf("a=t,i=1,f=32,s=%d,v=%d%s", w, h, tc.ctrl)
		for tc.chunk > 0 && len(b64) > tc.chunk {
			feed(s, "\x1b_G"+ctrl+",m=1;"+b64[:tc.chunk]+"\x1b\\")
			ctrl, b64 = "q=0", b64[tc.chunk:]
		}
		feed(s, "\x1b_G"+ctrl+";"+b64+"\x1b\\")
		if !strings.Contains(string(reply), "i=1;OK") {
			t.Errorf("%s in chunks of %d: reply %q", tc.ctrl, tc.chunk, reply)
		}
	}
}
