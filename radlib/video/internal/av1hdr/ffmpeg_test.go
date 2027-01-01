package av1hdr

import (
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// TestFFmpeg encodes clips with libaom and SVT-AV1 and compares the headers
// with ffmpeg's reading of them.
func TestFFmpeg(t *testing.T) {
	streamtest.HaveFFmpeg(t)
	aom := "-c:v libaom-av1 -cpu-used 6 -row-mt 0 -threads 1 -b:v 200k"
	svt := "-c:v libsvtav1 -preset 10 -b:v 200k"
	for _, c := range []struct {
		name string
		size string // of the source, with its duration
		pix  string
		args string
		want func(t *testing.T, pics []Picture)
	}{
		{name: "plain", size: "320x240", args: aom + " -frames:v 30 -g 8"},
		{name: "altref", size: "320x240:duration=1", args: aom + " -g 60 -auto-alt-ref 1 -lag-in-frames 19",
			want: want("a shown existing frame", func(p Picture) bool { return p.Header.ShowExistingFrame })},
		{name: "tiles", size: "1024x512", args: aom + " -frames:v 6 -tile-columns 2 -tile-rows 1",
			want: want("tiles", func(p Picture) bool { return len(p.Tiles) == 8 })},
		{name: "tilegroups", size: "1024x512", args: aom + " -frames:v 6 -aom-params tile-columns=2:tile-rows=2:num-tile-groups=4",
			want: want("tiles", func(p Picture) bool { return len(p.Tiles) == 16 })},
		{name: "tilesizes", size: "1024x512", args: aom + " -frames:v 6 -aom-params tile-width=3,5,8:tile-height=2,6",
			want: want("uneven tiles", func(p Picture) bool { return !p.Header.TileInfo.UniformTileSpacing })},
		{name: "grain", size: "320x240", args: aom + " -frames:v 30 -aom-params film-grain-test=1",
			want: want("film grain", func(p Picture) bool { return p.Header.FilmGrain.ApplyGrain })},
		{name: "grain-denoise", size: "320x240", args: aom + " -frames:v 20 -denoise-noise-level 30",
			want: want("film grain", func(p Picture) bool { return p.Header.FilmGrain.ApplyGrain })},
		{name: "grain-chroma", size: "320x240", args: aom + " -frames:v 20 -aom-params film-grain-test=12",
			want: want("film grain", func(p Picture) bool { return p.Header.FilmGrain.ApplyGrain })},
		{name: "10bit", size: "320x240", pix: "yuv420p10le", args: aom + " -frames:v 8"},
		{name: "12bit-422", size: "162x122", pix: "yuv422p12le", args: aom + " -frames:v 6"},
		{name: "444", size: "160x120", pix: "yuv444p", args: aom + " -frames:v 6"},
		{name: "gray", size: "160x120", pix: "gray", args: aom + " -frames:v 6"},
		{name: "rgb", size: "160x120", pix: "gbrp", args: aom + " -frames:v 4"},
		{name: "screen", size: "640x360", args: aom + " -frames:v 8 -aom-params tune-content=screen:enable-intrabc=1",
			want: want("screen content tools", func(p Picture) bool { return p.Header.AllowScreenContentTools })},
		{name: "still", size: "320x240", args: aom + " -frames:v 1 -still-picture 1",
			want: want("reduced still picture header", func(p Picture) bool { return p.Sequence.ReducedStillPictureHeader })},
		{name: "lossless", size: "64x64", args: aom + " -frames:v 6 -aom-params lossless=1",
			want: want("lossless", func(p Picture) bool { return p.Header.AllLossless })},
		{name: "aq", size: "320x240", args: aom + " -frames:v 20 -aq-mode 1",
			want: want("segmentation", func(p Picture) bool { return p.Header.Segmentation.Enabled })},
		{name: "aq-cyclic", size: "320x240", args: aom + " -frames:v 30 -aq-mode 3 -usage realtime -lag-in-frames 0",
			want: want("segmentation", func(p Picture) bool { return p.Header.Segmentation.Enabled })},
		{name: "qm", size: "320x240", args: aom + " -frames:v 10 -aom-params enable-qm=1:deltaq-mode=1:delta-lf-mode=1:enable-chroma-deltaq=1",
			want: want("quantizer matrices", func(p Picture) bool { return p.Header.Quantization.UsingQMatrix })},
		{name: "sb128", size: "320x240", args: aom + " -frames:v 8 -aom-params sb-size=128"},
		{name: "resilient", size: "320x240", args: aom + " -frames:v 20 -aom-params error-resilient=1:cdf-update-mode=2"},
		{name: "no-order-hint", size: "320x240", args: aom + " -frames:v 20 -aom-params enable-order-hint=0"},
		{name: "timing", size: "320x240", args: aom + " -frames:v 20 -aom-params timing-info=model",
			want: want("a decoder model", func(p Picture) bool { return p.Sequence.DecoderModelInfoPresent })},
		{name: "timing-constant", size: "320x240", args: aom + " -frames:v 8 -aom-params timing-info=constant"},
		{name: "warped", size: "480x360", args: aom + " -frames:v 20 -cpu-used 2 -b:v 800k -vf rotate=0.01*n,crop=320:240,noise=alls=4 -aom-params enable-global-motion=1:enable-warped-motion=1"},
		{name: "svt", size: "320x240:duration=2", args: svt + " -g 30",
			want: want("a shown existing frame", func(p Picture) bool { return p.Header.ShowExistingFrame })},
		{name: "svt-grain", size: "320x240", args: svt + " -frames:v 30 -svtav1-params film-grain=20",
			want: want("film grain", func(p Picture) bool { return p.Header.FilmGrain.ApplyGrain })},
		{name: "svt-tiles-10bit", size: "1024x512", pix: "yuv420p10le", args: svt + " -frames:v 10 -svtav1-params tile-columns=2:tile-rows=1",
			want: want("tiles", func(p Picture) bool { return len(p.Tiles) == 8 })},
		{name: "svt-superres", size: "640x360", args: svt + " -frames:v 20 -svtav1-params superres-mode=1:superres-denom=14:superres-kf-denom=12"},
		{name: "svt-screen", size: "640x360", args: svt + " -frames:v 20 -svtav1-params scm=1"},
		{name: "svt-lowdelay", size: "320x240", args: svt + " -frames:v 30 -svtav1-params pred-struct=1:enable-dlf=1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "clip.ivf")
			size, duration, timed := strings.Cut(c.size, ":duration=")
			source := "testsrc2=rate=30:size=" + size
			if timed {
				source += ":duration=" + duration
			}
			pix := c.pix
			if pix == "" {
				pix = "yuv420p"
			}
			args := []string{"-f", "lavfi", "-i", source, "-pix_fmt", pix}
			args = append(args, strings.Fields(c.args)...)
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
