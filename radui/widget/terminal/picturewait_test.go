package terminal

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

// Frames go on while a large picture is decoded, and all of the output
// comes, in order, also when the widget has no window yet as it is ready
// (#449).
func TestPictureWait(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Intn(8)) | 0xf8*byte(i%4/3)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pic := "\x1b_Ga=T,C=1,f=100,q=2;" + base64.StdEncoding.EncodeToString(b.Bytes()) + "\x1b\\"
	o, h := newOutputH(t, &Options{Pictures: PicturesShown}, 600, 300)
	var want []string
	for i := range 3 {
		fmt.Fprintf(o, "%sline %d", pic, i)
		o.WriteString("\n")
		want = append(want, fmt.Sprintf("line %d", i))
	}
	waited := 0
	var longest time.Duration
	for end := time.Now().Add(3 * time.Minute); !strings.Contains(o.Text(), "line 2"); {
		start := time.Now()
		h.Frame()
		if o.c.scr.Waiting() {
			waited++
			longest = max(longest, time.Since(start))
		}
		if time.Now().After(end) {
			t.Fatalf("the output does not come: %q", o.Text())
		}
		time.Sleep(time.Millisecond)
	}
	if got := strings.TrimSpace(o.Text()); got != strings.Join(want, "\n") {
		t.Errorf("text %q", got)
	}
	if waited == 0 {
		t.Error("no frame while the pictures were decoded")
	}
	t.Logf("%d frames meanwhile, the longest %v", waited, longest)
}

// Clear does not wait for a picture that is being decoded.
func TestClearWhilePictureWaits(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Intn(8)) | 0xf8*byte(i%4/3)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pic := "\x1b_Ga=T,C=1,f=100,q=2;" + base64.StdEncoding.EncodeToString(b.Bytes()) + "\x1b\\"
	o, h := newOutputH(t, &Options{Pictures: PicturesShown}, 600, 300)
	o.WriteString("before\n")
	o.c.write([]byte(pic + "meanwhile"))
	if !o.c.scr.Waiting() {
		t.Skip("the picture was decoded at once")
	}
	o.Clear()
	if got := strings.TrimSpace(o.Text()); got != "" {
		t.Errorf("text %q right after Clear", got)
	}
	o.WriteString("after\n")
	for range 5 {
		h.Frame()
	}
	if got := strings.TrimSpace(o.Text()); got != "after" || o.c.scr.Waiting() {
		t.Errorf("text %q later", got)
	}
}
