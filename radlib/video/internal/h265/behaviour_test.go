package h265

// The picture buffer on streams made for one rule each.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// bufferSets are parameter sets for 64x64 pictures with a picture order count
// of 4 coded bits, so that it wraps at 16.
func bufferSets(size, reorder, latencyPlus1 int) [][]byte {
	v := &writer{}
	v.u(4, 0)
	v.f(1, 1)
	v.u(6, 0)
	v.u(3, 0)
	v.f(1)
	v.u(16, 0xffff)
	v.ptl(4, 0)
	v.f(1)
	v.ue(size-1, reorder, latencyPlus1)
	v.u(6, 0)
	v.ue(0)
	v.f(0, 0)
	v.trailing()

	s := &writer{}
	s.u(4, 0)
	s.u(3, 0)
	s.f(1)
	s.ptl(4, 0)
	s.ue(0, 1)
	s.ue(64, 64)
	s.f(0)
	s.ue(0, 0, 0)
	s.f(1)
	s.ue(size-1, reorder, latencyPlus1)
	s.ue(0, 3, 0, 3, 0, 0)
	s.f(0, 0, 0, 0)
	s.ue(0) // no sets
	s.f(1)  // long-term references
	s.ue(0) // none in the SPS
	s.f(0, 0, 0, 0)
	s.trailing()

	p := &writer{}
	p.ue(0, 0)
	p.f(0, 1) // output flag present
	p.u(3, 0)
	p.f(0, 0)
	p.ue(0, 0)
	p.se(0)
	p.f(0, 0, 0)
	p.se(0, 0)
	p.f(0, 0, 0, 0, 0, 0)
	p.f(0, 0, 0, 0)
	p.ue(0)
	p.f(0, 0)
	p.trailing()
	return [][]byte{v.nal(VPSNUT, 0), s.nal(SPSNUT, 0), p.nal(PPSNUT, 0)}
}

// frame is a picture of a made stream: its picture order count, and those of
// the pictures it refers to and of those it only keeps.
type frame struct {
	t       NALType
	poc     int
	refs    []int
	keep    []int
	long    []int // referred to as long-term pictures
	msb     bool  // name the long-term pictures with the whole count
	hidden  bool  // pic_output_flag 0
	noPrior bool
	eos     bool // an end of sequence NAL unit before the picture
}

func (f frame) nal() []byte {
	w := &writer{}
	w.f(1)
	if f.t.IRAP() {
		w.f(b2i(f.noPrior))
	}
	w.ue(0)
	slice := SliceI
	if len(f.refs)+len(f.long) > 0 {
		slice = SliceB
	}
	w.ue(slice)
	w.f(b2i(!f.hidden))
	if !f.t.IDR() {
		w.u(4, uint64(f.poc&15))
		w.f(0)
		var neg, pos []int
		for _, p := range append(slices.Clone(f.refs), f.keep...) {
			if p < f.poc {
				neg = append(neg, p)
			} else {
				pos = append(pos, p)
			}
		}
		slices.Sort(neg)
		slices.Reverse(neg)
		slices.Sort(pos)
		w.ue(len(neg), len(pos))
		for _, list := range [][]int{neg, pos} {
			last := f.poc
			for _, p := range list {
				w.ue(max(p-last, last-p) - 1)
				w.f(b2i(slices.Contains(f.refs, p)))
				last = p
			}
		}
		w.ue(len(f.long))
		cycle := 0
		for _, p := range f.long {
			w.u(4, uint64(p&15))
			w.f(1)
			w.f(b2i(f.msb))
			if f.msb {
				// Coded as the difference from the one before.
				c := (f.poc-f.poc&15)/16 - (p-p&15)/16
				w.ue(c - cycle)
				cycle = c
			}
		}
	}
	if slice != SliceI {
		w.f(0) // num_ref_idx_active_override_flag
		w.f(0) // mvd_l1_zero_flag
		w.ue(0)
	}
	w.se(0)
	w.trailing()
	for range 8 {
		w.u(32, 0xa5a5a5a5)
	}
	return w.nal(f.t, 0)
}

// decodeFrames decodes a made stream and returns what happened at each frame as
// "POC [references] shown before / shown after".
func decodeFrames(t *testing.T, sets [][]byte, frames []frame) (log []string, c *caller) {
	t.Helper()
	d, err := NewDecoder(byteStream(sets...))
	if err != nil {
		t.Fatal(err)
	}
	c = &caller{t: t}
	pocs := func(out []Output) (p []int32) {
		for _, o := range out {
			p = append(p, o.POC)
		}
		return p
	}
	refs := func(list []Ref) string {
		var s []string
		for _, r := range list {
			m := ""
			if r.Missing {
				m = "?"
			}
			if r.LongTerm {
				m += "L"
			}
			s = append(s, fmt.Sprint(r.POC, m))
		}
		return strings.Join(s, " ")
	}
	for i, f := range frames {
		data := byteStream(f.nal())
		if f.eos {
			data = append(byteStream([]byte{byte(EOS) << 1, 1}), data...)
		}
		pics, err := d.Decode(media.Packet{Data: data, PTS: int64(i)})
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if len(pics) == 0 {
			log = append(log, "-")
			continue
		}
		p := pics[0]
		c.picture(p)
		all := append(append(append([]Ref{}, p.StCurrBefore...), p.StCurrAfter...), p.LtCurr...)
		log = append(log, fmt.Sprintf("%d [%s] %v %v", p.Info.PicOrderCntVal, refs(all), pocs(p.Before), pocs(p.After)))
	}
	rest := d.Drain()
	c.take(rest)
	log = append(log, fmt.Sprint("end ", pocs(rest)))
	return log, c
}

