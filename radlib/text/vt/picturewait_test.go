package vt

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// waitQuick sets quickWait for a test: 0 leaves every picture to Resume.
func waitQuick(t testing.TB, d time.Duration) {
	old := quickWait
	quickWait = d
	t.Cleanup(func() { quickWait = old })
}

func pngOf(w, h int, seed int64) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(seed))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+3] = byte(r.Intn(4)*60), byte(seed), 255
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// pictureState is all that a program and a user see of s.
func pictureState(s *Screen) string {
	var b strings.Builder
	x, y := s.Cursor()
	fmt.Fprintln(&b, "cursor", x, y, s.Title(), s.HistoryLen())
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		for _, c := range s.AbsLine(n) {
			b.WriteString(s.CellText(c))
		}
		b.WriteByte('\n')
	}
	for _, off := range []int{0, s.HistoryLen()} {
		for _, v := range s.Images(off) {
			fmt.Fprintln(&b, off, v.Row, v.Col, v.Cols, v.Rows, v.ID, v.Z, v.Image.Pix.Rect, v.Image.Pix.Pix[:4], v.Image.Animated())
		}
	}
	return b.String()
}

// With OnResume the screen ends up the same as without, whatever comes
// after a picture and however the output is cut, and the answers come in
// the same order.
func TestPictureWaitSame(t *testing.T) {
	waitQuick(t, 0)
	pic := []string{pngOf(30, 40, 1), pngOf(90, 20, 2), pngOf(16, 16, 3)}
	sixel := "\x1bPq#1;2;100;0;0#1!40~-!40~\x1b\\"
	waited := 0
	for seed := range int64(300) {
		r := rand.New(rand.NewSource(seed))
		var out strings.Builder
		for range 25 {
			p, id := pic[r.Intn(3)], 1+r.Intn(4)
			switch r.Intn(13) {
			case 0, 1:
				fmt.Fprintf(&out, "\x1b_Ga=T,f=100,i=%d,p=%d;%s\x1b\\", id, r.Intn(3), p)
			case 2:
				fmt.Fprintf(&out, "\x1b_Ga=t,f=100,i=%d,m=1;%s\x1b\\\x1b_Gm=0;%s\x1b\\", id, p[:len(p)/8*4], p[len(p)/8*4:])
			case 3:
				fmt.Fprintf(&out, "\x1b_Ga=p,i=%d,p=%d,C=%d\x1b\\", id, r.Intn(3), r.Intn(2))
			case 4:
				fmt.Fprintf(&out, "\x1b_Ga=d,d=%c,i=%d\x1b\\", "iIaA"[r.Intn(4)], id)
			case 5:
				fmt.Fprintf(&out, "\x1b_Ga=f,f=100,i=%d,x=%d;%s\x1b\\", id, r.Intn(9), p)
			case 6:
				fmt.Fprintf(&out, "\x1b]1337;File=inline=1;width=%d:%s\a", r.Intn(9), p)
			case 7:
				out.WriteString(sixel)
			case 8:
				out.WriteString("\x1b[6n\x1b]2;title " + fmt.Sprint(r.Intn(100)) + "\a")
			case 9:
				out.WriteString([]string{"\x1b[H", "\x1b[2J", "\x1b[?1049h", "\x1b[?1049l", "\x1b_Ga=q,i=9,f=100;AAAA\x1b\\", "\x1bc"}[r.Intn(6)])
			default:
				out.WriteString(strings.Repeat("text äöü ", r.Intn(9)) + "\r\n")
			}
		}
		var got [2]string
		for i := range got {
			var replies strings.Builder
			ready := make(chan bool, 1000)
			o := &Options{Scrollback: 50, OnReply: func(b []byte) { replies.Write(b) }}
			if i == 1 {
				o.OnResume = func() { ready <- true }
			}
			s := NewScreen(40, 12, o)
			r := rand.New(rand.NewSource(seed))
			for b := []byte(out.String()); len(b) > 0; {
				n := min(1+r.Intn(3000), len(b))
				s.Write(b[:n])
				clear(b[:n]) // Write must not go on using it
				b = b[n:]
				if i == 1 && r.Intn(3) == 0 {
					s.Resume() // whether it is time for it or not
				}
			}
			for s.Waiting() {
				<-ready
				waited++
				s.Resume()
			}
			if s.wait.bytes != 0 || s.wait.kept != nil {
				t.Fatalf("seed %d: %d bytes are left", seed, s.wait.bytes)
			}
			got[i] = pictureState(s) + "\n" + fmt.Sprintf("%q", replies.String())
		}
		if got[0] != got[1] {
			t.Fatalf("seed %d: without OnResume\n%s\nwith it\n%s", seed, got[0], got[1])
		}
	}
	if waited < 1000 {
		t.Errorf("waited only %d times", waited)
	}
}

