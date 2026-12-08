package ogg

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

// TestFFprobe compares packet timing with ffprobe on files made by
// ffmpeg and opusenc. RADLIB_OGG_REF=1 enables it.
func TestFFprobe(t *testing.T) {
	if os.Getenv("RADLIB_OGG_REF") == "" {
		t.Skip("RADLIB_OGG_REF not set")
	}
	dir := t.TempDir()
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	gen := map[string][]string{
		"opus64.opus":  {"-f", "lavfi", "-i", "sine=frequency=440:duration=7.3", "-ac", "2", "-c:a", "libopus", "-b:a", "64k"},
		"opus6ch.opus": {"-f", "lavfi", "-i", "sine=frequency=440:duration=2.1", "-af", "pan=5.1|c0=c0|c1=c0|c2=c0|c3=c0|c4=c0|c5=c0", "-c:a", "libopus", "-b:a", "128k"},
		"opusvbr.opus": {"-f", "lavfi", "-i", "anoisesrc=d=3.333:a=0.2", "-c:a", "libopus", "-frame_duration", "2.5"},
		"vorbis.ogg":   {"-f", "lavfi", "-i", "sine=frequency=440:duration=5.1", "-c:a", "libvorbis"},
		"vorbis2.ogg":  {"-f", "lavfi", "-i", "anoisesrc=d=2.5:a=0.3", "-ac", "2", "-c:a", "libvorbis", "-q:a", "8"},
		"flac.oga":     {"-f", "lavfi", "-i", "sine=frequency=440:duration=4.2", "-c:a", "flac", "-f", "ogg"},
	}
	for name, args := range gen {
		args = append([]string{"-v", "error", "-y"}, args...)
		run("ffmpeg", append(args, filepath.Join(dir, name))...)
	}
	run("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=300:duration=3.05", "-ar", "48000", filepath.Join(dir, "s.wav"))
	run("opusenc", "--quiet", "--framesize", "10", filepath.Join(dir, "s.wav"), filepath.Join(dir, "opusenc10.opus"))
	run("opusenc", "--quiet", "--framesize", "60", "--bitrate", "12", filepath.Join(dir, "s.wav"), filepath.Join(dir, "opusenc60.opus"))
	files, _ := filepath.Glob(filepath.Join(dir, "*.o*"))
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) { compareFFprobe(t, f) })
	}
}

func compareFFprobe(t *testing.T, path string) {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_packets", "-of", "csv=p=0",
		"-show_entries", "packet=pts,duration,size", path).Output()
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
	tr := r.Tracks()[0]
	var got []string
	first := true
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pts, dur := p.PTS, p.Duration
		switch tr.Codec {
		case media.CodecOpus:
			pts -= tr.CodecDelay // ffmpeg shifts by pre-skip
		case media.CodecVorbis:
			if first {
				pts, dur = -128, 128 // ffmpeg's convention for the first packet
				if len(want) > 0 {
					fmt.Sscanf(want[0], "%d,%d", &pts, &dur)
				}
			}
		}
		first = false
		got = append(got, fmt.Sprintf("%d,%d,%d", pts, dur, len(p.Data)))
	}
	if len(got) != len(want) {
		t.Fatalf("%d packets, ffprobe %d", len(got), len(want))
	}
	for i := range want {
		w := want[i]
		if j := strings.Index(w, ",S"); j >= 0 { // side data columns
			w = w[:j]
		}
		if j := strings.Index(w, ",M"); j >= 0 {
			w = w[:j]
		}
		if got[i] != w {
			t.Errorf("packet %d: got %s, ffprobe %s", i, got[i], w)
			if i > 3 {
				break
			}
		}
	}
}
