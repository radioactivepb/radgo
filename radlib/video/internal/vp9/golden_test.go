package vp9

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

var update = flag.Bool("update", false, "rewrite the expected values")

// describe writes the values of a picture that a decoder is told.
func describe(p *Picture) string {
	h := &p.Header
	s := fmt.Sprintf("%dx%d@%d+%d slot %d", p.Width, p.Height, p.Offset, p.Size, p.Slot)
	if p.Show {
		s += fmt.Sprintf(" show %d", p.ShownSlot)
	}
	if h.ShowExistingFrame {
		return s + " existing"
	}
	s += fmt.Sprintf(" type %d intra %v resilient %v refs %v refresh %02x bias %x free %v",
		h.FrameType, h.IntraOnly, h.ErrorResilientMode, p.RefSlots, h.RefreshFrameFlags, h.RefFrameSignBias, p.Free)
	s += fmt.Sprintf("\n  profile %d color %+v render %dx%d sizeref %d hp %v filter %d ctx %v/%v/%d reset %d prevmvs %v lossless %v",
		h.Profile, h.Color, h.RenderWidth, h.RenderHeight, h.SizeRef, h.AllowHighPrecisionMV, h.InterpolationFilter,
		h.RefreshFrameContext, h.FrameParallelDecodingMode, h.FrameContextIdx, h.ResetFrameContext, h.UsePrevFrameMVs, h.Lossless)
	s += fmt.Sprintf("\n  lf %+v\n  q %+v tiles log2 %d %d header %d+%d",
		h.LoopFilter, h.Quantization, h.TileColsLog2, h.TileRowsLog2, h.UncompressedSize, h.CompressedSize)
	if h.Segmentation.Enabled {
		s += fmt.Sprintf("\n  seg %+v", h.Segmentation)
	}
	s += "\n  tiles"
	for _, t := range p.Tiles {
		s += fmt.Sprintf(" %d,%d:%d+%d", t.Row, t.Col, t.Offset, t.Size)
	}
	return s
}

func describeStream(t testing.TB, packets [][]byte) (string, error) {
	var d Decoder
	var out strings.Builder
	for n, packet := range packets {
		pics, err := d.Decode(packet)
		for i := range pics {
			fmt.Fprintf(&out, "packet %d: %s\n", n, describe(&pics[i]))
		}
		if err != nil {
			return out.String(), fmt.Errorf("packet %d: %w", n, err)
		}
	}
	return out.String(), nil
}

// TestGolden checks the stored clips, made by testdata/make.sh, against the
// stored values, which TestFFmpeg's comparison has passed.
func TestGolden(t *testing.T) {
	clips, err := filepath.Glob("testdata/*.ivf")
	if err != nil || len(clips) == 0 {
		t.Fatal("no clips", err)
	}
	for _, clip := range clips {
		t.Run(filepath.Base(clip), func(t *testing.T) {
			got, err := describeStream(t, streamtest.ReadIVF(t, clip))
			if err != nil {
				t.Fatal(err)
			}
			want := strings.TrimSuffix(clip, ".ivf") + ".txt"
			if *update {
				if err := os.WriteFile(want, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(want)
			if err != nil {
				t.Fatal(err)
			}
			w := strings.ReplaceAll(string(data), "\r\n", "\n")
			if got != w {
				gl, wl := strings.Split(got, "\n"), strings.Split(w, "\n")
				for i := range min(len(gl), len(wl)) {
					if gl[i] != wl[i] {
						t.Fatalf("line %d:\n got %s\nwant %s", i+1, gl[i], wl[i])
					}
				}
				t.Fatalf("%d lines, want %d", len(gl), len(wl))
			}
		})
	}
}

// TestStoredAgainstFFmpeg compares the stored clips with ffmpeg's trace too.
func TestStoredAgainstFFmpeg(t *testing.T) {
	streamtest.HaveFFmpeg(t)
	clips, _ := filepath.Glob("testdata/*.ivf")
	for _, clip := range clips {
		t.Run(filepath.Base(clip), func(t *testing.T) { compare(t, clip) })
	}
}
