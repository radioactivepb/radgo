package vt

import (
	"strings"
	"testing"
)

// ESC c and any delete command end an image whose last chunk never came: it
// gives no reply and no image, its data is let go, and what follows is a
// command of its own (#380).
func TestKittyUnfinishedUploadEnds(t *testing.T) {
	const (
		dot   = "/////w=="
		first = "\x1b_Ga=T,i=7,f=32,s=1,v=1,m=1;////\x1b\\"
	)
	for _, tc := range []struct {
		name, end string
		stays     bool // image 1 and where it is shown
	}{
		{"ESC c", "\x1bc", false},
		{"delete all", "\x1b_Ga=d\x1b\\", false},
		{"delete by id", "\x1b_Ga=d,d=I,i=1\x1b\\", false},
		{"delete with m=1", "\x1b_Ga=d,d=I,i=1,m=1\x1b\\", false},
		{"delete the unfinished one", "\x1b_Ga=d,d=I,i=7\x1b\\", true},
		{"unknown delete", "\x1b_Ga=d,d=?\x1b\\", true},
	} {
		s, rep := newGfxScreen(20, 10)
		feed(s, "\x1b_Ga=T,i=1,f=32,s=1,v=1,q=2;"+dot+"\x1b\\"+first+"\x1b_Gm=1;/w==\x1b\\")
		if s.gfx.pending == nil {
			t.Fatal("no upload to end")
		}
		feed(s, tc.end)
		if s.gfx.pending != nil || s.gfx.pendingBuf != nil {
			t.Errorf("%s: the upload is still held", tc.name)
		}
		if n := len(s.Images(0)); (n == 1) != tc.stays || n > 1 {
			t.Errorf("%s: %d images shown, want image 1 to stay: %v", tc.name, n, tc.stays)
		}
		// Its last chunk comes late: now a command without an id.
		feed(s, "\x1b_Gm=0;/w==\x1b\\")
		if len(*rep) != 0 || s.gfx.images[7] != nil {
			t.Errorf("%s: reply %q, image %v from the unfinished upload", tc.name, *rep, s.gfx.images[7])
		}
		feed(s, "\x1b_Ga=T,i=2,f=32,s=1,v=1;"+dot+"\x1b\\")
		if got := string(*rep); got != "\x1b_Gi=2;OK\x1b\\" || s.gfx.images[2] == nil {
			t.Errorf("%s: the next image: reply %q", tc.name, got)
		}
	}
}

// A soft reset (DECSTR) keeps images, and so one that is being sent.
func TestKittyUploadStaysOnSoftReset(t *testing.T) {
	s, rep := newGfxScreen(20, 10)
	feed(s, "\x1b_Ga=T,i=7,f=32,s=1,v=1,m=1;////\x1b\\\x1b[!p\x1b_Gm=0;/w==\x1b\\")
	if !strings.Contains(string(*rep), ";OK") || len(s.Images(0)) != 1 {
		t.Errorf("reply %q, %d images", *rep, len(s.Images(0)))
	}
}
