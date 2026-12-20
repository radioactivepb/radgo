package gifanim

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/image/anim"
)

// TestRef prints the SHA-256 of every composited canvas (RGBA, with fully
// transparent pixels zeroed) for each GIF in $GIF_REF, for comparison with
// a reference decoder. Skipped unless GIF_REF is set.
func TestRef(t *testing.T) {
	dir := os.Getenv("GIF_REF")
	if dir == "" {
		t.Skip("GIF_REF not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.gif"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		a, _, err := DecodeAll(b)
		if err != nil {
			fmt.Printf("%s ERR %v\n", filepath.Base(f), err)
			continue
		}
		c := anim.NewCompositor(a)
		var hs []string
		for {
			img, _, ok := c.Next()
			if !ok {
				break
			}
			hs = append(hs, canvasHash(img.Pix))
		}
		fmt.Printf("%s %dx%d %d %s\n", filepath.Base(f), a.Width, a.Height, a.LoopCount, strings.Join(hs, ","))
	}
}

func canvasHash(pix []byte) string {
	p := append([]byte(nil), pix...)
	for i := 0; i < len(p); i += 4 {
		if p[i+3] == 0 {
			p[i], p[i+1], p[i+2] = 0, 0, 0
		}
	}
	s := sha256.Sum256(p)
	return fmt.Sprintf("%x", s[:6])
}
