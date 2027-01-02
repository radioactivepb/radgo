package meta

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/iptc"
	_ "git.radon.win/radon/radgo/radlib/image/webp"
	"git.radon.win/radon/radgo/radlib/image/xmp"
)

func read(t *testing.T, name string) (*Metadata, []byte) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Read(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m, b
}

// The "full" files carry the same EXIF, XMP, IPTC (not WebP) and ICC
// profile, written by exiftool (testdata/gen.py).
func TestFull(t *testing.T) {
	icc, _ := os.ReadFile("../icc/testdata/sRGB-v2-micro.icc")
	want := Summary{
		Title: "Lift bridge", Description: "XMP description", Keywords: []string{"bridge", "Duluth"},
		Creators: []string{"Jane Doe"}, Copyright: "© 2026 Jane Doe", Rating: 4,
		Taken: time.Date(2026, 7, 4, 20, 15, 0, 250e6, time.FixedZone("", -5*3600)), TakenZone: true,
		HasGPS: true, Latitude: 46.7867, Longitude: -92.1005, HasAltitude: true, Altitude: 183.5,
		Make: "Canon", Model: "EOS R6", Lens: "RF24-105mm F4 L IS USM",
		ExposureTime: 0.004, FNumber: 5.6, ISO: 400, FocalLength: 50, Orientation: 6,
	}
	for _, name := range []string{"full.jpg", "full.png", "full.tif", "full.webp"} {
		m, _ := read(t, name)
		checkSummary(t, name, m.Summary(), want)
		if !bytes.Equal(m.ICC, icc) {
			t.Errorf("%s: ICC profile %d bytes, want %d", name, len(m.ICC), len(icc))
		}
		d, err := m.ParseIPTC()
		if name == "full.webp" {
			if d != nil {
				t.Errorf("%s: IPTC found", name)
			}
		} else if err != nil || d == nil || d.Text(iptc.ObjectName) != "IPTC title" {
			t.Errorf("%s: IPTC %v %v", name, d, err)
		}
	}
	// JPEG XL made by cjxl of the JPEG, with packed metadata, and of the PNG
	// with --compress_boxes=0. Neither has IPTC or a profile outside of the
	// picture.
	for _, name := range []string{"full.jxl", "plain.jxl"} {
		m, b := read(t, name)
		if m.Format != "jxl" {
			t.Errorf("%s: format %q", name, m.Format)
		}
		checkSummary(t, name, m.Summary(), want)
		for i := range b {
			ReadBytes(b[:i])
		}
	}
	if m, err := ReadBytes([]byte("\xff\x0a\x00")); err != nil || m.Format != "jxl" || m.EXIF != nil {
		t.Errorf("JPEG XL without boxes: %+v, %v", m, err)
	}
}

func checkSummary(t *testing.T, name string, got, want Summary) {
	t.Helper()
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-4 }
	if !got.Taken.Equal(want.Taken) || got.TakenZone != want.TakenZone {
		t.Errorf("%s: Taken %v (zone %v), want %v", name, got.Taken, got.TakenZone, want.Taken)
	}
	if !near(got.Latitude, want.Latitude) || !near(got.Longitude, want.Longitude) || !near(got.Altitude, want.Altitude) ||
		!near(got.ExposureTime, want.ExposureTime) || !near(got.FNumber, want.FNumber) || !near(got.FocalLength, want.FocalLength) {
		t.Errorf("%s: numbers %+v", name, got)
	}
	got.Taken, want.Taken = time.Time{}, time.Time{}
	got.Latitude, got.Longitude, got.Altitude = want.Latitude, want.Longitude, want.Altitude
	got.ExposureTime, got.FNumber, got.FocalLength = want.ExposureTime, want.FNumber, want.FocalLength
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
	}
}

func TestOtherFormats(t *testing.T) {
	m, _ := read(t, "full.gif")
	s := m.Summary()
	if m.Format != "gif" || s.Title != "Lift bridge" || s.Rating != 4 || !reflect.DeepEqual(s.Keywords, []string{"bridge"}) {
		t.Errorf("gif: %+v", s)
	}
	m, _ = read(t, "iptc.jpg")
	s = m.Summary()
	if s.Title != "IPTC title" || !reflect.DeepEqual(s.Keywords, []string{"iptc"}) || !reflect.DeepEqual(s.Creators, []string{"Iptc Byline"}) {
		t.Errorf("iptc only: %+v", s)
	}
	// An AVIF from libavif's tests, with EXIF and XMP items.
	m, _ = read(t, "heif.avif")
	s = m.Summary()
	if m.Format != "heif" || s.Make != "Google" || s.Model != "Pixel 4a" || s.Lens != "Pixel 4a back camera 4.38mm f/1.73" ||
		!s.Taken.Equal(time.Date(2022, 8, 22, 20, 30, 46, 23e6, time.FixedZone("", 2*3600))) {
		t.Errorf("avif: %+v", s)
	}
	if p, err := m.ParseXMP(); err != nil || p.Text(xmp.NsXMP, "CreatorTool") != "GIMP 2.10" {
		t.Errorf("avif XMP: %v", err)
	}
	if _, err := Read(strings.NewReader("not an image")); err != ErrFormat {
		t.Errorf("unknown format: %v", err)
	}
}

