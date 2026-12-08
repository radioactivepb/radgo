package qr

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCorpus decodes the images in $QR_CORPUS (and its subdirectories)
// and compares each with the .txt (or .bin) file of the same name, as
// in ZXing's blackbox test sets (core/src/test/resources/blackbox/
// qrcode-1 to qrcode-6). Images are also tried rotated by 90, 180 and
// 270 degrees. Without QR_CORPUS it reads the four photos in
// testdata/zxing, which must all decode.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("QR_CORPUS")
	strict := dir == ""
	if strict {
		dir = "testdata/zxing"
	}
	var files []string
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif":
			files = append(files, p)
		}
		return nil
	})
	total, ok := 0, 0
	perDir := map[string][2]int{}
	for _, f := range files {
		base := strings.TrimSuffix(f, filepath.Ext(f))
		want, err := os.ReadFile(base + ".bin")
		bin := err == nil
		if !bin {
			if want, err = os.ReadFile(base + ".txt"); err != nil {
				continue
			}
		}
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(fh)
		fh.Close()
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		for rot := 0; rot < 4; rot++ {
			total++
			d := perDir[filepath.Dir(f)]
			d[1]++
			r, err := Decode(img)
			good := err == nil && (bin && bytes.Equal(r.Bytes, want) || !bin && r.Text == string(want))
			if good {
				ok++
				d[0]++
			} else if testing.Verbose() {
				got := ""
				if r != nil {
					got = r.Text
				}
				t.Logf("%s rot %d: %v %.40q", f, rot*90, err, got)
			}
			perDir[filepath.Dir(f)] = d
			img = rotate90(img)
		}
	}
	for d, n := range perDir {
		t.Logf("%s: %d/%d", filepath.Base(d), n[0], n[1])
	}
	t.Logf("decoded %d of %d", ok, total)
	if strict && ok != total {
		t.Errorf("decoded %d of %d test photos", ok, total)
	}
}

func rotate90(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.Set(b.Max.Y-1-y, x-b.Min.X, img.At(x, y))
		}
	}
	return out
}
