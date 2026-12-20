package avif

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestReference compares decoded pixels with libavif. RADLIB_AVIF_REF names
// the testdata/avifh.c harness built against libavif with -DAVIF_LIBYUV=OFF
// (so it uses the converter this package ports), and RADLIB_AVIF_DIR a
// directory of .avif files, such as libavif's tests/data.
func TestReference(t *testing.T) {
	ref, dir := os.Getenv("RADLIB_AVIF_REF"), os.Getenv("RADLIB_AVIF_DIR")
	if ref == "" || dir == "" {
		t.Skip("RADLIB_AVIF_REF and RADLIB_AVIF_DIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.avif"))
	tmp := t.TempDir()
	for _, f := range files {
		compareWithRef(t, ref, f, tmp)
	}
}

// compareWithRef decodes file f with this package and with the harness
// and compares every frame. Transforms are not applied (libavif leaves
// them to the caller).
func compareWithRef(t *testing.T, ref, f, tmp string) {
	t.Helper()
	name := filepath.Base(f)
	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	d := &Decoder{IgnoreTransforms: true}
	in, perr := d.Parse(data)
	depth := "8"
	if perr == nil && in.BitDepth > 8 && !in.Animated {
		depth = "16"
	}
	prefix := filepath.Join(tmp, strings.TrimSuffix(name, ".avif"))
	out, _ := exec.Command(ref, f, prefix, depth, "nostrict").Output()
	var frames []string
	refErr, refInfo := "", ""
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "frame "):
			frames = append(frames, l)
		case strings.HasPrefix(l, "info "):
			refInfo = l
		case strings.HasPrefix(l, "error"):
			refErr = l
		}
	}
	var imgs []image.Image
	var durs []time.Duration
	var derr error
	if perr == nil && in.Animated {
		a, _, err := d.DecodeAll(data)
		derr = err
		if err == nil {
			for _, fr := range a.Frames {
				imgs = append(imgs, fr.Image)
				durs = append(durs, fr.Duration)
			}
		}
	} else {
		img, _, err := d.DecodeImage(data)
		derr = err
		if err == nil {
			imgs = append(imgs, img)
		}
	}
	if derr == nil && perr != nil {
		derr = perr
	}
	switch {
	case derr != nil && len(frames) == 0:
		t.Logf("%s: both fail: ours %v; libavif %s", name, derr, refErr)
		return
	case derr != nil && refErr != "":
		t.Logf("%s: both fail: ours %v; libavif %s after %d frames", name, derr, refErr, len(frames))
		return
	case derr != nil:
		t.Errorf("%s: we fail (%v), libavif decodes %d frames (%s)", name, derr, len(frames), refErr)
		return
	case len(frames) == 0:
		t.Logf("%s: libavif fails (%s), we decode", name, refErr)
		return
	}
	if refErr != "" {
		t.Errorf("%s: libavif: %s after %d frames; we decode %d", name, refErr, len(frames), len(imgs))
	}
	n := min(len(frames), len(imgs))
	if len(frames) != len(imgs) && refErr == "" {
		t.Errorf("%s: %d frames, libavif %d", name, len(imgs), len(frames))
	}
	if in.Animated {
		var rep int
		fmt.Sscanf(strings.TrimPrefix(refInfo, "info "), "count %d rep %d", new(int), &rep)
		want := rep + 1
		if rep < 0 {
			want = 0
		}
		if in.LoopCount != want {
			t.Errorf("%s: LoopCount %d, libavif repetitionCount %d", name, in.LoopCount, rep)
		}
	}
	bad := 0
	for k := 0; k < n; k++ {
		var ms int
		fmt.Sscanf(strings.Fields(frames[k])[7], "%d", &ms)
		if durs != nil && durs[k].Round(time.Millisecond) != time.Duration(ms)*time.Millisecond {
			t.Errorf("%s frame %d: duration %v, libavif %dms", name, k, durs[k], ms)
		}
		want, err := os.ReadFile(prefix + "." + itoa(k) + ".rgba")
		if err != nil {
			t.Fatal(err)
		}
		got := rawRGBA(imgs[k])
		if len(got) != len(want) {
			t.Errorf("%s frame %d: size %d bytes, want %d (%s)", name, k, len(got), len(want), frames[k])
			bad++
			continue
		}
		diff, maxd := 0, 0
		for i := range got {
			if got[i] != want[i] {
				diff++
				dd := int(got[i]) - int(want[i])
				if dd < 0 {
					dd = -dd
				}
				maxd = max(maxd, dd)
			}
		}
		if diff > 0 {
			t.Errorf("%s frame %d: %d of %d bytes differ (max %d) %s", name, k, diff, len(got), maxd, frames[k])
			bad++
		}
	}
	if bad == 0 {
		t.Logf("%s: %d frames match", name, n)
	}
}

// rawRGBA returns the image as libavif lays out RGBA: 8-bit, or 16-bit
// little endian.
func rawRGBA(img image.Image) []byte {
	switch m := img.(type) {
	case *image.NRGBA:
		return m.Pix
	case *image.NRGBA64:
		out := make([]byte, len(m.Pix))
		for i := 0; i < len(m.Pix); i += 2 {
			out[i], out[i+1] = m.Pix[i+1], m.Pix[i]
		}
		return out
	}
	return nil
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}
