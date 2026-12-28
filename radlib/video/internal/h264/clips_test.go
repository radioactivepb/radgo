package h264

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

var update = flag.Bool("update", false, "make the clips in testdata and what is expected of them again, with ffmpeg")

// clips are made with
//
//	ffmpeg -f lavfi -i testsrc2=s=SIZE:r=25:d=1.6 -pix_fmt FORMAT -c:v libx264 -crf 40 -x264-params PARAMS NAME.mp4
//
// where size is 64x64 and the format yuv420p if they aren't given.
var clips = []struct{ name, size, format, params, filter string }{
	{name: "pyramid", params: "bframes=7:b-pyramid=normal:b-adapt=0:ref=4"},
	{name: "strict", params: "bframes=3:b-pyramid=strict:b-adapt=0:ref=2"},
	{name: "refs", params: "bframes=3:b-adapt=0:ref=8:keyint=12:min-keyint=1"},
	{name: "onlyp", params: "bframes=0:ref=3:keyint=20"},
	{name: "baseline", params: "bframes=0:ref=1:cabac=0:8x8dct=0:weightp=0"},
	{name: "opengop", params: "open-gop=1:keyint=10:bframes=3:b-pyramid=normal:b-adapt=0:ref=3"},
	{name: "refresh", params: "intra-refresh=1:keyint=15:bframes=2:ref=2"},
	{name: "tff", params: "interlaced=1:tff=1:bframes=3:b-pyramid=normal:b-adapt=0:ref=3"},
	{name: "bff", params: "bff=1:interlaced=1:bframes=1:ref=2:weightb=1"},
	{name: "fakeinterlaced", params: "fake-interlaced=1:bframes=2"},
	{name: "weighted", params: "weightp=2:weightb=1:bframes=3:ref=4", filter: ",fade=in:0:20"},
	{name: "crop", size: "50x38", params: "bframes=2:ref=2"},
	{name: "slices", params: "slices=4:bframes=2:ref=3"},
	{name: "high10", format: "yuv420p10le", params: "bframes=2:ref=2"},
	{name: "high422", format: "yuv422p", params: "bframes=2:ref=2"},
	{name: "high444", format: "yuv444p", params: "bframes=2:ref=2:cqm=jvt"},
	{name: "gray", format: "gray", params: "bframes=2:ref=2"},
	{name: "vui", params: "bframes=2:ref=2:sar=40/33:colorprim=bt709:transfer=bt709:colormatrix=bt709:fullrange=on:chromaloc=1:nal-hrd=vbr:vbv-maxrate=200:vbv-bufsize=200:overscan=show:cqm=jvt:slices=1"},
}

func ffmpeg(t testing.TB, name string, args ...string) []byte {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip("no " + name)
	}
	var out, errs bytes.Buffer
	c := exec.Command(path, args...)
	c.Stdout, c.Stderr = &out, &errs
	if err := c.Run(); err != nil {
		t.Fatalf("%s %q: %v\n%s", name, args, err, errs.Bytes())
	}
	return append(out.Bytes(), errs.Bytes()...)
}

func readClip(t testing.TB, path string) (media.Track, []media.Packet) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := mp4.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var ps []media.Packet
	for {
		p, err := r.ReadPacket()
		if err != nil {
			return r.Tracks()[0], ps
		}
		p.Data = bytes.Clone(p.Data)
		ps = append(ps, p)
	}
}

// result is what a stream was found to be.
type result struct {
	text  strings.Builder // everything
	order []int           // packets in the order they are shown
	marks []marks         // the references after each picture, without repeats
	pics  []Picture
	fives map[uint64]bool
}