var behaviours = []struct {
	name                   string
	size, reorder, latency int
	frames                 []frame
	want                   []string
}{
	// Each count is within 8 of that of the last picture of sub-layer 0 that
	// others refer to, as the wrap of its 4 coded bits needs.
	{"pyramid past the wrap of the count", 5, 2, 0,
		[]frame{
			{t: IDRNLP},
			{t: TrailR, poc: 8, refs: []int{0}},
			{t: TrailR, poc: 4, refs: []int{0, 8}},
			{t: TrailN, poc: 2, refs: []int{0, 4}, keep: []int{8}},
			{t: TrailN, poc: 6, refs: []int{4, 8}},
			{t: TrailR, poc: 12, refs: []int{8}},
			{t: TrailR, poc: 10, refs: []int{8, 12}},
			{t: TrailR, poc: 18, refs: []int{12}},
			{t: TrailR, poc: 24, refs: []int{18}},
		},
		[]string{
			"0 [] [] []", "8 [0] [] []", "4 [0 8] [] [0]", "2 [0 4] [] [2]", "6 [4 8] [] [4]",
			"12 [8] [] [6]", "10 [8 12] [] [8]", "18 [12] [] [10]", "24 [18] [] [12]", "end [18 24]",
		}},
	{"long-term references", 4, 0, 0,
		[]frame{
			{t: IDRNLP},
			{t: TrailR, poc: 7, long: []int{0}},
			{t: TrailR, poc: 14, refs: []int{7}, long: []int{0}},
			{t: TrailR, poc: 21, refs: []int{14}, long: []int{0}, msb: true},
			{t: TrailR, poc: 28, refs: []int{21}, long: []int{14, 0}, msb: true},
		},
		[]string{
			"0 [] [] [0]", "7 [0L] [] [7]", "14 [7 0L] [] [14]", "21 [14 0L] [] [21]",
			"28 [21 14L 0L] [] [28]", "end []",
		}},
	{"a picture that is lost is made up", 4, 0, 0,
		[]frame{
			{t: IDRNLP},
			{t: TrailR, poc: 2, refs: []int{1, 0}},
			{t: TrailR, poc: 3, refs: []int{2}, long: []int{5}},
		},
		[]string{"0 [] [] [0]", "2 [1? 0] [] [2]", "3 [2 5?L] [] [3]", "end []"}},
	{"pictures that are not to be shown", 3, 0, 0,
		[]frame{{t: IDRNLP}, {t: TrailR, poc: 1, refs: []int{0}, hidden: true}, {t: TrailR, poc: 2, refs: []int{1}}},
		[]string{"0 [] [] [0]", "1 [0] [] []", "2 [1] [] [2]", "end []"}},
	{"an IDR picture shows what waits", 5, 3, 0,
		[]frame{{t: IDRNLP}, {t: TrailR, poc: 1, refs: []int{0}}, {t: IDRNLP}},
		[]string{"0 [] [] []", "1 [0] [] []", "0 [] [0 1] []", "end [0]"}},
	{"no_output_of_prior_pics_flag drops them", 5, 3, 0,
		[]frame{{t: IDRNLP}, {t: TrailR, poc: 1, refs: []int{0}}, {t: IDRNLP, noPrior: true}},
		[]string{"0 [] [] []", "1 [0] [] []", "0 [] [] []", "end [0]"}},
	{"a CRA picture after an end of sequence drops them too", 5, 3, 0,
		[]frame{{t: IDRNLP}, {t: TrailR, poc: 7, refs: []int{0}}, {t: CRA, poc: 20, eos: true}},
		[]string{"0 [] [] []", "7 [0] [] []", "4 [] [] []", "end [4]"}},
	{"starting at a CRA picture skips RASL pictures", 5, 2, 0,
		[]frame{
			{t: TrailR, poc: 3, refs: []int{2}},
			{t: CRA, poc: 8},
			{t: RASLR, poc: 6, refs: []int{4, 8}},
			{t: RADLR, poc: 7, refs: []int{8}},
			{t: TrailR, poc: 10, refs: []int{8}},
		},
		[]string{"-", "8 [] [] []", "-", "7 [8] [] []", "10 [8] [] [7]", "end [8 10]"}},
	{"a BLA picture drops its RASL pictures", 5, 2, 0,
		[]frame{
			{t: IDRNLP},
			{t: TrailR, poc: 1, refs: []int{0}},
			{t: BLAWLP, poc: 8},
			{t: RASLN, poc: 6, refs: []int{4, 8}},
			{t: TrailR, poc: 9, refs: []int{8}},
		},
		[]string{"0 [] [] []", "1 [0] [] []", "8 [] [0 1] []", "-", "9 [8] [] []", "end [8 9]"}},
	{"a later CRA picture keeps its RASL pictures", 5, 2, 0,
		[]frame{
			{t: IDRNLP},
			{t: CRA, poc: 4, keep: []int{0}},
			{t: RASLR, poc: 2, refs: []int{0, 4}},
		},
		[]string{"0 [] [] []", "4 [] [] []", "2 [0 4] [] [0]", "end [2 4]"}},
	// SpsMaxLatencyPictures is 2 here: the picture of count 8 is out once two
	// that precede it have followed it, though only two wait.
	{"max_latency shows a picture that waits long enough", 6, 2, 1,
		[]frame{
			{t: IDRNLP},
			{t: TrailR, poc: 8, refs: []int{0}},
			{t: TrailR, poc: 1, refs: []int{0}, keep: []int{8}},
			{t: TrailR, poc: 2, refs: []int{1}, keep: []int{8}},
		},
		[]string{"0 [] [] []", "8 [0] [] []", "1 [0] [] [0]", "2 [1] [] [1 2 8]", "end []"}},
}

