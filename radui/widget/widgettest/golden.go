package widgettest

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// UpdateEnv is the environment variable that makes Golden write the
// image it is given instead of comparing: run the tests once with
// RADUI_UPDATE_GOLDEN=1 to create or refresh golden files, then look at
// them and commit them.
const UpdateEnv = "RADUI_UPDATE_GOLDEN"

// Tolerance says how far two images may differ and still match. A pixel
// differs when any of its red, green, blue or alpha values (8 bits,
// premultiplied) is more than Channel apart; the images match when at
// most Pixels pixels differ. The zero Tolerance asks for identical
// pixels. Something like {Channel: 8, Pixels: 20} absorbs the
// anti-aliasing differences between processors while still catching a
// moved or recoloured widget.
type Tolerance struct {
	Channel uint8
	Pixels  int
}

// Compare compares got with want and returns nil when they match within
// tol, or an error that says how they differ: in size, or in how many
// pixels, by how much at most, and where the first differing pixel is.
func Compare(want, got image.Image, tol Tolerance) error {
	wb, gb := want.Bounds(), got.Bounds()
	if wb.Dx() != gb.Dx() || wb.Dy() != gb.Dy() {
		return fmt.Errorf("size %dx%d, want %dx%d", gb.Dx(), gb.Dy(), wb.Dx(), wb.Dy())
	}
	n, worst := 0, uint32(0)
	var first image.Point
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			wr, wg, wbl, wa := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			gr, gg, gbl, ga := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()
			d := max(diff(wr, gr), diff(wg, gg), diff(wbl, gbl), diff(wa, ga))
			if d > uint32(tol.Channel) {
				if n == 0 {
					first = image.Pt(x, y)
				}
				n++
				worst = max(worst, d)
			}
		}
	}
	if n > tol.Pixels {
		return fmt.Errorf("%d pixels differ by more than %d (at most %d allowed), by up to %d; first at %d,%d",
			n, tol.Channel, tol.Pixels, worst, first.X, first.Y)
	}
	return nil
}

// diff returns how far apart two 16-bit channel values are, in 8 bits.
func diff(a, b uint32) uint32 {
	a, b = a>>8, b>>8
	if a > b {
		return a - b
	}
	return b - a
}

// Golden compares got with the PNG file at path and fails the test if
// they do not match within tol (see Compare). With the environment
// variable UpdateEnv set to a non-empty value it writes got to path
// instead, making its directory if needed. A missing file fails the
// test with a hint to create it.
func Golden(tb testing.TB, got image.Image, path string, tol Tolerance) {
	tb.Helper()
	if os.Getenv(UpdateEnv) != "" {
		var buf bytes.Buffer
		if err := png.Encode(&buf, got); err != nil {
			tb.Fatalf("widgettest: golden %s: %v", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tb.Fatalf("widgettest: golden %s: %v", path, err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			tb.Fatalf("widgettest: golden %s: %v", path, err)
		}
		tb.Logf("widgettest: wrote golden %s", path)
		return
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		tb.Fatalf("widgettest: golden %s does not exist; run with %s=1 to create it", path, UpdateEnv)
	}
	if err != nil {
		tb.Fatalf("widgettest: golden %s: %v", path, err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		tb.Fatalf("widgettest: golden %s: %v", path, err)
	}
	if err := Compare(want, got, tol); err != nil {
		tb.Errorf("widgettest: golden %s: %v (run with %s=1 to accept the new image)", path, err, UpdateEnv)
	}
}
