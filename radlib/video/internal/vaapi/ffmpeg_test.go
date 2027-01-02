//go:build linux && (amd64 || arm64)

package vaapi

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// TestFFmpeg compares all that the driver is told about the pictures of a clip
// with what ffmpeg's decoders tell it, whose numbers real drivers have seen for
// years.
func TestFFmpeg(t *testing.T) {
	f := newFake(t)
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		hwtest.Missing(t, "no ffmpeg")
	}
	if out, _ := exec.Command(ffmpeg, "-v", "error", "-hwaccels").Output(); !strings.Contains(string(out), "vaapi") {
		hwtest.Missing(t, "an ffmpeg without VA-API")
	}
	for i, c := range f.clips {
		t.Run(string(c.Track.Codec)+"/"+c.Name, func(t *testing.T) {
			if c.Name == "svc.ivf" && c.Track.Codec == media.CodecAV1 {
				t.Skip("ffmpeg 6.1 refuses the clip and ends with a failed assertion")
			}
			dir := t.TempDir()
			f.use(t, "LIBVA_FAKE_LOG="+filepath.Join(dir, "ours"))
			hwtest.Play(t, openFake(t, c, Options{}), c, c.Packets)
			args := []string{"-v", "error", "-threads", "1", "-hwaccel", "vaapi", "-hwaccel_device", node}
			if c.Track.Codec == media.CodecAV1 {
				args = append(args, "-c:v", "av1") // not a decoder that takes no driver
			}
			run := exec.Command(ffmpeg, append(args, "-i", hwtest.Paths[i], "-f", "null", "-")...)
			run.Env = append(os.Environ(), "LD_LIBRARY_PATH=", "LD_PRELOAD="+filepath.Join(f.dir, "preload.so"), "LIBVA_FAKE_LOG="+filepath.Join(dir, "theirs"))
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			ours, err := os.ReadFile(filepath.Join(dir, "ours"))
			if err != nil {
				t.Fatal(err)
			}
			theirs, err := os.ReadFile(filepath.Join(dir, "theirs"))
			if err != nil {
				t.Fatal(err)
			}
			if c.Track.Codec == media.CodecH264 && c.Pics[0].Bits == 10 {
				// The specification and GStreamer have the number that is in the
				// stream here. ffmpeg adds what 10 bits do to the range.
				for _, name := range []string{"qp", "qs"} {
					theirs = regexp.MustCompile("pic_init_"+name+"_minus26=-?[0-9]+").ReplaceAllFunc(theirs, func(b []byte) []byte {
						to := bytes.IndexByte(b, '=') + 1
						n, _ := strconv.Atoi(string(b[to:]))
						return strconv.AppendInt(b[:to:to], int64(n-12), 10)
					})
				}
			}
			compare(t, string(ours), string(theirs))
		})
	}
}

// longTerm reports whether two words are the same long-term reference of an
// H.264 field, with its LongTermFrameIdx in ours and its LongTermPicNum, which
// is twice that and one more for a field of the same parity, in ffmpeg's. The
// libavcodec of some systems has the latter after a slice has put its lists in
// another order. GStreamer and ffmpeg itself otherwise give the former.
func longTerm(ours, theirs string) bool {
	// name/index/flags/order/order, as h264Picture writes them
	x, y := strings.Split(ours, "/"), strings.Split(theirs, "/")
	if len(x) != 5 || len(y) != 5 {
		return false
	}
	flags, err := strconv.ParseUint(x[2], 0, 32)
	a, err1 := strconv.Atoi(x[1])
	b, err2 := strconv.Atoi(y[1])
	x[1], y[1] = "", ""
	return err == nil && err1 == nil && err2 == nil && flags&0x10 != 0 && b/2 == a && slices.Equal(x, y)
}

// compare shows the first few words that differ.
func compare(t *testing.T, ours, theirs string) {
	t.Helper()
	a, b := strings.Split(ours, "\n"), strings.Split(theirs, "\n")
	if len(a) != len(b) {
		t.Errorf("%d lines, ffmpeg makes %d", len(a), len(b))
	}
	n, picture := 0, ""
	for i := range min(len(a), len(b)) {
		if strings.HasPrefix(a[i], "picture") {
			picture = a[i]
		}
		if a[i] == b[i] {
			continue
		}
		x, y := strings.Fields(a[i]), strings.Fields(b[i])
		if len(x) != len(y) {
			t.Errorf("%s:\n%s\n%s", picture, a[i], b[i])
			n++
		} else {
			for k := range x {
				if x[k] != y[k] && !longTerm(x[k], y[k]) && n < 8 {
					t.Errorf("%s: %s, ffmpeg %s", picture, x[k], y[k])
					n++
				}
			}
		}
		if n >= 8 {
			return
		}
	}
}
