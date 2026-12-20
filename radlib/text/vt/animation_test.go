package vt

import (
	"image/color"
	"testing"
	"time"
)

// Frames added with a=f play in turn once a=a starts them, each for its
// gap, only while placed on screen, and stop after the loops asked for.
func TestKittyAnimation(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	red, green, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}
	s.Write([]byte("\x1b_Ga=T,f=100,i=3,q=1;" + pngB64(t, 4, 4, red) + "\x1b\\"))
	s.Write([]byte("\x1b_Ga=f,f=100,i=3,z=100;" + pngB64(t, 4, 4, green) + "\x1b\\"))
	// The third frame starts from the second and gets a blue corner.
	s.Write([]byte("\x1b_Ga=f,f=100,i=3,c=2,x=2,y=2,z=50;" + pngB64(t, 2, 2, blue) + "\x1b\\"))
	if got := string(*rep); got != "\x1b_Gi=3;OK\x1b\\\x1b_Gi=3;OK\x1b\\" {
		t.Fatalf("replies %q", got)
	}
	img := s.gfx.images[3]
	if !img.Animated() || len(img.animation.frames) != 3 {
		t.Fatalf("frames: %v", img.animation)
	}
	at := func(x, y int) color.RGBA { return img.Pix.RGBAAt(x, y) }
	if at(0, 0) != red {
		t.Fatalf("before starting: %v, want frame 1", at(0, 0))
	}
	now := time.Unix(1000, 0)
	if next, _ := s.Animate(now); !next.IsZero() {
		t.Errorf("a stopped animation asks for a timer at %v", next)
	}
	s.Write([]byte("\x1b_Ga=a,i=3,s=3,v=2\x1b\\")) // run, one loop
	s.gfx.images[3].animation.due = now.Add(defaultGap * time.Millisecond)
	next, _ := s.Animate(now)
	if want := now.Add(defaultGap * time.Millisecond); !next.Equal(want) {
		t.Fatalf("next frame at %v, want %v", next, want)
	}
	next, changed := s.Animate(next)
	if !changed || at(0, 0) != green || at(3, 3) != green {
		t.Fatalf("frame 2: %v %v changed %v", at(0, 0), at(3, 3), changed)
	}
	next, _ = s.Animate(next) // 100 ms later
	if at(0, 0) != green || at(3, 3) != blue {
		t.Fatalf("frame 3: %v %v", at(0, 0), at(3, 3))
	}
	// The end of the one loop: it stops at the last frame.
	next, _ = s.Animate(next)
	if !next.IsZero() || at(3, 3) != blue {
		t.Errorf("after its loop: next %v, corner %v", next, at(3, 3))
	}

	// a=c copies frame 1's top-left into frame 3; c= shows a frame. The
	// shown frame is copied, not changed in place, so caches keyed by its
	// pointer see the change.
	shown := img.Pix
	s.Write([]byte("\x1b_Ga=c,i=3,r=1,c=3,w=1,h=1,X=3,Y=3,C=1\x1b\\"))
	if at(3, 3) != red {
		t.Errorf("composed corner %v, want red", at(3, 3))
	}
	if img.Pix == shown || shown.RGBAAt(3, 3) != blue {
		t.Error("a=c changed the shown frame in place")
	}
	s.Write([]byte("\x1b_Ga=a,i=3,c=1\x1b\\"))
	if at(0, 0) != red {
		t.Errorf("c=1 shows %v", at(0, 0))
	}
	// d=f drops the frames.
	before := s.gfx.bytes
	s.Write([]byte("\x1b_Ga=d,d=f,i=3\x1b\\"))
	if img.Animated() || s.gfx.bytes >= before {
		t.Errorf("frames left after d=f: animated %v, bytes %d -> %d", img.Animated(), before, s.gfx.bytes)
	}
}

// An animation off screen asks for no timer.
func TestKittyAnimationOffScreen(t *testing.T) {
	s, _ := newGfxScreen(20, 3)
	s.Write([]byte("\x1b_Ga=T,f=100,i=4,q=2;" + pngB64(t, 4, 4, color.RGBA{255, 0, 0, 255}) + "\x1b\\"))
	s.Write([]byte("\x1b_Ga=f,f=100,i=4,q=2;" + pngB64(t, 4, 4, color.RGBA{0, 255, 0, 255}) + "\x1b\\"))
	s.Write([]byte("\x1b_Ga=a,i=4,s=3,q=2\x1b\\"))
	if next, _ := s.Animate(time.Now()); next.IsZero() {
		t.Fatal("no timer while on screen")
	}
	s.Write([]byte("\r\n\n\n\n\n\n"))
	if next, _ := s.Animate(time.Now()); !next.IsZero() {
		t.Errorf("a timer while scrolled off: %v", next)
	}
}