func decodeAll(t testing.TB, d *Decoder, packets [][]byte) *result {
	r := &result{fives: map[uint64]bool{}}
	of := map[uint64]int{}
	shown := func(ns []Output) {
		for _, o := range ns {
			n := o.Frame
			i, ok := of[n]
			if !ok {
				t.Fatalf("frame %d is shown twice or was never decoded", n)
			}
			delete(of, n)
			r.order = append(r.order, i)
			fmt.Fprintf(&r.text, " show %d", i)
		}
		fmt.Fprintln(&r.text)
	}
	for i, p := range packets {
		// One picture at a time, to see the references in between.
		pics, show, err := d.Decode(p)
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		fmt.Fprintf(&r.text, "packet %d", i)
		for _, p := range pics {
			if _, ok := of[p.Frame]; !ok {
				of[p.Frame] = i
			}
			check(t, &p)
			fmt.Fprintf(&r.text, "; %s fields=%d complete=%v slot=%d poc=%d,%d slices=%d intra=%v", [...]string{"P", "B", "I", "SP", "SI"}[p.Header.SliceType],
				p.Fields, p.Complete, p.Slot, p.POC[0], p.POC[1], len(p.Slices), p.Intra)
			for _, x := range p.Refs {
				fmt.Fprintf(&r.text, " %d:%d", x.Slot, x.FrameNum)
				if x.LongTerm {
					fmt.Fprint(&r.text, "L")
				}
				if x.NonExisting {
					fmt.Fprint(&r.text, "N")
				}
				if x.Fields != Both {
					fmt.Fprintf(&r.text, "/%d", x.Fields)
				}
			}
			r.pics = append(r.pics, p)
		}
		r.mark(d)
		shown(show)
	}
	fmt.Fprint(&r.text, "drain")
	shown(d.Drain())
	if len(of) > 0 {
		t.Errorf("frames that were never shown: %v", of)
	}
	return r
}

// ref is a reference in the form in which ffmpeg prints it.
type ref struct {
	long     bool
	num, poc int
	noPOC    bool // it is of no meaning
}

type marks []ref

func (m marks) sorted() marks {
	slices.SortFunc(m, func(a, b ref) int {
		return cmp.Or(cmp.Compare(num(a.long), num(b.long)), cmp.Compare(a.num, b.num), cmp.Compare(a.poc, b.poc))
	})
	return m
}

func (r *result) mark(d *Decoder) {
	// ffmpeg prints the order that a picture with operation 5 had before.
	for _, p := range d.pictures {
		if slices.ContainsFunc(p.Header.MMCO, func(m MMCO) bool { return m.Op == 5 }) {
			r.fives[p.Frame] = true
		}
	}
	var m marks
	for _, f := range d.buf.refs {
		m = append(m, ref{f.long != 0, f.frameNum, int(f.order()), f.nonExisting || r.fives[f.number]})
	}
	r.marks = appendNew(r.marks, m.sorted())
}

func appendNew(l []marks, m marks) []marks {
	if len(m) == 0 || len(l) > 0 && slices.Equal(l[len(l)-1], m) {
		return l
	}
	return append(l, m)
}

// check looks at what must always hold.
func check(t testing.TB, p *Picture) {
	t.Helper()
	if p.Slot < 0 || p.Slot >= p.SPS.Slots() || len(p.Refs) > p.SPS.Slots() {
		t.Fatalf("slot %d and %d references with %d slots", p.Slot, len(p.Refs), p.SPS.Slots())
	}
	seen := 0
	for _, r := range p.Refs {
		if r.Slot < 0 || r.Slot >= p.SPS.Slots() || seen&(1<<r.Slot) != 0 || r.Fields == 0 {
			t.Fatalf("bad references %+v", p.Refs)
		}
		if r.Slot == p.Slot && r.Fields&p.Fields != 0 {
			t.Fatalf("slot %d is a reference", p.Slot)
		}
		seen |= 1 << r.Slot
	}
}

var listEntry = regexp.MustCompile(`\] (\d+) fn:(-?\d+) poc:(-?\d+) `)

