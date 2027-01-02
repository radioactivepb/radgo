//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// These tests are for computers whose cards decode video. testdata/kit.sh
// packs them with their clips, so that such a computer needs no Go, no ffmpeg
// and no compiler. They open no window.

// cardPaths are the clips that are large enough for every card. The smaller
// ones of hwtest.Paths are tried too.
var cardPaths = []string{
	"testdata/cards/big-h264.mp4", "testdata/cards/big-mbaff.mp4", "testdata/cards/big-h265.mp4", "testdata/cards/big-h265-10.mp4",
	"testdata/cards/big-vp9.mp4", "testdata/cards/big-vp9-10.mp4", "testdata/cards/big-av1.mp4", "testdata/cards/big-av1-10.mp4",
	"testdata/cards/4k-h264.mp4", "testdata/cards/4k-h265-10.mp4", "testdata/cards/4k-vp9.mp4", "testdata/cards/4k-av1.mp4",
}

const sumsPath = "testdata/sums.txt"

// wrongSum is what ffmpeg 6.1 makes of the 14th frame of h265's opengop.mp4. It
// has a few samples off by one from there to the next key frame; ffmpeg 9.1 and
// libde265 agree on others.
const wrongSum = "99545184"

// TestSums checks testdata/sums.txt, the start of the MD5 of each frame that
// ffmpeg makes of the clips.
func TestSums(t *testing.T) {
	var out bytes.Buffer
	for _, p := range slices.Concat(cardPaths, hwtest.Paths) {
		c := hwtest.Load(t, p, new(bytes.Buffer), follow)
		if p == "../h265/testdata/opengop.mp4" && c.Sums[13][:8] == wrongSum {
			b, err := os.ReadFile(sumsPath)
			if err != nil {
				t.Fatal(err)
			}
			_, l, _ := strings.Cut(string(b), p)
			l, _, _ = strings.Cut(l, "\n")
			fmt.Fprintln(&out, p+l)
			continue
		}
		fmt.Fprint(&out, p)
		for _, s := range c.Sums {
			fmt.Fprint(&out, " ", s[:8])
		}
		fmt.Fprintln(&out)
	}
	if *update {
		if err := os.WriteFile(sumsPath, out.Bytes(), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(sumsPath); err != nil || !bytes.Equal(b, out.Bytes()) {
		t.Errorf("%s isn't what ffmpeg gives; go test -run TestSums . -args -update makes it (%v)", sumsPath, err)
	}
}

// cardClips reads the clips with the sums of sums.txt.
func cardClips(t *testing.T) []*clip {
	t.Helper()
	b, err := os.ReadFile(sumsPath)
	if err != nil {
		t.Fatal(err)
	}
	var clips []*clip
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		c := hwtest.Load(t, f[0], nil, follow)
		c.Sums = f[1:]
		if len(c.Sums) != len(c.Shown) {
			t.Fatalf("%s: %d sums, %d frames", f[0], len(c.Sums), len(c.Shown))
		}
		clips = append(clips, c)
	}
	return clips
}

// cards returns the names of the cards that decode video, and prints what
// each can do.
func cards(t *testing.T) []string {
	t.Helper()
	d := &Decoder{o: Options{Log: func(s string) { t.Log("driver:", s) }}}
	defer d.Close()
	if err := d.start(); err != nil {
		hwtest.Missing(t, err.Error())
	}
	if !d.vk.GetPhysicalDeviceVideoCapabilitiesKHR.Found() {
		hwtest.Missing(t, "no driver has VK_KHR_video_queue")
	}
	b := d.b
	b.Reset()
	np, n := chelper.New[uint32](b)
	*n = maxDevices
	lp, list := chelper.Slice[uint64](b, maxDevices)
	b.Call(d.vk.EnumeratePhysicalDevices, d.instance, uint64(np), uint64(lp)).Check()
	if err := d.run(0); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, phys := range slices.Clone(list[:min(*n, maxDevices)]) {
		can := false
		var g *gpu
		for i, op := range []uint32{opH264, opH265, opVP9, opAV1} {
			var err error
			if g, err = d.look(phys, op); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				t.Logf("card %s, driver %s", g.name, g.driverInfo)
			}
			if g.why != nil {
				t.Logf("  %s: %v", codecName(op), g.why)
				continue
			}
			t.Logf("  %s: queue family %d (copies: %v, says how a decode went: %v), the family to copy on otherwise: %d", codecName(op), g.decode, g.copies, g.status, g.copier)
			for _, s := range profiles(op) {
				c, err := d.capabilities(g, &s)
				if err != nil {
					t.Logf("    %v: %v", &s, err)
					continue
				}
				can = true
				t.Logf("    %v: %v to %v, %d slots, %d references, own images %v, shows the references %v, grain %v, aligned to %d and %d bytes and %v pixels",
					&s, c.min, c.max, c.slots, c.refs, c.separate, c.coincide, c.grain, c.offsetAlign, c.sizeAlign, c.granularity)
			}
		}
		if can && !slices.Contains(names, g.name) {
			names = append(names, g.name)
		}
	}
	if len(names) == 0 {
		hwtest.Missing(t, "no card decodes video")
	}
	return names
}