func TestBehaviour(t *testing.T) {
	for _, tc := range behaviours {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := decodeFrames(t, bufferSets(tc.size, tc.reorder, tc.latency), tc.frames)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// ffmpeg's decoder takes the made streams too, though their pixels are noise,
// and says the order that it decodes and shows them in. Lost pictures it
// makes up too.
func TestFFmpegBehaviour(t *testing.T) {
	needFFmpeg(t)
	for _, tc := range behaviours {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.frames[0].t.IRAP() {
				t.Skip("ffmpeg decodes what comes before the first IRAP picture too")
			}
			sets := bufferSets(tc.size, tc.reorder, tc.latency)
			stream := slices.Clone(sets)
			for _, f := range tc.frames {
				if f.eos {
					stream = append(stream, []byte{byte(EOS) << 1, 1})
				}
				stream = append(stream, f.nal())
			}
			file := filepath.Join(t.TempDir(), "made.hevc")
			if err := os.WriteFile(file, byteStream(stream...), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "debug", "-threads", "1",
				"-i", file, "-f", "null", "-").CombinedOutput()
			if err != nil {
				t.Logf("ffmpeg: %v", err)
			}
			if bytes.Contains(out, []byte("Error constructing the frame RPS")) {
				t.Skip("this version of ffmpeg makes up no lost pictures, and leaves out those that need them")
			}
			_, c := decodeFrames(t, sets, tc.frames)
			// The lines of the decoder that probed the file have another
			// address than those of the one that decodes it.
			lines := contextLine.FindAllSubmatch(out, -1)
			if len(lines) == 0 {
				t.Fatalf("ffmpeg told nothing:\n%s", out)
			}
			var own []byte
			for _, l := range lines {
				if string(l[1]) == string(lines[len(lines)-1][1]) {
					own = append(append(own, l[0]...), '\n')
				}
			}
			decoded, shown := numbers(decodedPOC, own), numbers(outputPOC, own)
			if !slices.Equal(c.decoded, decoded) || !slices.Equal(c.shown, shown) {
				t.Errorf("decoded %v, shown %v; ffmpeg %v, %v", c.decoded, c.shown, decoded, shown)
			}
		})
	}
}

var contextLine = regexp.MustCompile(`(?m)^\[hevc @ ((?:0x)?[0-9a-fA-F]+)\] (?:Decoded|Output) frame with POC (?:\d+/)?-?\d+\.`)

// A stream that keeps more pictures than its buffer holds is refused or has
// pictures taken away, and no more.
func TestBufferTooSmall(t *testing.T) {
	d, err := NewDecoder(byteStream(bufferSets(1, 0, 0)...))
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range []frame{{t: IDRNLP}, {t: TrailR, poc: 1, refs: []int{0}}, {t: TrailR, poc: 2, keep: []int{0, 1}}} {
		pics, err := d.Decode(media.Packet{Data: byteStream(f.nal())})
		if i == 1 {
			if !errors.Is(err, ErrData) || len(pics) != 0 {
				t.Errorf("a second picture in a buffer of one: %v, %v", pics, err)
			}
		} else if err != nil || len(pics) != 1 || pics[0].Slot != 0 {
			t.Errorf("frame %d: %v, %v", i, pics, err)
		}
	}
}
