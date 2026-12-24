package vt_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// slowly is how much longer than d a test may take: the race detector
// makes touching large buffers many times slower, and GitHub's Intel Macs
// read files more than 20 times slower than other machines.
func slowly(d time.Duration) time.Duration {
	if testutil.RaceEnabled || runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		return 10 * d
	}
	return d
}

// Output that asks for a lot of image work with few bytes. Write runs in
// the window's loop, so none of it may keep Write busy. Only exported API.
func TestImageStreamsDontStall(t *testing.T) {
	const px = "/////w=="
	rep := func(s string, bytes int) string { return strings.Repeat(s, bytes/len(s)+1) }
	big := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 1<<30); err != nil {
		t.Fatal(err)
	}
	name := base64.StdEncoding.EncodeToString([]byte(big))
	load := "\x1b_Ga=t,f=32,s=1,v=1,i=1,q=2;" + px + "\x1b\\"
	tall := rep("\x1b_Ga=p,i=1,c=1,r=1000,q=2\x1b\\", 128<<10)
	for _, c := range []struct{ name, in string }{
		{"47 byte placement", "\x1b_Ga=T,f=32,s=1,v=1,r=2000000000;" + px + "\x1b\\"},
		{"blank sixels", rep("\x1bPq\"1;1;4000;4000#1~\x1b\\", 128<<10)},
		{"painted sixels", rep("\x1bPq#1"+strings.Repeat("!4000~-", 660)+"\x1b\\", 128<<10)},
		{"sixel grown by columns", "\x1bPq\"1;1;3000;3000#1!3000~" + strings.Repeat("~", 1000) + "\x1b\\"},
		{"the same after a digit", "\x1bPq0\"1;1;3000;3000#1!3000~" + strings.Repeat("~", 1000) + "\x1b\\"},
		{"tall placements, alternate screen", "\x1b[?1049h" + load + tall},
		{"tall placements, scroll region", "\x1b[1;2r" + load + tall},
		{"a big file as pixels", rep("\x1b_Ga=t,t=f,i=1,q=2,f=24,s=4000,v=4000;"+name+"\x1b\\", 128<<10)},
		{"a big file as a PNG", rep("\x1b_Ga=t,t=f,i=1,q=2,f=100;"+name+"\x1b\\", 128<<10)},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScreen(func([]byte) {})
			s.SetCellPixels(10, 20)
			done := make(chan struct{})
			start := time.Now()
			go func() { s.Write([]byte(c.in)); close(done) }()
			select {
			case <-done:
				t.Logf("%d bytes: %v", len(c.in), time.Since(start))
			case <-time.After(slowly(10 * time.Second)):
				t.Errorf("%d bytes: still busy after %v", len(c.in), slowly(10*time.Second))
			}
		})
	}
}

// An image sent again under its id replaces the old one and where it was
// shown, as in kitty; the old pixels must not stay in memory.
func TestImageResendReplaces(t *testing.T) {
	s := newScreen(func([]byte) {})
	s.SetCellPixels(10, 20)
	for range 10 {
		s.Write([]byte("\x1b_Ga=T,f=32,s=1,v=1,i=1,C=1;/////w==\x1b\\"))
	}
	if n := len(s.Images(0)); n != 1 {
		t.Errorf("%d placements after sending id 1 ten times, want 1", n)
	}
}

// kitten icat passes a GIF in shared memory and writes next to nothing, so
// time must pay for frames too, not only output.
func TestFrameWorkPaidByTime(t *testing.T) {
	var reply []byte
	s := newScreen(func(b []byte) { reply = append(reply, b...) })
	s.SetCellPixels(10, 20)
	s.Write([]byte("\x1b_Ga=t,f=24,s=2000,v=2000,i=1,q=1;" + base64.StdEncoding.EncodeToString(make([]byte, 2000*2000*3)) + "\x1b\\"))
	edit := "\x1b_Ga=f,i=1,r=1,f=32,s=1,v=1;/////w==\x1b\\"
	for range 1000 {
		s.Write([]byte(edit))
	}
	if !strings.Contains(string(reply), "EBUSY") {
		t.Skip("never refused")
	}
	time.Sleep(2 * time.Second)
	reply = nil
	s.Write([]byte(edit))
	if !strings.Contains(string(reply), "OK") {
		t.Errorf("two seconds later: %q", reply)
	}
}

func newScreen(reply func([]byte)) *vt.Screen {
	return vt.NewScreen(80, 24, &vt.Options{OnReply: reply, Scrollback: 1000, FileMedia: true, MaxImageBytes: 320 << 20})
}

// The same, with as many images as a screen keeps.
func TestImageStreamsWithManyImages(t *testing.T) {
	image := func(i int, ctl string) string {
		return fmt.Sprintf("\x1b_Ga=T,f=32,s=1,v=1,q=2,i=%d,%s;/////w==\x1b\\", i, ctl)
	}
	for _, c := range []struct{ name, ctl, in string }{
		{"tiny sixels", "C=1", strings.Repeat("\x1bPq~\x1b\\", 20000)},
		{"clears", "U=1", strings.Repeat("\x1b[2J", 32000)},
		{"frames switched", "C=1,c=1,r=23", image(1, "C=1,c=1,r=23") + "\x1b_Ga=f,i=1,f=32,s=1,v=1,q=2;/////w==\x1b\\" +
			strings.Repeat("\x1b_Ga=p,i=1,C=1,c=1,r=23,q=2\x1b\\", 4096) +
			strings.Repeat("\x1b_Ga=a,i=1,c=2\x1b\\\x1b_Ga=a,i=1,c=1\x1b\\", 4000)},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScreen(func([]byte) {})
			s.SetCellPixels(10, 20)
			for i := range 4096 {
				s.Write([]byte(image(i+1, c.ctl)))
			}
			start := time.Now()
			s.Write([]byte(c.in))
			if d := time.Since(start); d > slowly(5*time.Second) {
				t.Errorf("%d bytes took %v", len(c.in), d)
			}
		})
	}
}

func TestImagesSortedByZ(t *testing.T) {
	s := newScreen(func([]byte) {})
	s.SetCellPixels(10, 20)
	s.Write([]byte("\x1b_Ga=t,f=32,s=1,v=1,i=1,q=2;/////w==\x1b\\"))
	for i := range 4096 {
		fmt.Fprintf(s, "\x1b_Ga=p,i=1,C=1,q=2,z=%d,p=%d\x1b\\", 5000-i/2, i+1)
	}
	start := time.Now()
	for range 100 {
		s.Images(0)
	}
	if d := time.Since(start); d > slowly(time.Second) {
		t.Errorf("100 calls took %v", d)
	}
	v := s.Images(0)
	for i := 1; i < len(v); i++ {
		if a, b := v[i-1], v[i]; a.Z > b.Z || a.Z == b.Z && a.ID > b.ID {
			t.Fatalf("placement %d (z %d) comes before %d (z %d)", a.ID, a.Z, b.ID, b.Z)
		}
	}
}
