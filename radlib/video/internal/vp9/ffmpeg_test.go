package vp9

import (
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// TestFFmpeg encodes clips with libvpx and compares the headers with
// ffmpeg's reading of them.
func TestFFmpeg(t *testing.T) {
	streamtest.HaveFFmpeg(t)
	// pix may carry ":duration=": a two-pass encode has to end with its
	// source, not with -frames:v.
	src := func(size, pix string) []string {
		pix, duration, timed := strings.Cut(pix, ":duration=")
		source := "testsrc2=rate=30:size=" + size
		if timed {
			source += ":duration=" + duration
		}
		return []string{"-f", "lavfi", "-i", source, "-pix_fmt", pix}
	}
	vp9 := []string{"-c:v", "libvpx-vp9", "-cpu-used", "4", "-b:v", "200k"}
	for _, c := range []struct {
		name  string
		in    []string
		args  string
		pass2 bool
		want  func(t *testing.T, pics []Picture)
	}{
		{name: "plain", in: src("320x240", "yuv420p"), args: "-frames:v 30 -g 8"},
		{name: "altref", in: src("320x240", "yuv420p:duration=2"), args: "-g 60 -auto-alt-ref 1 -lag-in-frames 16", pass2: true,
			want: want("a hidden frame", func(p Picture) bool { return !p.Header.ShowFrame && !p.Header.ShowExistingFrame })},
		{name: "arnr", in: src("320x240", "yuv420p:duration=2"), args: "-g 60 -auto-alt-ref 6 -lag-in-frames 25 -arnr-maxframes 7", pass2: true},
		{name: "tiles", in: src("2048x128", "yuv420p"), args: "-frames:v 4 -tile-columns 3 -tile-rows 2",
			want: want("tiles", func(p Picture) bool { return len(p.Tiles) > 4 })},
		{name: "aq1", in: src("320x240", "yuv420p:duration=1"), args: "-aq-mode 1", pass2: true,
			want: want("segmentation", func(p Picture) bool { return p.Header.Segmentation.Enabled })},
		{name: "aq3", in: src("320x240", "yuv420p"), args: "-frames:v 40 -aq-mode 3 -deadline realtime -lag-in-frames 0 -error-resilient 1",
			want: want("segmentation", func(p Picture) bool { return p.Header.Segmentation.TemporalUpdate || p.Header.Segmentation.UpdateMap })},
		{name: "lossless", in: src("64x64", "yuv420p"), args: "-frames:v 4 -lossless 1",
			want: want("lossless", func(p Picture) bool { return p.Header.Lossless })},
		{name: "resilient", in: src("320x240", "yuv420p"), args: "-frames:v 20 -error-resilient 1 -frame-parallel 0"},
		{name: "profile1-444", in: src("160x120", "yuv444p"), args: "-frames:v 8"},
		{name: "profile1-440", in: src("160x120", "yuv440p"), args: "-frames:v 8"},
		{name: "profile1-422", in: src("162x122", "yuv422p"), args: "-frames:v 8"},
		{name: "profile1-rgb", in: src("160x120", "gbrp"), args: "-frames:v 8"},
		{name: "profile2-10", in: src("160x120", "yuv420p10le"), args: "-frames:v 8",
			want: want("10 bits", func(p Picture) bool { return p.Header.Profile == 2 && p.Color.BitDepth == 10 })},
		{name: "profile2-12", in: src("160x120", "yuv420p12le"), args: "-frames:v 8",
			want: want("12 bits", func(p Picture) bool { return p.Color.BitDepth == 12 })},
		{name: "profile3", in: src("160x120", "yuv444p10le"), args: "-frames:v 8",
			want: want("profile 3", func(p Picture) bool { return p.Header.Profile == 3 })},
		{name: "odd-size", in: src("97x61", "yuv420p"), args: "-frames:v 8"},
		{name: "temporal-layers", in: src("320x240", "yuv420p"), args: "-frames:v 30 -deadline realtime -lag-in-frames 0 -error-resilient 1 -ts-parameters ts_number_layers=3:ts_target_bitrate=100,150,200:ts_rate_decimator=4,2,1:ts_periodicity=4:ts_layer_id=0,2,1,2:ts_layering_mode=3"},
		{name: "colour", in: src("160x120", "yuv420p"), args: "-frames:v 4 -colorspace bt709 -color_range pc"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			out := filepath.Join(dir, "clip.ivf")
			args := append(append([]string{}, c.in...), vp9...)
			args = append(args, strings.Fields(c.args)...)
			if c.pass2 {
				log := filepath.Join(dir, "pass")
				streamtest.Encode(t, append(append([]string{}, args...), "-pass", "1", "-passlogfile", log, "-f", "ivf", filepath.Join(dir, "first.ivf"))...)
				args = append(args, "-pass", "2", "-passlogfile", log)
			}
			streamtest.Encode(t, append(args, "-f", "ivf", out)...)
			pics := compare(t, out)
			if c.want != nil {
				c.want(t, pics)
			}
		})
	}
}

// want checks that the clip has what it was made to test.
func want(what string, ok func(Picture) bool) func(*testing.T, []Picture) {
	return func(t *testing.T, pics []Picture) {
		t.Helper()
		for _, p := range pics {
			if ok(p) {
				return
			}
		}
		t.Errorf("the clip has no %s", what)
	}
}
