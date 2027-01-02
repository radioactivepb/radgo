package mp4

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
)

// The times of files with edit lists are those that ffprobe gives, whether a
// track starts late, its start is skipped, or both tracks begin together.
func TestEditListTimes(t *testing.T) {
	list, err := os.ReadFile("testdata/edits.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{}
	for _, line := range strings.Split(string(list), "\n") {
		if f := strings.Fields(line); len(f) > 2 && f[0] != "#" {
			want[f[0]+" "+f[1]] = f[2:]
		}
	}
	for _, name := range []string{"adelay", "vdelay", "skip", "frag", "vfrag"} {
		data, err := os.ReadFile("testdata/edits-" + name + ".mp4")
		if err != nil {
			t.Fatal(err)
		}
		modes := map[string]io.Reader{"seeking": bytes.NewReader(data)}
		if strings.HasSuffix(name, "frag") {
			modes["streaming"] = io.MultiReader(bytes.NewReader(data))
		}
		for mode, in := range modes {
			t.Run(name+"/"+mode, func(t *testing.T) {
				r, err := NewReader(in)
				if err != nil {
					t.Fatal(err)
				}
				got := map[media.Kind][]string{}
				for {
					p, err := r.ReadPacket()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					tr := r.Tracks()[p.Track-1]
					pts := p.PTS
					if tr.Kind == media.KindAudio {
						// FFmpeg counts what is to be dropped as before 0.
						pts -= tr.CodecDelay
					}
					got[tr.Kind] = append(got[tr.Kind], strconv.FormatInt(pts, 10))
				}
				for kind, key := range map[media.Kind]string{media.KindVideo: name + " v", media.KindAudio: name + " a"} {
					if !slices.Equal(got[kind], want[key]) {
						t.Errorf("%s:\ngot  %v\nwant %v", kind, got[kind], want[key])
					}
				}
				end, _ := strconv.ParseFloat(want[name+" format"][0], 64)
				// A streamed file has not told its length yet, and that of a
				// fragmented one is known to a frame or so.
				near := 0.002
				if strings.HasSuffix(name, "frag") {
					near = 0.05
				}
				if mode == "seeking" && math.Abs(r.Duration().Seconds()-end) > near {
					t.Errorf("Duration is %v, want %.6f s", r.Duration(), end)
				}
			})
		}
	}
}

// Seek counts the delay of a track.
func TestEditListSeek(t *testing.T) {
	f, err := os.Open("testdata/edits-vdelay.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at, want time.Duration // want is the key frame
	}{{0, 750 * time.Millisecond}, {1200 * time.Millisecond, 750 * time.Millisecond}, {1250 * time.Millisecond, 1230 * time.Millisecond}} {
		if err := r.Seek(1, c.at); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		for err == nil && p.Track != 1 {
			p, err = r.ReadPacket()
		}
		if got := media.ToDuration(p.PTS, r.Tracks()[0].Timescale); err != nil || !p.Key || got != c.want {
			t.Errorf("Seek(%v) gives the frame at %v, %v", c.at, got, err)
		}
	}
}

// A stranger's edit list must not move times by more than a file can mean.
func TestEditListLimits(t *testing.T) {
	type edit struct {
		length uint64
		at     int64
	}
	list := func(edits ...edit) []byte {
		b := binary.BigEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(edits)))
		for _, e := range edits {
			b = binary.BigEndian.AppendUint64(b, e.length)
			b = binary.BigEndian.AppendUint64(b, uint64(e.at))
			b = append(b, 0, 1, 0, 0)
		}
		return b
	}
	for name, c := range map[string]struct {
		list  []byte
		shift int64
	}{
		"two empty ones add up":  {list(edit{500, -1}, edit{250, -1}, edit{1000, 90}), 90 - 67500},
		"rounded to the nearest": {list(edit{1, -1}, edit{1000, 0}), -90},
		"a day is too much":      {list(edit{24 * 3600 * 1000, -1}, edit{1000, 0}), 0},
		"nor may they wrap":      {list(edit{math.MaxUint64, -1}, edit{math.MaxUint64, -1}, edit{1000, 0}), 0},
		"a later gap":            {list(edit{1000, 0}, edit{500, -1}, edit{1000, 90000}), 0},
		"other negative times":   {list(edit{500, -2}, edit{1000, 0}), 0},
		"only an empty one":      {list(edit{500, -1}), -45000},
		"cut short":              {list(edit{500, -1}, edit{1000, 90})[:20], 0},
	} {
		for _, kind := range []media.Kind{media.KindVideo, media.KindAudio} {
			rd := &Reader{movieTS: 1000}
			ts := &trackState{timescale: 90000}
			track := &media.Track{Kind: kind, Timescale: 90000, SampleRate: 90000, Duration: 180000}
			rd.applyEdits(track, ts, c.list)
			want := c.shift
			if kind == media.KindAudio && ts.skip == 0 && track.CodecDelay > 0 {
				want -= track.CodecDelay // sound keeps the skipped start in its times
			}
			if ts.shift != want {
				t.Errorf("%s, %v: shifted by %d, want %d", name, kind, ts.shift, want)
			}
		}
	}
}
