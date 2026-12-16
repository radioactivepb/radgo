package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"strings"
	"testing"
)

// #333: a sixel that redraws one 9999-pixel band over and over (repeat
// count plus graphics carriage return, 60,000 pixels per 7 bytes) is cut
// off by image/sixel's paint budget (its own test checks the bound). The
// band is drawn red many times, then once in green: past the budget the
// green pass is dropped, so the image arrives red.
func TestSixelRepeatWork(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("\x1bPq#1;2;100;0;0#2;2;0;100;0#1")
	for b.Len() < 64<<10 {
		b.WriteString("!9999~$")
	}
	b.WriteString("#2!9999~\x1b\\")
	s := NewScreen(80, 24, &Options{OnReply: func([]byte) {}})
	s.Write(b.Bytes())
	if len(s.gfx.placements) != 1 {
		t.Fatalf("%d placements, want one sixel", len(s.gfx.placements))
	}
	img := s.gfx.placements[0].Image.Pix
	if img.Bounds().Dx() != 9999 {
		t.Errorf("image %v, want 9999 wide", img.Bounds())
	}
	if c := img.RGBAAt(9998, 5); c.R != 255 || c.G != 0 {
		t.Errorf("last pixel %v: want red, the redraws past the budget dropped", c)
	}
}

// #334: kitty a=c and a=f r= copy (and a=c redraws) a whole frame for a
// command of about 22 bytes. Frame work is charged against a budget the
// input pays back, so the total stays within frameWorkBurst times the image budget plus
// frameWorkPerByte a byte written, and commands past it get EBUSY.
func TestKittyFrameWork(t *testing.T) {
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(make([]byte, 1024*1024*4))
	zw.Close()
	var b bytes.Buffer
	b.WriteString("\x1b_Ga=t,q=1,f=32,s=1024,v=1024,o=z,i=1;")
	b.WriteString(base64.StdEncoding.EncodeToString(zb.Bytes()))
	b.WriteString("\x1b\\")
	up := b.Len()
	const frame = 1024 * 1024 * 4
	n := 0
	for b.Len()-up < 8<<10 {
		b.WriteString("\x1b_Ga=c,q=1,i=1,r=1,c=1\x1b\\")
		n++
	}
	for b.Len()-up < 16<<10 {
		b.WriteString("\x1b_Ga=f,q=1,i=1,r=1,s=1,v=1;AAAAAA==\x1b\\")
		n++
	}
	var reply bytes.Buffer
	s := NewScreen(80, 24, &Options{OnReply: func(p []byte) { reply.Write(p) }})
	s.Write(b.Bytes())
	const burst = frameWorkBurst * DefaultMaxImageBytes
	busy := strings.Count(reply.String(), "EBUSY")
	done := n - busy
	// a=c costs two frames (copy and draw), a=f one; count a=c's price
	// for every command to bound the work from above.
	if limit := (burst + int64(b.Len())*frameWorkPerByte) / frame; int64(done) > limit {
		t.Errorf("%d of %d frame commands ran, budget allows about %d", done, n, limit)
	}
	if busy == 0 || done == 0 {
		t.Errorf("%d of %d commands refused with EBUSY; want some run and some refused", busy, n)
	}
	// The debt is paid back by later input: a=f works again.
	s.Write(bytes.Repeat([]byte{' '}, burst/frameWorkPerByte))
	reply.Reset()
	s.Write([]byte("\x1b_Ga=f,i=1,r=1,s=1,v=1;AAAAAA==\x1b\\"))
	if !strings.Contains(reply.String(), "OK") {
		t.Errorf("after paying back: reply %q, want OK", reply.String())
	}
	// An a=f r= with nothing to draw changes only the gap: no copy, no charge.
	debt := s.gfx.frameDebt
	s.Write([]byte("\x1b_Ga=f,q=2,i=1,r=1,z=100\x1b\\"))
	if s.gfx.frameDebt > debt {
		t.Errorf("a=f with no data charged %d bytes", s.gfx.frameDebt-debt)
	}
}

// Review of #334: the frame work budget scales with Options.MaxImageBytes,
// so a screen allowed bigger images can still animate them.
func TestKittyFrameWorkScalesWithMaxImageBytes(t *testing.T) {
	big := NewScreen(80, 24, &Options{MaxImageBytes: 1 << 30})
	if !big.chargeFrameWork(frameWorkBurst * DefaultMaxImageBytes * 2) {
		t.Error("1 GiB screen refused frame work within 4x its image budget")
	}
	def := NewScreen(80, 24, nil)
	if def.chargeFrameWork(frameWorkBurst*DefaultMaxImageBytes + 1) {
		t.Error("default screen allowed frame work past 4x DefaultMaxImageBytes")
	}
}
