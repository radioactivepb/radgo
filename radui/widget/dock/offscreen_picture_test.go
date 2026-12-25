package dock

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

// A large picture, decoded off the UI goroutine, does not stop the output
// of a terminal out of sight, also after its panel moves to another
// window's tab.
func TestPictureWaitOutOfSight(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Intn(8)) | 0xf8*byte(i%4/3)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pic := "\x1b_Ga=T,C=1,f=100,q=2;" + base64.StdEncoding.EncodeToString(b.Bytes()) + "\x1b\\"
	out := smallOutput()
	d, h := buildDock(t, out, Options{Floating: FloatWindowsOrInside})
	until := func(want string) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !strings.Contains(out.Text(), want); time.Sleep(time.Millisecond) {
			h.Advance(16 * time.Millisecond)
			if time.Now().After(end) {
				t.Fatalf("%q does not come: %q", want, out.Text())
			}
		}
	}
	d.Show("p")
	h.Frame()
	fmt.Fprintf(out, "%s\nfirst\n", pic)
	until("first")
	d.Float("build")
	d.Float("p")
	d.Move("p", "build", Tab)
	h.Frame()
	if out.Root() != nil {
		t.Fatal("the content is in the tree")
	}
	fmt.Fprintf(out, "%s\nsecond\n", pic)
	until("second")
}