// Write returns while a large picture is decoded (#449).
func TestPictureWaitReturns(t *testing.T) {
	ready := make(chan bool, 1)
	var replies strings.Builder
	s := NewScreen(80, 24, &Options{OnReply: func(b []byte) { replies.Write(b) }, OnResume: func() { ready <- true }})
	out := []byte("\x1b_Ga=T,i=7,f=100;" + pngOf(3000, 2000, 1) + "\x1b\\\x1b[6nafter")
	start := time.Now()
	s.Write(out)
	took := time.Since(start)
	if !s.Waiting() {
		t.Skipf("decoded in %v", took)
	}
	if replies.Len() > 0 || len(s.Images(0)) > 0 {
		t.Errorf("before the picture is there: answers %q, %d images", replies.String(), len(s.Images(0)))
	}
	s.Resize(70, 20) // the screen works meanwhile
	s.Write([]byte(" more"))
	<-ready
	decoded := time.Since(start)
	s.Resume()
	if s.Waiting() || len(s.Images(0)) != 1 {
		t.Fatalf("after Resume: waiting %v, %d images", s.Waiting(), len(s.Images(0)))
	}
	if want := "\x1b_Gi=7;OK\x1b\\\x1b[20;71R"; !strings.HasPrefix(replies.String(), want[:12]) || strings.Count(replies.String(), "R") != 1 {
		t.Errorf("answers %q", replies.String())
	}
	if txt := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 69}); !strings.Contains(strings.ReplaceAll(txt, "\n", ""), "after more") {
		t.Errorf("text %q", txt)
	}
	t.Logf("Write took %v, the picture %v", took, decoded)
}

// More than maxKept makes Write wait, so that nothing is lost and memory is
// bounded.
func TestPictureWaitKept(t *testing.T) {
	waitQuick(t, 0)
	old := maxKept
	maxKept = 1000
	defer func() { maxKept = old }()
	s := NewScreen(40, 12, &Options{Scrollback: 5000, OnResume: func() {}})
	pic := "\x1b_Ga=T,C=1,f=100;" + pngOf(300, 200, 1) + "\x1b\\"
	lines := 0
	for range 5 {
		s.Write([]byte(pic))
		for range 60 {
			fmt.Fprintf(s, "line %d of what comes meanwhile\r\n", lines)
			lines++
			if s.wait.bytes > maxKept+100 {
				t.Fatalf("%d bytes kept", s.wait.bytes)
			}
		}
	}
	for s.Waiting() {
		<-s.wait.job.done
		s.Resume()
	}
	txt := s.Text(Pos{Line: s.FirstLine()}, Pos{Line: s.LastLine(), Col: 39})
	for i := range lines {
		if !strings.Contains(txt, fmt.Sprintf("line %d of", i)) {
			t.Fatalf("line %d is lost", i)
		}
	}
}

// CancelWait refuses the picture and all that are kept after it, and shows
// the rest.
func TestPictureWaitCancel(t *testing.T) {
	waitQuick(t, 0)
	var replies strings.Builder
	s := NewScreen(40, 12, &Options{OnReply: func(b []byte) { replies.Write(b) }, OnResume: func() {}})
	s.CancelWait()            // nothing to cancel
	pic := pngOf(900, 900, 1) // not ready at once, whatever the scheduler does
	fmt.Fprintf(s, "\x1b_Ga=T,i=1,f=100;%s\x1b\\one\x1b_Ga=T,i=2,f=100;%s\x1b\\two\x1bPq~~\x1b\\\x1b]1337;File=inline=1:%s\a", pic, pic, pic)
	s.Write([]byte("three"))
	if !s.Waiting() {
		t.Fatal("the screen does not wait")
	}
	s.CancelWait()
	if s.Waiting() || len(s.Images(0)) != 0 {
		t.Errorf("waiting %v, %d images", s.Waiting(), len(s.Images(0)))
	}
	if l := s.Text(Pos{}, Pos{Col: 39}); l != "onetwothree" {
		t.Errorf("text %q", l)
	}
	if got := replies.String(); strings.Count(got, "EBUSY") != 2 || strings.Contains(got, "OK") {
		t.Errorf("answers %q", got)
	}
	// And then pictures are shown again.
	fmt.Fprintf(s, "\x1b_Ga=T,i=3,f=100;%s\x1b\\", pic)
	if s.Waiting() {
		<-s.wait.job.done
		s.Resume()
	}
	if len(s.Images(0)) != 1 {
		t.Error("no picture after a cancelled one")
	}
}

// A small picture in plain pixels never waits.
func TestPictureWaitSmall(t *testing.T) {
	waitQuick(t, 0)
	s := NewScreen(40, 12, &Options{OnResume: func() { t.Error("OnResume called") }})
	fmt.Fprintf(s, "\x1b_Ga=T,f=32,s=16,v=16;%s\x1b\\", base64.StdEncoding.EncodeToString(make([]byte, 16*16*4)))
	if s.Waiting() || len(s.Images(0)) != 1 {
		t.Errorf("waiting %v, %d images", s.Waiting(), len(s.Images(0)))
	}
}
