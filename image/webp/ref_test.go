package webp

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

// TestReference compares decoded pixels with dumps made by libwebp (through
// Pillow). Set WEBP_REF=<dir of .webp>:<dir of name.N.rgba dumps>. The
// dumps are 8 bytes of little-endian width and height, then RGBA rows.
// Transparent pixels compare equal whatever their colour.
func TestReference(t *testing.T) {
	spec := os.Getenv("WEBP_REF")
	if spec == "" {
		t.Skip("WEBP_REF not set")
	}
	src, ref, _ := strings.Cut(spec, ":")
	files, _ := filepath.Glob(filepath.Join(src, "*.webp"))
	sort.Strings(files)
	bad := 0
	for _, fn := range files {
		name := filepath.Base(fn)
		data, _ := os.ReadFile(fn)
		a, _, err := (&Decoder{}).DecodeAll(data)
		refs, _ := filepath.Glob(filepath.Join(ref, name+".*.rgba"))
		if err != nil {
			if len(refs) > 0 {
				t.Errorf("%s: %v (libwebp decodes it)", name, err)
				bad++
			}
			continue
		}
		if len(refs) == 0 {
			t.Logf("%s: decoded but libwebp refused", name)
			continue
		}
		if len(refs) != len(a.Frames) {
			t.Errorf("%s: %d frames, want %d", name, len(a.Frames), len(refs))
			continue
		}
		c := anim.NewCompositor(a)
		for i := range refs {
			canvas, _, _ := c.Next()
			want, _ := os.ReadFile(filepath.Join(ref, name+"."+itoa(i)+".rgba"))
			w := int(binary.LittleEndian.Uint32(want))
			h := int(binary.LittleEndian.Uint32(want[4:]))
			want = want[8:]
			if w != canvas.Rect.Dx() || h != canvas.Rect.Dy() {
				t.Errorf("%s frame %d: size %v, want %dx%d", name, i, canvas.Rect, w, h)
				break
			}
			maxd, ndiff, first := 0, 0, -1
			for p := 0; p < w*h; p++ {
				g, e := canvas.Pix[4*p:4*p+4], want[4*p:4*p+4]
				if g[3] == 0 && e[3] == 0 {
					continue
				}
				for k := 0; k < 4; k++ {
					d := int(g[k]) - int(e[k])
					if d < 0 {
						d = -d
					}
					if d > 0 {
						if first < 0 {
							first = p
						}
						ndiff++
						if d > maxd {
							maxd = d
						}
					}
				}
			}
			if ndiff > 0 {
				bad++
				t.Errorf("%s frame %d: %d channel diffs, max %d, first at (%d,%d)", name, i, ndiff, maxd, first%w, first/w)
			}
		}
	}
	t.Logf("%d files, %d bad", len(files), bad)
}

func itoa(i int) string {
	return strconv.Itoa(i)
}
