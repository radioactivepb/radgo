//go:build darwin && !ios

package screenshot

// Live tests: the package against system_profiler and screencapture(1).
// With RADLIB_SCREENSHOT_LIVE=1 only. Nothing here asks for the screen
// recording permission: without it nothing is captured.

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func liveGate(t *testing.T) {
	t.Helper()
	if os.Getenv("RADLIB_SCREENSHOT_LIVE") != "1" {
		t.Skip("set RADLIB_SCREENSHOT_LIVE=1 on a Mac with a desktop")
	}
}

// liveRun runs a system tool. A tool that is missing or refuses is
// logged and reported as false.
func liveRun(t *testing.T, name string, args ...string) ([]byte, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Logf("not compared: %s %q: %v: %s", name, args, err, stderr.String())
		return nil, false
	}
	return out, true
}

// livePair reads "1512 x 982", with anything after it.
func livePair(s string) (w, h int, ok bool) {
	f := strings.Fields(s)
	if len(f) < 3 || f[1] != "x" {
		return 0, 0, false
	}
	w, err := strconv.Atoi(f[0])
	h, err2 := strconv.Atoi(f[2])
	return w, h, err == nil && err2 == nil
}

func liveMonitors(t *testing.T) []Monitor {
	t.Helper()
	ms, err := Monitors(context.Background())
	if err != nil || len(ms) == 0 {
		t.Fatalf("Monitors = %v, %v", ms, err)
	}
	t.Logf("Monitors: %+v", ms)
	return ms
}

func TestLiveScreenshotMonitors(t *testing.T) {
	liveGate(t)
	ms := liveMonitors(t)
	out, ok := liveRun(t, "/usr/sbin/system_profiler", "-json", "SPDisplaysDataType")
	if !ok {
		return
	}
	var sp struct {
		Cards []struct {
			Displays []struct {
				ID         string `json:"_spdisplays_displayID"`
				Pixels     string `json:"_spdisplays_pixels"`
				Resolution string `json:"_spdisplays_resolution"`
				Main       string `json:"spdisplays_main"`
				Mirror     string `json:"spdisplays_mirror"`
			} `json:"spdisplays_ndrvs"`
		} `json:"SPDisplaysDataType"`
	}
	if err := json.Unmarshal(out, &sp); err != nil {
		t.Logf("not compared: system_profiler's JSON: %v", err)
		return
	}
	byName := map[string]Monitor{}
	for _, m := range ms {
		byName[m.Name] = m
	}
	for _, c := range sp.Cards {
		for _, d := range c.Displays {
			t.Logf("system_profiler: %+v", d)
			m, has := byName[d.ID]
			if !has {
				if d.Mirror != "spdisplays_on" {
					t.Logf("not compared: no monitor named %q", d.ID)
				}
				continue
			}
			if w, h, ok := livePair(d.Resolution); ok && (m.Bounds.Dx() != w || m.Bounds.Dy() != h) {
				t.Errorf("monitor %s is %dx%d points, system_profiler says %q", d.ID, m.Bounds.Dx(), m.Bounds.Dy(), d.Resolution)
			}
			// The pixels are those drawn into where they are a whole
			// multiple of the points; a scaled mode may name the panel's.
			pw, _, ok := livePair(d.Pixels)
			rw, _, ok2 := livePair(d.Resolution)
			if ok && ok2 && rw > 0 && pw%rw == 0 && m.Scale != float64(pw/rw) {
				t.Errorf("monitor %s: Scale %v, system_profiler: %q pixels for %q", d.ID, m.Scale, d.Pixels, d.Resolution)
			}
			if m.Primary != (d.Main == "spdisplays_yes") {
				t.Errorf("monitor %s: Primary %v, system_profiler says main %q", d.ID, m.Primary, d.Main)
			}
		}
	}
}