// decodes reports whether the image data is intact.
func decodes(t *testing.T, name string, b []byte) {
	t.Helper()
	if _, _, err := image.Decode(bytes.NewReader(b)); err != nil {
		t.Errorf("%s: rewritten file does not decode: %v", name, err)
	}
	if _, err := exec.LookPath("exiftool"); err == nil {
		cmd := exec.Command("exiftool", "-validate", "-warning", "-error", "-a", "-")
		cmd.Stdin = bytes.NewReader(b)
		out, _ := cmd.Output()
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "Validate") {
				continue
			}
			if strings.Contains(line, "Error") || (strings.Contains(line, "Warning") && !strings.Contains(line, "Missing required") && !strings.Contains(line, "IPTC in PNG") && !strings.Contains(line, "Non-standard")) {
				t.Errorf("%s: exiftool: %s", name, line)
			}
		}
	}
}

func TestStrip(t *testing.T) {
	for _, name := range []string{"full.jpg", "full.png", "full.webp"} {
		m0, b := read(t, name)
		var out bytes.Buffer
		if err := Strip(&out, bytes.NewReader(b)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, err := ReadBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		s := m.Summary()
		if m.XMP != nil || m.IPTC != nil || s.Make != "" || s.HasGPS || s.Orientation != 6 || !bytes.Equal(m.ICC, m0.ICC) {
			t.Errorf("%s: after Strip: %+v xmp=%d iptc=%d", name, s, len(m.XMP), len(m.IPTC))
		}
		if out.Len() >= len(b) {
			t.Errorf("%s: not smaller", name)
		}
		decodes(t, name, out.Bytes())
	}
}

func TestRewrite(t *testing.T) {
	p := &xmp.Packet{}
	p.Set(xmp.NsDC, "title", xmp.LangAltValue("New title"))
	d := &iptc.Data{}
	d.Set(iptc.Keywords, "new")
	icc, _ := os.ReadFile("../icc/testdata/scRGB-v2.icc")
	for _, name := range []string{"full.jpg", "full.png", "full.webp", "iptc.jpg"} {
		_, b := read(t, name)
		e := Edit{XMP: p.Marshal(), IPTC: d.Encode(), ICC: icc, Remove: EXIFBlock}
		if name == "full.webp" {
			e.IPTC = nil
		}
		var out bytes.Buffer
		if err := Rewrite(&out, bytes.NewReader(b), e); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, err := ReadBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		s := m.Summary()
		if s.Title != "New title" || m.EXIF != nil || !bytes.Equal(m.ICC, icc) {
			t.Errorf("%s: after Rewrite: %+v", name, s)
		}
		if e.IPTC != nil && !reflect.DeepEqual(s.Keywords, []string(nil)) {
			// XMP has no keywords, so IPTC's show.
			if !reflect.DeepEqual(s.Keywords, []string{"new"}) {
				t.Errorf("%s: keywords %v", name, s.Keywords)
			}
		}
		decodes(t, name, out.Bytes())
	}
	// A simple WebP gains a VP8X header.
	_, b := read(t, "full.webp")
	var plain bytes.Buffer
	Rewrite(&plain, bytes.NewReader(b), Edit{Remove: EXIFBlock | XMPBlock | ICCBlock})
	var out bytes.Buffer
	if err := Rewrite(&out, bytes.NewReader(plain.Bytes()), Edit{EXIF: OrientationEXIF(3)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := ReadBytes(out.Bytes()); m.Summary().Orientation != 3 {
		t.Error("WebP EXIF not added")
	}
	decodes(t, "webp+exif", out.Bytes())
	if err := Rewrite(&out, bytes.NewReader(b), Edit{IPTC: d.Encode()}); err == nil {
		t.Error("IPTC into WebP accepted")
	}
	_, tif := read(t, "full.tif")
	if err := Rewrite(&out, bytes.NewReader(tif), Edit{}); err != ErrUnsupported {
		t.Errorf("TIFF rewrite: %v", err)
	}
}

func FuzzRead(f *testing.F) {
	for _, n := range []string{"full.jpg", "full.png", "full.webp", "full.tif", "full.gif", "heif.avif", "full.jxl"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := ReadBytes(b)
		if err != nil {
			return
		}
		m.Summary()
		var out bytes.Buffer
		if Strip(&out, bytes.NewReader(b)) != nil {
			return
		}
		// Stripping keeps the image data: what decoded still decodes.
		if _, _, err := image.Decode(bytes.NewReader(b)); err == nil {
			if _, _, err := image.Decode(bytes.NewReader(out.Bytes())); err != nil {
				t.Fatalf("stripped image no longer decodes: %v", err)
			}
		}
	})
}
