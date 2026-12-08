package matroska

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFFprobe compares packets with ffprobe on files written by ffmpeg
// and mkvmerge. RADLIB_MKV_REF=1 enables it.
func TestFFprobe(t *testing.T) {
	if os.Getenv("RADLIB_MKV_REF") == "" {
		t.Skip("RADLIB_MKV_REF not set")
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
	gen := map[string][]string{
		"vp9opus.webm":   append(append(append([]string{}, v...), a...), "-c:v", "libvpx-vp9", "-b:v", "200k", "-c:a", "libopus"),
		"vp8vorbis.webm": append(append(append([]string{}, v...), a...), "-c:v", "libvpx", "-c:a", "libvorbis"),
		"h264aac.mkv":    append(append(append([]string{}, v...), a...), "-c:v", "libx264", "-bf", "3", "-c:a", "aac"),
		"opus.mka":       append(append([]string{}, a...), "-c:a", "libopus", "-frame_duration", "60"),
		"flacpcm.mkv":    append(append(append([]string{}, a...), a...), "-map", "0", "-map", "1", "-c:a:0", "flac", "-c:a:1", "pcm_s16le"),
		"live.webm":      append(append(append([]string{}, v...), a...), "-c:v", "libvpx", "-c:a", "libopus", "-live", "1", "-cluster_time_limit", "500"),
	}
	for name, args := range gen {
		args = append([]string{"-v", "error", "-y"}, args...)
		run("ffmpeg", append(args, filepath.Join(dir, name))...)
	}
	// mkvmerge laces audio (Xiph for Vorbis, EBML or fixed otherwise).
	run("mkvmerge", "-q", "-o", filepath.Join(dir, "merged-vorbis.mkv"), filepath.Join(dir, "vp8vorbis.webm"))
	run("mkvmerge", "-q", "-o", filepath.Join(dir, "merged-flacpcm.mkv"), filepath.Join(dir, "flacpcm.mkv"))
	run("mkvmerge", "-q", "-o", filepath.Join(dir, "merged-opus.mka"), filepath.Join(dir, "opus.mka"))
	run("mkvmerge", "-q", "-o", filepath.Join(dir, "merged-h264.mkv"), filepath.Join(dir, "h264aac.mkv"))
	run("mkvmerge", "-q", "--timestamp-scale", "11111", "-o", filepath.Join(dir, "merged-tsscale.mkv"), filepath.Join(dir, "h264aac.mkv"))
	files, _ := filepath.Glob(filepath.Join(dir, "*.m*"))
	f2, _ := filepath.Glob(filepath.Join(dir, "*.webm"))
	for _, f := range append(files, f2...) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			compareFFprobe(t, f)
			// Remux with Writer; ffprobe and mkvinfo must accept it.
			out := filepath.Join(t.TempDir(), "remux.mkv")
			remux(t, f, out)
			compareFFprobe(t, out)
			if b, err := exec.Command("mkvinfo", "-z", out).CombinedOutput(); err != nil || strings.Contains(string(b), "rror") {
				t.Errorf("mkvinfo: %v\n%s", err, b)
			}
		})
	}
}

func remux(t *testing.T, in, out string) {
	f, _ := os.Open(in)
	defer f.Close()
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	o, _ := os.Create(out)
	defer o.Close()
	w := NewWriter(o)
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

func compareFFprobe(t *testing.T, path string) {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_packets", "-of", "csv=p=0",
		"-show_entries", "packet=stream_index,pts_time,size,flags", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSpace(string(out)), "\n")
	f, _ := os.Open(path)
	defer f.Close()
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	idx := map[int]int{}
	for i, tr := range r.Tracks() {
		idx[tr.ID] = i
	}
	n, bad := 0, 0
	for ; ; n++ {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if n >= len(want) {
			continue
		}
		var si, size int
		var pts float64
		var flags string
		fmt.Sscanf(strings.ReplaceAll(want[n], ",", " "), "%d %g %d %s", &si, &pts, &size, &flags)
		tr := r.Tracks()[idx[p.Track]]
		mine := float64(p.PTS) / float64(tr.Timescale)
		if tr.SampleRate > 0 {
			mine -= float64(tr.CodecDelay) / float64(tr.SampleRate)
		}
		tol := 1.5e-3
		if tr.Codec == "vorbis" {
			tol = 3.5e-3 // ffmpeg gives the first packet a duration
		}
		key := p.Key == strings.HasPrefix(flags, "K")
		if si != idx[p.Track] || size != len(p.Data) || mine-pts > tol || pts-mine > tol || !key {
			t.Errorf("packet %d: got %d,%.4f,%d,%v, ffprobe %s", n, idx[p.Track], mine, len(p.Data), p.Key, want[n])
			if bad++; bad > 5 {
				return
			}
		}
	}
	if n != len(want) {
		t.Errorf("%d packets, ffprobe %d", n, len(want))
	}
}
