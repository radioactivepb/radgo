package mp4

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/media/matroska"
)

// TestFFprobe compares packets with ffprobe on files written by ffmpeg
// and MP4Box, in both read modes (seekable and streaming).
// RADLIB_MP4_REF=1 enables it.
func TestFFprobe(t *testing.T) {
	if os.Getenv("RADLIB_MP4_REF") == "" {
		t.Skip("RADLIB_MP4_REF not set")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	v := []string{"-f", "lavfi", "-i", "testsrc2=size=176x144:rate=25:duration=6"}
	a := []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=6.1"}
	va := append(append([]string{}, v...), a...)
	cat := func(x ...[]string) []string {
		var o []string
		for _, y := range x {
			o = append(o, y...)
		}
		return o
	}
	gen := map[string][]string{
		"h264aac.mp4":      cat(va, []string{"-c:v", "libx264", "-bf", "3", "-c:a", "aac"}),
		"faststart.mp4":    cat(va, []string{"-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart"}),
		"frag.mp4":         cat(va, []string{"-c:v", "libx264", "-bf", "2", "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov+default_base_moof"}),
		"cmaf.mp4":         cat(va, []string{"-c:v", "libx264", "-c:a", "aac", "-movflags", "frag_every_frame+empty_moov+separate_moof"}),
		"opus.mp4":         cat(a, []string{"-c:a", "libopus"}),
		"flac.mp4":         cat(a, []string{"-c:a", "flac", "-strict", "-2"}),
		"vp9.mp4":          cat(v, []string{"-c:v", "libvpx-vp9", "-b:v", "100k"}),
		"quicktime.mov":    cat(va, []string{"-c:v", "libx264", "-c:a", "aac"}),
		"av1.mp4":          cat(v, []string{"-c:v", "libaom-av1", "-cpu-used", "8", "-b:v", "100k"}),
		"hevc.mp4":         cat(va, []string{"-c:v", "libx265", "-x265-params", "log-level=none", "-c:a", "aac"}),
		"rotated.mp4":      cat(v, []string{"-c:v", "libx264", "-metadata:s:v", "rotate=90"}),
	}
	for name, args := range gen {
		args = append([]string{"-v", "error", "-y"}, args...)
		run("ffmpeg", append(args, filepath.Join(dir, name))...)
	}
	run("MP4Box", "-quiet", "-add", filepath.Join(dir, "h264aac.mp4"), "-new", filepath.Join(dir, "mp4box.mp4"))
	run("MP4Box", "-quiet", "-dash", "2000", "-rap", "-single-file", "-out", filepath.Join(dir, "dash.mpd"), filepath.Join(dir, "h264aac.mp4#video"))
	// Matroska (no decode times) to MP4.
	run("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=size=176x144:rate=25:duration=4", "-c:v", "libx264", "-bf", "3", filepath.Join(dir, "bframes.mkv"))
	t.Run("from-matroska", func(t *testing.T) {
		mf, _ := os.Open(filepath.Join(dir, "bframes.mkv"))
		defer mf.Close()
		mr, err := matroska.NewReader(mf)
		if err != nil {
			t.Fatal(err)
		}
		for _, frag := range []bool{false, true} {
			mf.Seek(0, 0)
			mr, _ = matroska.NewReader(mf)
			out := filepath.Join(t.TempDir(), "out.mp4")
			o, _ := os.Create(out)
			w := NewWriter(o)
			w.Fragmented = frag
			w.AddTrack(mr.Tracks()[0])
			var pts []int64
			for {
				p, err := mr.ReadPacket()
				if err != nil {
					break
				}
				pts = append(pts, p.PTS)
				w.WritePacket(p)
			}
			w.Close()
			o.Close()
			if !frag {
				// ffmpeg shifts presentation times instead of decode
				// times for negative composition offsets.
				compareFFprobe(t, out, false)
			}
			decodeClean(t, out)
			f, _ := os.Open(out)
			r, err := NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; ; i++ {
				p, err := r.ReadPacket()
				if err != nil {
					break
				}
				if p.PTS != pts[i] || p.DTS > p.PTS {
					t.Fatalf("frag=%v sample %d: pts %d dts %d, want pts %d", frag, i, p.PTS, p.DTS, pts[i])
				}
			}
			f.Close()
		}
	})
	files, _ := filepath.Glob(filepath.Join(dir, "*.m[po][4v]"))
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			compareFFprobe(t, f, false)
			compareFFprobe(t, f, true)
			// ffmpeg 6.1 writes zero sample durations for AAC with
			// frag_every_frame, so decode times in cmaf.mp4 repeat.
			srcClean := isClean(f) && filepath.Base(f) != "cmaf.mp4"
			for _, frag := range []bool{false, true} {
				out := filepath.Join(t.TempDir(), "remux.mp4")
				remux(t, f, out, frag)
				compareFF(t, out, false, frag)
				compareFF(t, out, true, frag)
				if srcClean {
					decodeClean(t, out)
				}
			}
		})
	}
}

