package vt

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"
)

// startAnimation makes image i of the given frames, 40 ms each, and starts
// it.
func startAnimation(s *Screen, show string, i, frames int) {
	px := func(n int) string { return base64.StdEncoding.EncodeToString([]byte{byte(n), 0, 0, 255}) }
	fmt.Fprintf(s, "\x1b_Ga=T,f=32,s=1,v=1,q=2,i=%d,%s;%s\x1b\\", i, show, px(0))
	for n := 1; n < frames; n++ {
		fmt.Fprintf(s, "\x1b_Ga=f,f=32,s=1,v=1,q=2,z=40,i=%d;%s\x1b\\", i, px(n))
	}
	fmt.Fprintf(s, "\x1b_Ga=a,i=%d,r=1,z=40,q=2\x1b\\\x1b_Ga=a,i=%d,s=3,v=1,q=2\x1b\\", i, i)
}

// A front end that looks at an animation less often than all of its frames
// take does not find it at the same frame every time.
func TestAnimationLookedAtRarely(t *testing.T) {
	for _, tc := range []struct{ frames, skipped int }{{2, 0}, {3, 1}, {3, 0}, {5, 0}} {
		for _, every := range []time.Duration{16, 50, 80, 100, 120, 150, 200, 500, 5000} {
			s, _ := newGfxScreen(10, 5)
			startAnimation(s, "C=1", 1, tc.frames)
			for n := range tc.skipped {
				fmt.Fprintf(s, "\x1b_Ga=a,i=1,r=%d,z=-1,q=2\x1b\\", n+2)
			}
			seen := map[uint8]bool{}
			now := time.Now()
			for range 100 {
				s.Animate(now)
				seen[s.Images(0)[0].Image.Pix.Pix[0]] = true
				now = now.Add(every * time.Millisecond)
			}
			if len(seen) < 2 {
				t.Errorf("%d frames, %d of them skipped, looked at every %d ms: only one is shown", tc.frames, tc.skipped, every)
			}
		}
	}
}

// An animation shown through placeholders asks for a timer only while one of
// its cells is on the screen.
func TestAnimationWithoutPlaceholder(t *testing.T) {
	s, _ := newGfxScreen(10, 3)
	startAnimation(s, "U=1,c=2,r=1", 7, 2)
	due := func() bool {
		next, _ := s.Animate(time.Now())
		return !next.IsZero()
	}
	if due() {
		t.Error("a timer without a placeholder")
	}
	s.Write([]byte("\x1b[38;5;7m" + ph(0, 0, -1) + "\x1b[m"))
	if !due() {
		t.Error("no timer with a placeholder on the screen")
	}
	if _, changed := s.Animate(time.Now().Add(time.Second)); !changed || !s.Dirty(0) {
		t.Error("the animation stands still")
	}
	s.Write([]byte("\x1b[?1049h"))
	if due() {
		t.Error("a timer while the other screen is shown")
	}
	s.Write([]byte("\x1b[?1049l"))
	if !due() {
		t.Error("no timer back on the screen")
	}
	s.Write([]byte("\r\n\n\n\n"))
	if due() {
		t.Error("a timer with the placeholder scrolled off")
	}
}

func order(s *Screen) string {
	var out []string
	for _, v := range s.Images(0) {
		id := fmt.Sprint(v.Image.ID)
		if v.Image.own {
			id = "own"
		}
		if v.ID != 0 {
			id += fmt.Sprint("/", v.ID)
		}
		out = append(out, id)
	}
	return strings.Join(out, " ")
}

// Of images with the same z the one sent first is at the bottom, whichever
// was placed last, as kitty draws them.
func TestImageOrder(t *testing.T) {
	s, _ := newGfxScreen(10, 5)
	send := func(id int) string { return fmt.Sprintf("\x1b_Ga=t,q=2,f=24,s=1,v=1,i=%d;AAAA\x1b\\", id) }
	put := func(keys string) string { return "\x1b[H\x1b_Ga=p,q=2,C=1," + keys + "\x1b\\" }
	for _, step := range []struct{ out, want string }{
		{send(5) + send(3) + put("i=3") + put("i=5"), "5 3"},
		{"\x1bPq~\x1b\\", "5 3 own"},
		{put("i=5,p=2"), "5 5/2 3 own"},
		{put("i=5,p=1"), "5 5/2 5/1 3 own"},
		{put("i=5,p=2"), "5 5/2 5/1 3 own"}, // placed again: where it was
		{send(5) + put("i=5"), "5 3 own"},   // sent again: likewise
		{put("i=5,z=1,p=9"), "5 3 own 5/9"}, // z comes first
		{put("i=3,z=-1,p=9"), "3/9 5 3 own 5/9"},
		{"\x1b_Ga=d,d=I,i=5\x1b\\" + send(5) + put("i=5"), "3/9 3 own 5"}, // a new image
	} {
		s.Write([]byte(step.out))
		if got := order(s); got != step.want {
			t.Errorf("after %q: %s, want %s", step.out, got, step.want)
		}
	}
}