func TestLiveScreenshotCapture(t *testing.T) {
	liveGate(t)
	ms := liveMonitors(t)
	if !HasPermission() {
		t.Skip("screen recording is not allowed: nothing is captured")
	}
	// From macOS 15 a capture that is allowed can still show the alert
	// about bypassing the window picker.
	v, err := syscall.Sysctl("kern.osproductversion")
	major, _, _ := strings.Cut(v, ".")
	if n, aerr := strconv.Atoi(major); (err != nil || aerr != nil || n >= 15) && os.Getenv("RADLIB_SCREENSHOT_CAPTURE") != "1" {
		t.Skipf("macOS %s may show an alert on a capture: set RADLIB_SCREENSHOT_CAPTURE=1 with someone at the Mac", v)
	}
	ctx := context.Background()
	var all image.Rectangle
	scale := 1.0
	primary := ms[0]
	for _, m := range ms {
		all = all.Union(m.Bounds)
		scale = max(scale, m.Scale)
		if m.Primary {
			primary = m
		}
	}
	shot, err := Screen(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Screen: %v at scale %v, image %v", shot.Bounds, shot.Scale, shot.Image.Rect)
	if shot.Bounds != all {
		t.Errorf("Screen covers %v, the monitors %v", shot.Bounds, all)
	}
	if w, h := int(float64(all.Dx())*scale+0.5), int(float64(all.Dy())*scale+0.5); shot.Image.Rect.Dx() != w || shot.Image.Rect.Dy() != h {
		t.Errorf("Screen's image is %v, want %dx%d", shot.Image.Rect, w, h)
	}

	// The main display's size as screencapture(1) captures it.
	file := filepath.Join(t.TempDir(), "main.png")
	if _, ok := liveRun(t, screencapturePath, "-x", "-t", "png", "-m", file); ok {
		data, err := os.ReadFile(file)
		os.Remove(file)
		if err != nil {
			t.Logf("not compared: screencapture wrote nothing: %v", err)
		} else if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Error(err)
		} else {
			main, err := Area(ctx, primary.Bounds, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("main display: Area %v, screencapture %dx%d", main.Image.Rect, cfg.Width, cfg.Height)
			if main.Image.Rect.Dx() != cfg.Width || main.Image.Rect.Dy() != cfg.Height {
				t.Errorf("Area of the main display is %v, screencapture's picture %dx%d", main.Image.Rect, cfg.Width, cfg.Height)
			}
		}
	}

	// The left of the menu bar, which keeps still, taken by
	// CoreGraphics and by screencapture(1): the same colours.
	r := image.Rect(0, 0, 200, 20).Add(primary.Bounds.Min)
	direct, err := Area(ctx, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	forceScreencapture = true
	defer func() { forceScreencapture = false }()
	tool, err := Area(ctx, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if direct.Image.Rect != tool.Image.Rect {
		t.Fatalf("CoreGraphics %v, screencapture %v", direct.Image.Rect, tool.Image.Rect)
	}
	far := 0
	for i := 0; i < len(direct.Image.Pix); i += 4 {
		a, b := direct.Image.Pix[i:i+3], tool.Image.Pix[i:i+3]
		for c := range 3 {
			if d := int(a[c]) - int(b[c]); d < -8 || d > 8 {
				far++
				break
			}
		}
	}
	n := len(direct.Image.Pix) / 4
	t.Logf("menu bar: %d of %d pixels differ between CoreGraphics and screencapture", far, n)
	if far > n/10 {
		t.Errorf("%d of %d pixels differ between CoreGraphics and screencapture", far, n)
	}
}

// livePNG is an 8 by 8 PNG of one colour, tagged with the colour profile
// if it is not nil.
func livePNG(t *testing.T, c color.RGBA, profile []byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if profile == nil {
		return b.Bytes()
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(profile)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	body := append([]byte("iCCPicc\x00\x00"), z.Bytes()...) // type, name, method
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)-4))
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(body))
	// After the signature (8 bytes) and IHDR (25).
	out := append([]byte{}, b.Bytes()[:33]...)
	out = append(out, chunk...)
	return append(out, b.Bytes()[33:]...)
}

// What screencapture(1) writes carries the display's profile; the
// picture comes out in sRGB. It needs no permission: the picture is the
// test's own.
func TestLiveScreenshotColorProfile(t *testing.T) {
	liveGate(t)
	p3, err := os.ReadFile("/System/Library/ColorSync/Profiles/Display P3.icc")
	if err != nil {
		t.Skip("no Display P3 profile:", err)
	}
	// sRGB's red, in Display P3's numbers.
	red := color.RGBA{234, 51, 35, 255}
	for _, c := range []struct {
		name    string
		profile []byte
		want    color.RGBA
	}{
		{"Display P3", p3, color.RGBA{255, 0, 0, 255}},
		{"no profile", nil, red},
	} {
		img, err := decodeSRGB(livePNG(t, red, c.profile), 128)
		if err != nil {
			t.Fatal(c.name, err)
		}
		got := img.RGBAAt(4, 4)
		t.Logf("%s: %v became %v", c.name, red, got)
		near := func(a, b uint8) bool { return int(a)-int(b) <= 6 && int(b)-int(a) <= 6 }
		if img.Rect != image.Rect(0, 0, 8, 8) || !near(got.R, c.want.R) || !near(got.G, c.want.G) || !near(got.B, c.want.B) || got.A != 255 {
			t.Errorf("%s: %v %v, want %v", c.name, img.Rect, got, c.want)
		}
	}
}
