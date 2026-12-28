//go:build linux && (amd64 || arm64)

package decode_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// openH264Component returns the component, or skips if it isn't installed.
func openH264Component(t testing.TB) decode.Component {
	t.Helper()
	cs := decode.Components()
	i := slices.IndexFunc(cs, func(c decode.Component) bool { return c.ID == "openh264" })
	if i < 0 {
		t.Fatal("no such component")
	}
	if err := cs[i].Check(); err != nil {
		if !errors.Is(err, decode.ErrUnsupported) || !strings.Contains(err.Error(), "install") && !strings.Contains(err.Error(), "too old") {
			t.Fatalf("Check: %v", err)
		}
		t.Skip(err)
	}
	return cs[i]
}

// What a component's licence asks for is there, and none is used unless the
// app says so.
func TestComponents(t *testing.T) {
	for _, c := range decode.Components() {
		if c.ID == "" || c.Name == "" || c.Credit == "" || !strings.Contains(c.License, c.Credit) || len(c.Codecs) == 0 {
			t.Errorf("%+v", c)
		}
	}
	if err := (decode.Component{}).Check(); !errors.Is(err, decode.ErrUnsupported) {
		t.Errorf("an empty one: %v", err)
	}
	c := openH264Component(t)
	f := load(t, clips[0])
	asked := ""
	for _, o := range []*decode.Options{nil, {}, {Allow: func(id string) bool { asked = id; return false }}, {OnlyHardware: true, Allow: func(string) bool { return true }}} {
		d, err := decode.Open(f.track, o)
		if err == nil {
			name := d.Info().Name
			d.Close()
			if strings.HasPrefix(name, c.Name) {
				t.Errorf("%+v uses it", o)
			}
			continue
		}
		if !errors.Is(err, decode.ErrUnsupported) {
			t.Error(err)
		}
		if o != nil && o.Allow != nil && !o.OnlyHardware && (asked != c.ID || !strings.Contains(err.Error(), "is not turned on")) {
			t.Errorf("asked for %q: %v", asked, err)
		}
	}
}

// TestOpenH264 decodes H.264 files with OpenH264 and compares with ffmpeg, which
// has to be there: those of package h264, or all MP4 files of the directory
// RADLIB_H264_DIR. ffmpeg invents times for MP4 files that it makes from bare
// streams, so there the order isn't checked by them.
func TestOpenH264(t *testing.T) {
	openH264Component(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := "../internal/h264/testdata"
	if d := os.Getenv("RADLIB_H264_DIR"); d != "" {
		dir = d
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.mp4"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no files: %v", err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) { compare(t, path) })
	}
}

func compare(t *testing.T, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := mp4.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Skip(err)
	}
	k := r.Tracks()[0]
	d, err := decode.Open(k, &decode.Options{OnlySoftware: true, Allow: func(string) bool { return true }})
	if err != nil {
		if !strings.Contains(err.Error(), "OpenH264 doesn't decode") {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	defer d.Close()
	var got [][]byte
	var last *video.Frame
	take := func(fs []*video.Frame) {
		for _, f := range fs {
			if err := f.Check(); err != nil {
				t.Fatal(err)
			}
			if last != nil && f.Time <= last.Time && os.Getenv("RADLIB_H264_DIR") == "" {
				t.Errorf("a frame at %v after one at %v", f.Time, last.Time)
			}
			last = f
			got = append(got, planes(f))
			f.Release()
		}
	}
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Track != k.ID {
			continue
		}
		fs, err := d.Decode(p)
		if err != nil {
			t.Errorf("packet at %v: %v", media.ToDuration(p.PTS, k.Timescale), err)
		}
		take(fs)
	}
	fs, err := d.Drain()
	if err != nil {
		t.Error(err)
	}
	take(fs)
	want, err := exec.Command("ffmpeg", "-v", "error", "-ignore_editlist", "1", "-i", path, "-map", "0:v:0", "-fps_mode", "passthrough", "-f", "rawvideo", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	wrong, worst := 0, math.Inf(1)
	for i, g := range got {
		if len(want) < len(g) {
			t.Fatalf("%d frames, ffmpeg has %d", len(got), i)
		}
		if p := psnr(g, want[:len(g)]); p < 100 {
			wrong++
			worst = min(worst, p)
		}
		want = want[len(g):]
	}
	if len(want) > 0 {
		t.Errorf("%d frames, ffmpeg has %d bytes more", len(got), len(want))
	}
	if wrong > 0 {
		t.Logf("%d of %d frames aren't exact, the worst has a PSNR of %.1f dB", wrong, len(got), worst)
	}
	if worst < 35 {
		t.Errorf("a frame with a PSNR of %.1f dB", worst)
	}
}

// planes returns the samples without padding.
func planes(f *video.Frame) []byte {
	var out []byte
	for i := range f.Format.Planes() {
		row, rows := f.Format.PlaneSize(i, f.Width, f.Height)
		for y := range rows {
			out = append(out, f.Planes[i][y*f.Stride[i]:][:row]...)
		}
	}
	return out
}

func psnr(a, b []byte) float64 {
	sum := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		sum += d * d
	}
	return 10 * math.Log10(255*255*float64(len(a))/float64(sum))
}
