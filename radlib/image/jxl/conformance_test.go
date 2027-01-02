package jxl

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestConformance compares with the reference pictures of the conformance suite
// of JPEG XL (github.com/libjxl/conformance), whose testcases folder
// RADLIB_JXL_CONFORMANCE names.
func TestConformance(t *testing.T) {
	dir := os.Getenv("RADLIB_JXL_CONFORMANCE")
	if dir == "" {
		t.Skip("RADLIB_JXL_CONFORMANCE is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "input.jxl"))
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for _, file := range files {
		dir := filepath.Dir(file)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var want struct {
				Frames []struct {
					RMS  float64 `json:"rms_error"`
					Peak float64 `json:"peak_error"`
				}
			}
			text, err := os.ReadFile(filepath.Join(dir, "test.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(text, &want); err != nil {
				t.Fatal(err)
			}
			ref, err := readNPY(filepath.Join(dir, "reference_image.npy"))
			if err != nil {
				t.Fatal(err)
			}
			defer ref.f.Close()
			if err := compareReference(t, data, ref, func(i int, rms, peak float64) {
				if w := want.Frames[i]; rms > w.RMS || peak > w.Peak {
					t.Errorf("frame %d: rms %.3g (limit %.3g), peak %.3g (limit %.3g)", i, rms, w.RMS, peak, w.Peak)
				}
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type npy struct {
	f                      *os.File
	frames, h, w, channels int
}

func readNPY(name string) (*npy, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 10)
	f.Read(head)
	text := make([]byte, binary.LittleEndian.Uint16(head[8:]))
	f.Read(text)
	n := &npy{f: f}
	m := regexp.MustCompile(`'<f4'.*\((.*)\)`).FindSubmatch(text)
	if m == nil {
		return nil, fmt.Errorf("npy header %q", text)
	}
	_, err = fmt.Sscanf(string(m[1]), "%d, %d, %d, %d", &n.frames, &n.h, &n.w, &n.channels)
	return n, err
}

func compareReference(t *testing.T, data []byte, ref *npy, report func(i int, rms, peak float64)) (err error) {
	defer catch(&err)
	_, h, r := open(data)
	d := newDecoder(h, r, 1<<28, 1<<30)
	buf := make([]byte, ref.w*ref.h*ref.channels*4)
	for i := range ref.frames {
		if _, err := ref.f.Read(buf); err != nil {
			return err
		}
		p, f := d.next()
		if h.orientation == 1 && (p.w != ref.w || p.h != ref.h) {
			t.Fatalf("size %d x %d, want %d x %d", p.w, p.h, ref.w, ref.h)
		}
		planes := p.color[:h.colors()]
		planes = append(planes[:len(planes):len(planes)], p.extra...)
		if len(planes) != ref.channels {
			t.Fatalf("%d channels, want %d", len(planes), ref.channels)
		}
		_, _, s := turned(h.orientation, p.w, p.h, 1)
		if h.orientation > 4 {
			if p.w != ref.h {
				t.Fatal("size")
			}
		}
		if h.xyb && h.color.icc {
			// The reference has linear light where the profile can't be used.
			for c := range planes[:h.colors()] {
				for i, v := range planes[c].pix {
					w := float64(abs(v))
					if w > 0.04045 {
						w = math.Pow((w+0.055)/1.055, 2.4)
					} else {
						w /= 12.92
					}
					planes[c].pix[i] = float32(math.Copysign(w, float64(v)))
				}
			}
		}
		rmsWorst, peak := 0., 0.
		for c := range planes {
			sum, high := 0., 0.
			for y := range p.h {
				for x, v := range planes[c].row(y) {
					at := (s.at+y*s.y+x*s.x)*ref.channels + c
					w := math.Float32frombits(binary.LittleEndian.Uint32(buf[4*at:]))
					e := math.Abs(float64(v) - float64(w))
					sum += e * e
					high = max(high, e)
				}
			}
			rmsWorst = max(rmsWorst, math.Sqrt(sum/float64(p.w*p.h)))
			peak = max(peak, high)
			if testing.Verbose() && ref.frames == 1 {
				t.Logf("channel %d: rms %.3g, peak %.3g", c, math.Sqrt(sum/float64(p.w*p.h)), high)
			}
		}
		report(i, rmsWorst, peak)
		if f.last != (i == ref.frames-1) {
			t.Fatalf("frame %d is last: %v", i, f.last)
		}
	}
	return nil
}