// ffmpegMarks returns the references as ffmpeg sees them.
func ffmpegMarks(t testing.TB, path string) []marks {
	out := string(ffmpeg(t, "ffmpeg", "-hide_banner", "-v", "debug", "-debug", "mmco", "-threads", "1", "-i", path, "-map", "0:v", "-f", "null", "-"))
	var all []marks
	var m marks
	long := false
	// ffmpeg looks into the file before it decodes; the last decoder counts.
	// Newer ones say "Press [q]" only once they decode.
	if i := strings.LastIndex(out, "Stream mapping:"); i >= 0 {
		out = out[i:]
	}
	flush := func() {
		all = appendNew(all, m.sorted())
		m, long = nil, false
	}
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, "[h264 @") {
			continue
		}
		switch {
		case strings.Contains(l, "short term list:"):
			flush()
		case strings.Contains(l, "long term list:"):
			long = true
		default:
			if e := listEntry.FindStringSubmatch(l); e != nil {
				n, _ := strconv.Atoi(e[2])
				poc, _ := strconv.Atoi(e[3])
				m = append(m, ref{long: long, num: n, poc: poc})
			} else {
				flush()
			}
		}
	}
	flush()
	return all
}

func TestClips(t *testing.T) {
	for _, c := range clips {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join("testdata", c.name+".mp4")
			if *update {
				size, format := c.size, c.format
				if size == "" {
					size = "64x64"
				}
				if format == "" {
					format = "yuv420p"
				}
				ffmpeg(t, "ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s="+size+":r=25:d=1.6"+c.filter,
					"-pix_fmt", format, "-c:v", "libx264", "-crf", "40", "-x264-params", c.params, path)
			}
			track, packets := readClip(t, path)
			d, err := New(track.CodecPrivate)
			if err != nil {
				t.Fatal(err)
			}
			var data [][]byte
			for _, p := range packets {
				data = append(data, p.Data)
			}
			r := decodeAll(t, d, data)
			var pts []int64
			for _, i := range r.order {
				pts = append(pts, packets[i].PTS)
			}
			if !slices.IsSorted(pts) || len(pts) != len(packets) {
				t.Errorf("not shown in order: %v", pts)
			}
			golden := filepath.Join("testdata", c.name+".txt")
			if *update {
				if err := os.WriteFile(golden, []byte(r.text.String()), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if string(want) != r.text.String() {
				t.Errorf("got\n%s", r.text.String())
			}

			compareMarks(t, r.marks, ffmpegMarks(t, path), false)
			compareTrace(t, track.CodecPrivate, data, path)
		})
	}
}

// compareMarks compares all changes of the references. With gaps ffmpeg also
// prints what is between the missing frames, so it may have more.
func compareMarks(t testing.TB, got, want []marks, gaps bool) {
	t.Helper()
	if gaps {
		i := 0
		for _, m := range want {
			for i < len(got) && got[i].same(m) {
				i++ // two in a row can be the same but for a POC that doesn't count
			}
		}
		if i < len(got) {
			t.Fatalf("ffmpeg has no references %v, change %d", got[i], i)
		}
		return
	}
	i, j := 0, 0
	for i < len(got) || j < len(want) {
		switch {
		case i < len(got) && j < len(want) && got[i].same(want[j]):
			i, j = i+1, j+1
		// Two in a row can be the same but for a POC that doesn't count.
		case i < len(got) && j > 0 && got[i].same(want[j-1]):
			i++
		case j < len(want) && i > 0 && got[i-1].same(want[j]):
			j++
		default:
			g, w := got[i:], want[j:]
			t.Fatalf("references after change %d:\n%v\nffmpeg has\n%v", i, g[:min(3, len(g))], w[:min(3, len(w))])
		}
	}
}

// same compares lists whose POCs may differ by a number that all have: ffmpeg
// adds 65536 for each IDR picture.
func (m marks) same(ff marks) bool {
	if len(m) != len(ff) {
		return false
	}
	diff, first := 0, true
	for i, a := range m {
		b := ff[i]
		if !a.noPOC && first {
			diff, first = b.poc-a.poc, false
		}
		if a.long != b.long || a.num != b.num || !a.noPOC && b.poc-a.poc != diff {
			return false
		}
	}
	return true
}