// A clear lets go of the images nothing shows any more, as in kitty, also of
// those with an id (#605).
func TestClearFreesImages(t *testing.T) {
	img := "\x1b_Ga=T,q=2,f=24,s=1,v=1,C=1,i=7;AAAA\x1b\\"
	lines := strings.Repeat("\r\n", 30)
	for _, tc := range []struct {
		name, out string
		want      int // images kept
	}{
		{"shown", img, 1},
		{"ED 2", img + "\x1b[H\x1b[2J", 0},
		{"ED 2, only sent", strings.Replace(img, "a=T", "a=t", 1) + "\x1b[2J", 0},
		{"ED 2, also in the history", img + lines + "\x1b_Ga=p,q=2,i=7\x1b\\\x1b[2J", 1},
		{"ED 2, in the history", img + lines + "\x1b[2J", 1},
		{"ED 3, in the history", img + lines + "\x1b[3J", 0},
		{"ED 3, on the screen", img + "\x1b[3J", 1},
		{"ED 2 and 3", img + lines + img + "\x1b[2J\x1b[3J", 0},
		{"ED 0", img + "\x1b[H\x1b[J", 1},
		{"with placeholders", strings.Replace(img, "a=T", "a=T,U=1", 1) + "\x1b[2J\x1b[3J", 1},
		{"of the other screen", img + "\x1b[?1049h\x1b[2J\x1b[3J\x1b[?1049l", 1},
		{"only sent, to the other screen", strings.Replace(img, "a=T", "a=t", 1) + "\x1b[?1049h\x1b[2J", 1},
		{"the other screen ends", "\x1b[?1049h" + img + "\x1b[?1049l", 0},
		{"the other screen is kept", "\x1b[?47h" + img + "\x1b[?47l\x1b[2J", 1},
	} {
		s := NewScreen(20, 10, &Options{Scrollback: 100})
		s.Write([]byte(tc.out))
		checkImageCounts(t, s)
		if got := len(s.gfx.images); got != tc.want {
			t.Errorf("%s: %d images are kept, want %d", tc.name, got, tc.want)
		}
		if n := len(s.cleared.images); tc.want == 0 && n != 0 {
			t.Errorf("%s: %d placements are still held", tc.name, n)
		}
	}
}

// With Options.NoPictures programs are told that there are none, and what
// they send all the same leaves nothing.
func TestNoPictures(t *testing.T) {
	png := pngB64(t, 25, 30, color.RGBA{255, 0, 0, 255})
	for _, tc := range []struct{ name, out, reply, without string }{
		{"DA1", "\x1b[c", "\x1b[?62;4;21;22;28c", "\x1b[?62;21;22;28c"},
		{"XTSMGRAPHICS registers", "\x1b[?1;1S", "\x1b[?1;0;256S", "\x1b[?1;3;0S"},
		{"XTSMGRAPHICS size", "\x1b[?2;4;0S", "\x1b[?2;0;200;200S", "\x1b[?2;3;0S"},
		{"kitty query", "\x1b_Ga=q,i=31,s=1,v=1,f=24;AAAA\x1b\\", "\x1b_Gi=31;OK\x1b\\", ""},
		{"kitty", "\x1b_Ga=T,i=1,f=100;" + png + "\x1b\\", "\x1b_Gi=1;OK\x1b\\", ""},
		{"kitty in chunks", "\x1b_Ga=T,i=1,f=100,m=1;" + png[:8] + "\x1b\\\x1b_Gm=0;" + png[8:] + "\x1b\\", "\x1b_Gi=1;OK\x1b\\", ""},
		{"kitty, too long", "\x1b_Ga=T,i=1,f=100;" + strings.Repeat("A", maxStr+maxKittyCtrl) + "\x1b\\", "\x1b_Gi=1;EFBIG:image too large\x1b\\", ""},
		{"kitty, no such image", "\x1b_Ga=p,i=9\x1b\\", "\x1b_Gi=9;ENOENT:no such image\x1b\\", ""},
		{"sixel", "\x1bPq#1!40~-\x1b\\", "", ""},
		{"iTerm2", "\x1b]1337;File=inline=1:" + png + "\a", "", ""},
		{"iTerm2 in parts", "\x1b]1337;MultipartFile=inline=1\a\x1b]1337;FilePart=" + png + "\a\x1b]1337;FileEnd\a", "", ""},
	} {
		for _, no := range []bool{false, true} {
			var got strings.Builder
			ignored := 0
			s := NewScreen(20, 10, &Options{NoPictures: no, OnReply: func(b []byte) { got.Write(b) }})
			s.SetCellPixels(10, 20)
			s.SetTracer(func(tr Trace) {
				if !tr.Handled {
					ignored++
				}
			})
			s.Write([]byte(tc.out))
			want := tc.reply
			if no {
				want = tc.without
			}
			if got.String() != want {
				t.Errorf("%s, NoPictures %v: reply %q, want %q", tc.name, no, got.String(), want)
			}
			if !no {
				continue
			}
			if tc.without == "" && ignored == 0 {
				t.Errorf("%s: a tracer is told that it is handled", tc.name)
			}
			x, y := s.Cursor()
			if g := &s.gfx; len(g.images)+len(g.placements)+len(g.virtual)+cap(g.pendingBuf) != 0 || g.file != nil || x+y != 0 {
				t.Errorf("%s: %d images, %d placements and %d bytes are kept, the cursor is at %d, %d", tc.name, len(g.images), len(g.placements), cap(g.pendingBuf), x, y)
			}
		}
	}
}
