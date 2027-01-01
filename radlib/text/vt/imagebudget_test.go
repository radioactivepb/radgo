package vt

import (
	"encoding/base64"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// checkImageCounts fails if what the screen counts of its images and
// placements disagrees with them.
func checkImageCounts(t *testing.T, s *Screen) {
	t.Helper()
	g := &s.gfx
	placed, virtual := map[*Image]int{}, map[*Image]int{}
	for _, p := range g.placements {
		placed[p.Image]++
	}
	for _, p := range g.relative {
		placed[p.Image]++
	}
	for _, p := range g.virtual {
		virtual[p.Image]++
	}
	n := 0
	var before *Image
	for im := g.oldest; im != nil; before, im = im, im.newer {
		n++
		if im.older != before || g.images[im.ID] != im {
			t.Fatalf("image %d: wrong place in the list", im.ID)
		}
		if im.own && placed[im]+virtual[im] == 0 {
			t.Fatalf("image %d is kept, but nothing can show it", im.ID)
		}
	}
	if n != len(g.images) || g.newest != before {
		t.Fatalf("%d images in the list, %d by id", n, len(g.images))
	}
	for _, m := range []map[*Image]int{placed, virtual} {
		for im := range m {
			if im.placed != placed[im] || im.virtual != virtual[im] || g.images[im.ID] != im {
				t.Fatalf("image %d: counts %d and %d, has %d and %d placements",
					im.ID, im.placed, im.virtual, placed[im], virtual[im])
			}
		}
	}
}

// workScreen is a screen on which time passes only when told to.
func workScreen(o Options) (s *Screen, reply *strings.Builder, pass func(time.Duration)) {
	reply = &strings.Builder{}
	o.OnReply = func(b []byte) { reply.Write(b) }
	s = NewScreen(80, 24, &o)
	s.SetCellPixels(10, 20)
	now := time.Unix(1000, 0)
	s.gfx.work.now = func() time.Time { return now }
	return s, reply, func(d time.Duration) { now = now.Add(d) }
}

func TestImageWorkPaid(t *testing.T) {
	s, _, pass := workScreen(Options{})
	limit := s.workLimit()
	if limit != 256<<20 {
		t.Fatalf("limit %d", limit)
	}
	pass(time.Hour) // time before the work pays for nothing
	if !s.chargeWork(limit) || s.chargeWork(1) || s.workLeft() {
		t.Fatal("want room for the limit and no more")
	}
	s.payWorkTime()
	if s.gfx.work.debt != limit {
		t.Fatalf("no time passed, but %d is owed", s.gfx.work.debt)
	}
	pass(time.Second / 2)
	s.Write(make([]byte, 1024))
	if want := limit - workPerSec/2 - 1024*workPerByte; s.gfx.work.debt != want {
		t.Errorf("owed %d, want %d", s.gfx.work.debt, want)
	}
	pass(-time.Minute) // a clock set back
	s.payWorkTime()
	pass(1000 * time.Hour)
	s.payWorkTime()
	if s.gfx.work.debt != 0 {
		t.Errorf("still owed %d", s.gfx.work.debt)
	}
	// Work counted when it is done may go over the limit once.
	s.addWork(limit - 1)
	if !s.workLeft() {
		t.Error("nothing left one below the limit")
	}
	s.addWork(limit)
	if s.workLeft() {
		t.Error("work left over the limit")
	}
}

// An image read from a file costs its reading and decoding each time. Data
// in a file or shared memory object that is gone after it cost the program
// as much as writing it, so an animation passed that way is not stopped.
func TestImageWorkOfFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("images are not read from files on Windows")
	}
	dir := t.TempDir()
	old := shmDir
	shmDir = dir
	defer func() { shmDir = old }()
	// Only the work counts here, not how long a busy machine takes to read.
	oldFree := freeWait
	freeWait = time.Hour
	defer func() { freeWait = oldFree }()
	data := make([]byte, 1000*1000*4)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	name := filepath.Join(dir, "frame")
	send := func(s *Screen, reply *strings.Builder, medium, name string) bool {
		if _, err := os.Stat(filepath.Join(dir, "frame")); err != nil {
			if err := os.WriteFile(filepath.Join(dir, "frame"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		reply.Reset()
		fmt.Fprintf(s, "\x1b_Ga=t,i=1,f=32,s=1000,v=1000,t=%s;%s\x1b\\", medium, b64(name))
		if r := reply.String(); !strings.Contains(r, "OK") && !strings.Contains(r, "EBUSY") {
			t.Fatalf("t=%s: %q", medium, r)
		}
		return strings.Contains(reply.String(), "OK")
	}
	s, reply, pass := workScreen(Options{FileMedia: true})
	for i := range 100 {
		if !send(s, reply, "s", "frame") {
			t.Fatalf("shared memory refused at image %d", i)
		}
	}
	n := 0
	for n < 1000 && send(s, reply, "f", name) {
		n++
	}
	if n < 20 || n > 60 {
		t.Errorf("a file was read %d times, want about 34", n)
	}
	// Pixels in the command itself pay for themselves.
	reply.Reset()
	s.Write([]byte("\x1b_Ga=q,i=9,f=32,s=1,v=1;/////w==\x1b\\"))
	if !strings.Contains(reply.String(), "OK") {
		t.Errorf("one pixel: %q", reply)
	}
	pass(time.Second)
	if !send(s, reply, "f", name) {
		t.Error("refused a second later")
	}
}

// A file with more data than the pixels asked for is not read whole.
func TestImageFileReadsWhatItNeeds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("images are not read from files on Windows")
	}
	name := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(name, make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	s, reply, _ := workScreen(Options{FileMedia: true})
	cmd := func(ctl string) string {
		return "\x1b_Ga=t,i=1,t=f," + ctl + ";" + base64.StdEncoding.EncodeToString([]byte(name)) + "\x1b\\"
	}
	s.Write([]byte(cmd("f=24,s=10,v=10")))
	if want := int64(10 * 10 * 7); s.gfx.work.debt != want || !strings.Contains(reply.String(), "OK") {
		t.Errorf("work %d, want %d; reply %q", s.gfx.work.debt, want, reply)
	}
	for ctl, want := range map[string]string{
		"f=24,s=0,v=10":                 "EINVAL",
		"f=32,s=9000,v=9000":            "EFBIG",
		"f=24,s=10,v=10,O=1048476":      "EBADF",
		"f=24,s=10,v=10,S=299":          "EBADF",
		"f=24,s=10,v=10,O=2000000":      "EBADF",
		"f=24,s=10,v=10,O=1048276":      "OK",
		"f=24,s=10,v=10,S=300,O=524288": "OK",
	} {
		reply.Reset()
		s.Write([]byte(cmd(ctl)))
		if !strings.Contains(reply.String(), want) {
			t.Errorf("%s: %q, want %s", ctl, reply, want)
		}
	}
}

func TestSixelWork(t *testing.T) {
	s, _, pass := workScreen(Options{})
	s.Write([]byte(strings.Repeat("\x1bPq\"1;1;3000;3000~\x1b\\\x1b[H\x1b[9C", 10)))
	debt := s.gfx.work.debt
	if debt < s.workLimit() || debt > 2*s.workLimit() {
		t.Fatalf("ten blank sixels: %d owed", debt)
	}
	n := len(s.gfx.placements)
	s.Write([]byte("\x1b[H\x1bPq~\x1b\\"))
	if m := len(s.gfx.placements); m != n {
		t.Fatalf("%d placements, want %d: none past the budget", m, n)
	}
	pass(3 * time.Second)
	s.Write([]byte("\x1bPq~\x1b\\"))
	if m := len(s.gfx.placements); m != n+1 {
		t.Fatalf("%d placements after a while, want %d", m, n+1)
	}
}

// Rows scrolled for an image count as work, those the cursor only passes
// do not.
func TestPlacementScrollWork(t *testing.T) {
	s, reply, _ := workScreen(Options{Scrollback: 10})
	s.Write([]byte("\x1b_Ga=t,f=32,s=1,v=1,i=1,q=2;/////w==\x1b\\"))
	s.gfx.work.debt = 0
	s.Write([]byte("\x1b_Ga=p,i=1,c=1,r=24,q=1\x1b\\"))
	if s.gfx.work.debt != 0 {
		t.Errorf("no row scrolled, but %d owed", s.gfx.work.debt)
	}
	s.Write([]byte("\x1b_Ga=p,i=1,c=1,r=11,q=1\x1b\\"))
	if want := int64(10 * 80 * cellWork); s.gfx.work.debt != want {
		t.Errorf("ten rows: %d owed, want %d", s.gfx.work.debt, want)
	}
	s.gfx.work.debt = s.workLimit()
	n, total := len(s.gfx.placements), s.hist.total
	s.Write([]byte("\x1b_Ga=p,i=1,c=1,r=1000\x1b\\"))
	if !strings.Contains(reply.String(), "EBUSY") || len(s.gfx.placements) != n || s.hist.total != total {
		t.Errorf("past the budget: %q, %d placements, %d lines scrolled", reply, len(s.gfx.placements)-n, s.hist.total-total)
	}
}

// indexN is index n times, for the text, the cursor, the history and an
// image of one row.
func TestIndexN(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 2000 {
		rows := r.Intn(8) + 2
		top := r.Intn(rows - 1)
		bot := top + 1 + r.Intn(rows-top-1)
		n := r.Intn(3 * rows)
		setup := fmt.Sprintf("\x1b[?%dh\x1b[%d;%dr", []int{25, 1049}[r.Intn(2)], top+1, bot+1)
		for y := range rows {
			setup += fmt.Sprintf("\x1b[%d;1H%c", y+1, 'a'+y)
		}
		setup += fmt.Sprintf("\x1b[%d;1H\x1b_Ga=T,C=1,f=32,s=1,v=1;/////w==\x1b\\", r.Intn(rows)+1)
		setup += fmt.Sprintf("\x1b[%d;1H", r.Intn(rows)+1)
		state := func(step func(*Screen)) string {
			s := NewScreen(5, rows, &Options{Scrollback: 20})
			s.Write([]byte(setup))
			s.ClearDirty()
			step(s)
			out := fmt.Sprint(s.cur.x, s.cur.y, s.hist.total, s.hist.n)
			for l := s.FirstLine(); l <= s.LastLine(); l++ {
				out += "\n" + s.Text(Pos{Line: l}, Pos{Line: l, Col: 5})
			}
			for _, v := range s.Images(0) {
				out += fmt.Sprint(" image at ", v.Row)
			}
			return out
		}
		one := state(func(s *Screen) {
			for range n {
				s.index()
			}
		})
		if all := state(func(s *Screen) { s.indexN(n) }); all != one {
			t.Fatalf("case %d: %q, %d rows down:\n%s\nwant\n%s", i, setup, n, all, one)
		}
	}
}

// An image scrolls off the top of the alternate screen whole; it stuck
// there with all but its first row.
func TestTallImageScrollsOffAltScreen(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b[?1049h\x1b_Ga=T,C=1,i=1,f=32,s=1,v=1,c=1,r=3;/////w==\x1b\\\x1b[6;1H"))
	for want := -1; want > -3; want-- {
		s.Write([]byte("\n"))
		if v := s.Images(0); len(v) != 1 || v[0].Row != want {
			t.Fatalf("%+v, want one at row %d", v, want)
		}
	}
	s.Write([]byte("\x1b[H\x1bM\x1b[6;1H")) // scrolling back does not bring it back
	if v := s.Images(0); len(v) != 1 || v[0].Row != -2 {
		t.Fatalf("after a reverse index: %+v", v)
	}
	s.Write([]byte("\n"))
	if n := len(s.gfx.placements); n != 0 {
		t.Fatalf("%d placements left", n)
	}
}

// An image sent again takes the old one's placements, virtual ones and
// frames with it. One without an id is not kept without a placement.
func TestImageReplaced(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	const px = ",f=32,s=1,v=1;/////w==\x1b\\"
	s.Write([]byte("\x1b_Ga=T,i=1" + px + "\x1b_Ga=p,i=1,U=1\x1b\\\x1b_Ga=f,i=1" + px))
	if g := &s.gfx; len(g.placements) != 1 || len(g.virtual) != 1 || g.bytes != 8 {
		t.Fatalf("%d and %d placements, %d bytes", len(g.placements), len(g.virtual), g.bytes)
	}
	s.Write([]byte("\x1b_Ga=t,i=1" + px))
	if g := &s.gfx; len(g.placements) != 0 || len(g.virtual) != 0 || g.bytes != 4 {
		t.Errorf("sent again: %d and %d placements, %d bytes", len(g.placements), len(g.virtual), g.bytes)
	}
	s.Write([]byte("\x1b_Ga=t" + px + "\x1b_Ga=T,x=5" + px))
	if n := len(s.gfx.images); n != 1 {
		t.Errorf("%d images, want only the one with an id", n)
	}
	checkImageCounts(t, s)
}

func TestFindVirtual(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b_Ga=t,i=1,f=32,s=1,v=1;/////w==\x1b\\"))
	find := func(pid uint32) uint32 {
		if p := s.findVirtual(1, pid); p != nil {
			return p.ID
		}
		return 0
	}
	for _, c := range []struct {
		in           string
		any, p5, not uint32
	}{
		{"a=p,U=1,i=1,p=5", 5, 5, 0},
		{"a=p,U=1,i=1,p=7", 7, 5, 0},
		{"a=p,U=1,i=1,p=5", 5, 5, 0},
		{"a=d,d=i,i=1,p=5", 7, 0, 0},
		{"a=d,d=I,i=1", 0, 0, 0},
	} {
		s.Write([]byte("\x1b_G" + c.in + "\x1b\\"))
		if a, b, n := find(0), find(5), find(9); a != c.any || b != c.p5 || n != c.not {
			t.Errorf("%s: found %d, %d, %d", c.in, a, b, n)
		}
	}
}

// Scrolling looks at the images only when some may be in the region. What
// it remembers of that must not change where they end up.
func TestScrollRemembersEmptyRows(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for i := range 300 {
		opt := &Options{Scrollback: 30}
		a, b := NewScreen(12, 8, opt), NewScreen(12, 8, opt)
		var log []string
		for range 60 {
			n := r.Intn(8) + 1
			var in string
			switch r.Intn(12) {
			case 0:
				in = fmt.Sprintf("\x1b[%d;%dr", n, n+r.Intn(8))
			case 1, 2:
				in = fmt.Sprintf("\x1b_Ga=T,C=%d,i=%d,p=%d,f=32,s=1,v=1,c=1,r=%d;/////w==\x1b\\", n&1, n%3+1, n, r.Intn(5)+1)
			case 3:
				in = "\x1b[?1049" + string("hl"[n&1])
			case 4:
				in = fmt.Sprintf("\x1b[%dS", n)
			case 5:
				in = fmt.Sprintf("\x1b[%dT", n)
			case 6:
				in = fmt.Sprintf("\x1b[%dL", n)
			case 7:
				in = "resize"
			case 8:
				in = "\x1bPq~-~-~\x1b\\"
			case 9:
				in = "\x1bM"
			default:
				in = fmt.Sprintf("\x1b[%d;1H", n) + strings.Repeat("x\n", r.Intn(4)+1)
			}
			log = append(log, in)
			b.gfx.empty = emptyRows{}
			for _, s := range []*Screen{a, b} {
				if in == "resize" {
					s.Resize(12+n%3, 8+n%4)
				} else {
					s.Write([]byte(in))
				}
				checkImageCounts(t, s)
			}
			rows := func(s *Screen) (out []int) {
				for _, v := range s.Images(0) {
					out = append(out, v.Row)
				}
				return
			}
			if x, y := rows(a), rows(b); !reflect.DeepEqual(x, y) {
				t.Fatalf("case %d: images at %v, want %v, after %q", i, x, y, log)
			}
		}
	}
}

// Placing an image without an id of the program's again, by the id it got,
// must not leave a placement of an image that is no longer counted.
func TestOwnImagePlacedAgain(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b_Ga=T,C=1,p=5,f=32,s=1,v=1;/////w==\x1b\\"))
	fmt.Fprintf(s, "\x1b_Ga=p,C=1,p=5,i=%d\x1b\\", s.gfx.newest.ID)
	checkImageCounts(t, s)
	if len(s.gfx.images) != 1 || len(s.gfx.placements) != 1 || s.gfx.bytes != 4 {
		t.Errorf("%d images, %d placements, %d bytes", len(s.gfx.images), len(s.gfx.placements), s.gfx.bytes)
	}
	// An id a program took is not given to another image.
	id := 1<<31 | s.gfx.nextID + 1
	fmt.Fprintf(s, "\x1b_Ga=t,i=%d,f=32,s=1,v=1;/////w==\x1b\\", id)
	img := s.gfx.images[id]
	s.Write([]byte("\x1bPq~\x1b\\"))
	if img == nil || s.gfx.images[id] != img || !s.gfx.newest.own {
		t.Errorf("the image a program sent as %d is gone", id)
	}
}

// Where an image was before it is sent or placed again is drawn again.
func TestReplacedImageMarksRows(t *testing.T) {
	for _, again := range []string{"a=T,C=1,i=1,f=32,s=1,v=1;/////w==", "a=p,C=1,i=1,p=3"} {
		s, _ := newGfxScreen(10, 6)
		s.Write([]byte("\x1b[2;1H\x1b_Ga=T,C=1,i=1,p=3,f=32,s=1,v=1,c=1,r=2;/////w==\x1b\\\x1b[6;1H"))
		s.ClearDirty()
		s.Write([]byte("\x1b_G" + again + "\x1b\\"))
		if len(s.Images(0)) != 1 || s.Dirty(0) || !s.Dirty(1) || !s.Dirty(2) || s.Dirty(3) || !s.Dirty(5) {
			t.Errorf("%s: %d images, dirty %v", again, len(s.Images(0)), s.dirty)
		}
	}
}

// Images below a region at the top of the main screen stay where they are
// while a tall image scrolls it, and are not looked at for each step.
func TestTallImageAboveImages(t *testing.T) {
	s := NewScreen(4, 24, &Options{Scrollback: 100})
	s.Write([]byte("\x1b[24;1H\x1b_Ga=t,i=1,f=32,s=1,v=1;/////w==\x1b\\"))
	for range 4096 {
		s.Write([]byte("\x1b_Ga=p,i=1,C=1,c=1,r=1\x1b\\"))
	}
	s.Write([]byte("\x1b[1;2r"))
	in := []byte(strings.Repeat("\x1b_Ga=p,i=1,c=1,r=1000\x1b\\", 1000))
	start := time.Now()
	s.Write(in)
	if d := time.Since(start); d > 5*time.Second && !testutil.RaceEnabled {
		t.Errorf("%d bytes took %v", len(in), d)
	}
	if v := s.Images(0); len(v) == 0 || v[0].Row != 23 {
		t.Errorf("%d images, want those of the last row still there", len(v))
	}
}

// Placing an image again on a full screen takes the place of the old one
// only.
func TestPlacedAgainWhenFull(t *testing.T) {
	s, _ := newGfxScreen(10, 6)
	s.Write([]byte("\x1b_Ga=t,i=1,f=32,s=1,v=1;/////w==\x1b\\"))
	for i := range maxPlacements {
		fmt.Fprintf(s, "\x1b_Ga=p,C=1,i=1,p=%d\x1b\\", i+1)
	}
	s.Write([]byte("\x1b_Ga=p,C=1,i=1,p=4000\x1b\\"))
	if n := len(s.gfx.placements); n != maxPlacements {
		t.Errorf("%d placements, want %d", n, maxPlacements)
	}
	checkImageCounts(t, s)
}