type streamOnly struct{ r io.Reader }

func (s streamOnly) Read(p []byte) (int, error) { return s.r.Read(p) }

func compareFFprobe(t *testing.T, path string, stream bool) { compareFF(t, path, stream, false) }

// compareFF compares with ffprobe; with anyOffset a constant per-track
// time offset is allowed (ffmpeg shifts presentation times forward for
// negative composition offsets in fragments, where this package's
// writer intends the first frame to show at 0).
func compareFF(t *testing.T, path string, stream, anyOffset bool) {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_packets", "-of", "csv=p=0",
		"-show_entries", "packet=stream_index,pts_time,size,flags", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSpace(string(out)), "\n")
	f, _ := os.Open(path)
	defer f.Close()
	var src io.Reader = f
	if stream {
		src = streamOnly{f}
	}
	r, err := NewReader(src)
	if err != nil {
		if stream && strings.Contains(err.Error(), "needs an io.ReadSeeker") {
			return
		}
		t.Fatal(stream, err)
	}
	if stream && !r.fragmented {
		// Progressive file with moov first: streaming reads are not
		// supported (samples are not in a single pass order).
		return
	}
	idx := map[int]int{}
	for i, tr := range r.Tracks() {
		idx[tr.ID] = i
	}
	// Compare each track's packet sequence: ffmpeg interleaves tracks by
	// decode time when they drift apart, this package keeps file order.
	per := map[int][]string{}
	for _, w := range want {
		var si int
		fmt.Sscanf(w, "%d", &si)
		per[si] = append(per[si], w)
	}
	pos := map[int]int{}
	offs := map[int]float64{}
	n, bad := 0, 0
	for ; ; n++ {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		ti := idx[p.Track]
		k := pos[ti]
		pos[ti]++
		if k >= len(per[ti]) {
			continue
		}
		var si, size int
		var pts float64
		var flags string
		fmt.Sscanf(strings.ReplaceAll(per[ti][k], ",", " "), "%d %g %d %s", &si, &pts, &size, &flags)
		tr := r.Tracks()[ti]
		mine := float64(p.PTS) / float64(tr.Timescale)
		if tr.SampleRate > 0 {
			mine -= float64(tr.CodecDelay) / float64(tr.SampleRate)
		}
		tol := 1e-4
		if anyOffset {
			if _, ok := offs[ti]; !ok {
				offs[ti] = pts - mine
			}
			mine += offs[ti]
		}
		key := p.Key == strings.HasPrefix(flags, "K")
		if size != len(p.Data) || mine-pts > tol || pts-mine > tol || !key {
			t.Errorf("stream=%v track %d packet %d: got %.6f,%d,%v, ffprobe %s", stream, ti, k, mine, len(p.Data), p.Key, per[ti][k])
			if bad++; bad > 5 {
				return
			}
		}
	}
	if n != len(want) {
		t.Errorf("stream=%v: %d packets, ffprobe %d", stream, n, len(want))
	}
}

func remux(t *testing.T, in, out string, frag bool) {
	f, _ := os.Open(in)
	defer f.Close()
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := os.Create(out)
	defer o.Close()
	w := NewWriter(o)
	w.Fragmented = frag
	for _, tr := range r.Tracks() {
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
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
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func isClean(path string) bool {
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "null", "-").CombinedOutput()
	return err == nil && len(out) == 0
}

// decodeClean decodes a file with ffmpeg and fails on any message.
func decodeClean(t *testing.T, path string) {
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "null", "-").CombinedOutput()
	if err != nil || len(out) > 0 {
		t.Errorf("ffmpeg decode of %s: %v\n%s", filepath.Base(path), err, out)
	}
}