// profiles are those that people have files of.
func profiles(op uint32) []stream {
	s := stream{op: op, chroma: chroma420, bits: 8, size: image.Pt(1280, 720)}
	ten := s
	ten.bits = 10
	third := s
	switch op {
	case opH264:
		s.profile, third.profile, ten.profile = 100, 100, 110
		third.interlaced = true
	case opH265:
		s.profile, ten.profile = 1, 2
		return []stream{s, ten}
	case opVP9:
		ten.profile = 2
		return []stream{s, ten}
	case opAV1:
		third.grain = true
	}
	return []stream{s, third, ten}
}

// TestCards decodes the clips on each card, in each way that the decoder has,
// and compares every frame with ffmpeg's.
func TestCards(t *testing.T) {
	names := cards(t)
	tryCards(t, names, cardClips(t))
}

// The same over the fake with some of the clips, to try the test itself.
func TestCardsFake(t *testing.T) {
	f := newFake(t)
	f.use(t, false, "VK_FAKE_CAPS=3")
	clips := slices.DeleteFunc(cardClips(t), func(c *clip) bool {
		return c.Track.Codec == media.CodecH265 || c.Track.Codec == media.CodecAV1 || !slices.ContainsFunc(f.clips, func(o *clip) bool { return o.Name == c.Name && o.Track.Codec == c.Track.Codec })
	})
	tryCards(t, cards(t), clips)
}

func tryCards(t *testing.T, names []string, clips []*clip) {
	for _, name := range names {
		for _, w := range []struct {
			name string
			o    Options
		}{{"plain", Options{}}, {"distinct", Options{Distinct: true}}, {"copy queue", Options{CopyQueue: true}}, {"no import", Options{NoImport: true}}} {
			t.Run(name+"/"+w.name, func(t *testing.T) {
				good := 0
				for _, c := range clips {
					t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
						o := w.o
						o.Name = name
						o.Log = func(s string) { fmt.Println("driver:", s) } // it may come after the test
						d, err := Open(c.Track, o)
						if err == nil {
							defer d.Close()
							err = compare(t, d, c)
						}
						if errors.Is(err, ErrUnsupported) {
							t.Skip(err)
						}
						if err != nil {
							t.Fatal(err)
						}
						if !t.Failed() {
							good++
						}
					})
				}
				t.Logf("%s, %s: %d of %d clips were decoded right", name, w.name, good, len(clips))
				if good == 0 {
					t.Error("not one clip")
				}
			})
		}
	}
}

// compare decodes a clip and names the frames that aren't ffmpeg's.
func compare(t *testing.T, d *Decoder, c *clip) error {
	n := 0
	var wrong []int
	take := func(frames []*video.Frame, err error) error {
		for _, f := range frames {
			if n < len(c.Sums) {
				if got := hwtest.Sum(t, f)[:8]; got != c.Sums[n] {
					if len(wrong) == 0 {
						t.Logf("first mismatch at output %d: got %s, want %s", n, got, c.Sums[n])
						if other := slices.Index(c.Sums, got); other >= 0 {
							t.Logf("matches the checksum of output %d", other)
						}
						reportPlanes(t, c, n, f)
					}
					wrong = append(wrong, n)
				}
				if at := media.ToDuration(c.Shown[n].PTS, c.Track.Timescale); f.Time != at {
					t.Errorf("frame %d has the time %v, not %v", n, f.Time, at)
				}
			}
			n++
			f.Release()
		}
		return err
	}
	for i, p := range c.Packets {
		if err := take(d.Decode(p)); err != nil {
			return fmt.Errorf("packet %d: %w", i, err)
		}
	}
	if err := take(d.Drain()); err != nil {
		return err
	}
	if n != len(c.Sums) {
		t.Errorf("%d frames, not %d", n, len(c.Sums))
	}
	switch {
	case len(wrong) == 0:
	case d.s.caps.grain:
		// Decoders may make the grain in a way of their own.
		t.Logf("NOTE: the card's film grain isn't ffmpeg's in %d of %d frames", len(wrong), n)
	default:
		t.Errorf("wrong frames: %v of %d", wrong, n)
	}
	return nil
}

// TestCardSpeed prints how fast each card gives out frames in memory, and how
// long Decode holds up its caller.
func TestCardSpeed(t *testing.T) {
	for _, name := range cards(t) {
		for _, path := range cardPaths {
			c := hwtest.Load(t, path, nil, follow)
			start := time.Now()
			d, err := Open(c.Track, Options{Name: name})
			if err != nil {
				t.Logf("%s, %s: %v", name, filepath.Base(path), err)
				continue
			}
			opened := time.Since(start)
			var calls []time.Duration
			frames := 0
			take := func(f []*video.Frame, err error) {
				if err != nil {
					t.Fatalf("%s, %s: %v", name, path, err)
				}
				frames += len(f)
				for _, f := range f {
					f.Release()
				}
			}
			start = time.Now()
			for time.Since(start) < 2*time.Second {
				for _, p := range c.Packets {
					at := time.Now()
					take(d.Decode(p))
					calls = append(calls, time.Since(at))
				}
				take(d.Drain())
			}
			took := time.Since(start)
			slices.Sort(calls)
			t.Logf("%s, %s: %.0f frames a second; opened in %v; a call of Decode takes %v, one in a hundred over %v",
				name, filepath.Base(path), float64(frames)/took.Seconds(), opened.Round(time.Millisecond),
				calls[len(calls)/2].Round(time.Microsecond), calls[len(calls)*99/100].Round(time.Microsecond))
			d.Close()
		}
	}
}
