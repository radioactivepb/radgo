package vt

import (
	"encoding/base64"
	"fmt"
	"testing"
)

func TestDroppedImageBytes(t *testing.T) {
	const one = 4 * 20 * 20
	s := NewScreen(20, 10, &Options{MaxImageBytes: 5 * one, Scrollback: 100})
	px := base64.StdEncoding.EncodeToString(make([]byte, one))
	send := func(action string, id int) string {
		return fmt.Sprintf("\x1b_G%s,f=32,s=20,v=20,i=%d,q=2;%s\x1b\\", action, id, px)
	}
	images := int64(0)
	for _, step := range []struct {
		name, in string
		dropped  int64 // images, by this step
	}{
		{"shown", send("a=T", 1), 0},
		{"placement deleted, image kept", "\x1b_Ga=d,d=i,i=1,q=2\x1b\\", 0},
		{"deleted", "\x1b_Ga=d,d=I,i=1,q=2\x1b\\", 1},
		{"never shown", send("a=t", 2) + "\x1b_Ga=d,d=I,i=2,q=2\x1b\\", 1},
		{"sent again", send("a=t", 3) + send("a=t", 3), 1},
		{"frames", send("a=f", 3) + send("a=f", 3) + "\x1b_Ga=d,d=f,i=3,q=2\x1b\\", 2},
		{"a frame edited", send("a=f,r=1", 3) + "\x1b_Ga=c,i=3,r=1,c=1,q=2\x1b\\", 2},
		{"past the limit", send("a=t", 4) + send("a=t", 5) + send("a=t", 6) + send("a=t", 7) + send("a=t", 8), 1},
		{"reset", "\x1bc", 5},
		{"nothing left", "\x1bc", 0},
		{"cleared", send("a=T", 0) + "\x1b[H\x1b[2J\x1b[3J", 1},
	} {
		s.Write([]byte(step.in))
		images += step.dropped
		if got := s.DroppedImageBytes(); got != images*one {
			t.Fatalf("%s: %.2f images, want %d", step.name, float64(got)/one, images)
		}
	}
}
