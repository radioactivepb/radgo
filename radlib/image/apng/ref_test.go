package apng

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/anim"
)

// TestReference compares composited frames with dumps from Pillow, set
// APNG_REF to a directory of .png files and name.N.rgba dumps. Blended
// pixels may differ by a little: compositors round differently.
func TestReference(t *testing.T) {
	dir := os.Getenv("APNG_REF")
	if dir == "" {
		t.Skip("APNG_REF not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	for _, fn := range files {
		data, _ := os.ReadFile(fn)
		a, info, err := (&Decoder{}).DecodeAll(data)
		if err != nil {
			t.Errorf("%s: %v", fn, err)
			continue
		}
		refs, _ := filepath.Glob(fn + ".*.rgba")
		if len(refs) != len(a.Frames) {
			t.Errorf("%s: %d frames, want %d (animated %v)", filepath.Base(fn), len(a.Frames), len(refs), info.Animated)
			continue
		}
		c := anim.NewCompositor(a)
		for i := range refs {
			canvas, _, _ := c.Next()
			want, _ := os.ReadFile(fn + "." + strconv.Itoa(i) + ".rgba")
			w := int(binary.LittleEndian.Uint32(want))
			want = want[8:]
			maxd, n := 0, 0
			for p := 0; p < len(want); p += 4 {
				if want[p+3] == 0 && canvas.Pix[p+3] == 0 {
					continue
				}
				for k := 0; k < 4; k++ {
					d := int(canvas.Pix[p+k]) - int(want[p+k])
					if d < 0 {
						d = -d
					}
					if d > maxd {
						maxd = d
					}
					if d > 2 {
						n++
					}
				}
			}
			if n > 0 {
				t.Errorf("%s frame %d: %d channels off by more than 2 (max %d), width %d", filepath.Base(fn), i, n, maxd, w)
			}
		}
	}
}
