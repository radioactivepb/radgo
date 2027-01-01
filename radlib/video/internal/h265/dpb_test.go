package h265

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// caller does with a decoder's answers what Picture says a caller does, and
// checks that the slots hold what they should.
type caller struct {
	t     testing.TB
	slots [DPBSize]struct {
		full bool
		poc  int32
		seq  int // of the coded video sequence
	}
	seq     int
	decoded []int32
	shown   []int32
	pts     []int64
}

func (c *caller) take(out []Output) {
	for _, o := range out {
		s := &c.slots[o.Slot]
		if !s.full || s.poc != o.POC {
			c.t.Fatalf("output of POC %d from slot %d, which holds %+v", o.POC, o.Slot, *s)
		}
		c.shown = append(c.shown, o.POC)
		c.pts = append(c.pts, o.Packet.PTS)
	}
}

func (c *caller) picture(p Picture) {
	t := c.t
	c.take(p.Before)
	for _, m := range p.Made {
		c.slots[m.Slot].full, c.slots[m.Slot].poc = true, m.POC
	}
	if p.Slot >= p.SPS.DPBSize() {
		t.Fatalf("slot %d with a buffer of %d", p.Slot, p.SPS.DPBSize())
	}
	lists := []struct {
		refs []Ref
		info [MaxCurrRefs]uint8
	}{{p.StCurrBefore, p.Info.RefPicSetStCurrBefore}, {p.StCurrAfter, p.Info.RefPicSetStCurrAfter},
		{p.LtCurr, p.Info.RefPicSetLtCurr}}
	for _, l := range lists {
		for i := range MaxCurrRefs {
			want := uint8(NoReference)
			if i < len(l.refs) {
				want = uint8(l.refs[i].Slot)
			}
			if l.info[i] != want {
				t.Fatalf("list %v of PictureInfo and %v", l.info, l.refs)
			}
		}
	}
	for _, r := range p.References {
		s := c.slots[r.Slot]
		if !s.full || r.Slot == p.Slot {
			t.Fatalf("POC %d: reference %+v, the slot holds %+v, current slot %d", p.Info.PicOrderCntVal, r, s, p.Slot)
		}
		// A long-term picture without its most significant bits is named
		// by the others.
		mask := int32(1)<<(p.SPS.Log2MaxPicOrderCntLsbMinus4+4) - 1
		if s.poc != r.POC && !(r.LongTerm && r.Missing && s.poc&mask == r.POC) {
			t.Fatalf("POC %d: reference %+v, the slot holds %+v", p.Info.PicOrderCntVal, r, s)
		}
	}
	c.slots[p.Slot].full, c.slots[p.Slot].poc = true, p.Info.PicOrderCntVal
	c.decoded = append(c.decoded, p.Info.PicOrderCntVal)
	c.take(p.After)
}

// play decodes packets from the start to the end.
func play(t testing.TB, config []byte, packets []media.Packet) (*caller, []Picture) {
	t.Helper()
	d, err := NewDecoder(config)
	if err != nil {
		t.Fatal(err)
	}
	c := &caller{t: t}
	var all []Picture
	for i, p := range packets {
		pics, err := d.Decode(p)
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		for _, pic := range pics {
			c.picture(pic)
		}
		all = append(all, pics...)
	}
	c.take(d.Drain())
	return c, all
}

// Newer ones of ffmpeg say the layer first, as in "POC 0/8".
var (
	decodedPOC = regexp.MustCompile(`Decoded frame with POC (?:\d+/)?(-?\d+)\.`)
	outputPOC  = regexp.MustCompile(`Output frame with POC (?:\d+/)?(-?\d+)\.`)
)

func numbers(re *regexp.Regexp, b []byte) []int32 {
	var out []int32
	for _, m := range re.FindAllSubmatch(b, -1) {
		n, _ := strconv.Atoi(string(m[1]))
		out = append(out, int32(n))
	}
	return out
}

// ffmpegOrder returns what ffmpeg's decoder says of the order: the picture
// order counts as decoded and as output, and the times of the frames output.
func ffmpegOrder(t *testing.T, file string) (decoded, shown []int32, pts []int64) {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "debug", "-threads", "1", "-i", file,
		"-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	decoded, shown = numbers(decodedPOC, out), numbers(outputPOC, out)
	out, err = exec.Command("ffprobe", "-v", "error", "-threads", "1", "-select_streams", "v",
		"-show_entries", "frame=pts", "-of", "default=nw=1:nk=1", file).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	for _, m := range regexp.MustCompile(`(?m)^(-?\d+)\r?$`).FindAllSubmatch(out, -1) {
		n, _ := strconv.ParseInt(string(m[1]), 10, 64)
		pts = append(pts, n)
	}
	return decoded, shown, pts
}

func compareOrder(t *testing.T, file string, c *caller) {
	t.Helper()
	decoded, shown, pts := ffmpegOrder(t, file)
	if len(decoded) == 0 || len(pts) == 0 {
		t.Fatal("ffmpeg told nothing")
	}
	// ffprobe decodes the first packets twice, once to learn the format, so
	// the log of ffmpeg alone is used for the counts.
	if !slices.Equal(c.decoded, decoded) {
		t.Errorf("decoded POCs\n%v, ffmpeg\n%v", c.decoded, decoded)
	}
	if !slices.Equal(c.shown, shown) {
		t.Errorf("shown POCs\n%v, ffmpeg\n%v", c.shown, shown)
	}
	if !slices.Equal(c.pts, pts) {
		t.Errorf("shown times\n%v, ffprobe\n%v", c.pts, pts)
	}
}

func TestFFmpegOrder(t *testing.T) {
	needFFmpeg(t)
	for _, file := range clips(t) {
		track, packets := readClip(t, file)
		// From the start, and from each later packet that decoding can
		// begin at, as after a seek.
		for i, p := range packets {
			if i > 0 && !p.Key {
				continue
			}
			t.Run(fmt.Sprintf("%s/%d", filepath.Base(file), i), func(t *testing.T) {
				from := file
				if i > 0 {
					from = writeClip(t, track, packets[i:])
				}
				track, packets := readClip(t, from)
				c, pics := play(t, track.CodecPrivate, packets)
				for _, pic := range pics {
					if len(pic.Made) > 0 {
						t.Errorf("POC %d: references made up: %v", pic.Info.PicOrderCntVal, pic.Made)
					}
				}
				compareOrder(t, from, c)
			})
		}
	}
}

// writeClip writes packets to a file of their own.
func writeClip(t *testing.T, track media.Track, packets []media.Packet) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "cut.mp4")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := mp4.NewWriter(f)
	id, err := w.AddTrack(track)
	if err != nil {
		t.Fatal(err)
	}
	start := packets[0].DTS
	for _, p := range packets {
		p.Track, p.DTS, p.PTS = id, p.DTS-start, p.PTS-start
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}
