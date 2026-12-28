package av1hdr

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
		s += fmt.Sprintf(" existing %d type %d refresh %02x free %v", h.FrameToShowMapIdx, h.FrameType, h.RefreshFrameFlags, p.Free)
		if h.FilmGrain.ApplyGrain {
			s += fmt.Sprintf("\n  grain %+v", h.FilmGrain)
		}
		return s
	}
	s += fmt.Sprintf(" type %d refs %v refresh %02x free %v", h.FrameType, p.RefSlots, h.RefreshFrameFlags, p.Free)
	s += fmt.Sprintf("\n  layer %d/%d showable %v resilient %v screen %v intmv %v intrabc %v order %d hints %v bias %02x primary %d",
		h.TemporalID, h.SpatialID, h.ShowableFrame, h.ErrorResilientMode, h.AllowScreenContentTools, h.ForceIntegerMV, h.AllowIntrabc,
		h.OrderHint, h.OrderHints, h.RefFrameSignBias, h.PrimaryRefFrame)
	s += fmt.Sprintf("\n  size %d/%d render %dx%d superres %v %d mi %dx%d sizeref %d hp %v filter %d motion %v refmvs %v endcdf %v",
		h.FrameWidth, h.UpscaledWidth, h.RenderWidth, h.RenderHeight, h.UseSuperres, h.SuperresDenom, h.MiCols, h.MiRows, h.SizeRef,
		h.AllowHighPrecisionMV, h.InterpolationFilter, h.IsMotionModeSwitchable, h.UseRefFrameMVs, !h.DisableFrameEndUpdateCdf)
	s += fmt.Sprintf("\n  tiles %+v", h.TileInfo)
	s += fmt.Sprintf("\n  q %+v dq %v %d dlf %v %d %v lossless %v %v", h.Quantization, h.DeltaQPresent, h.DeltaQRes,
		h.DeltaLfPresent, h.DeltaLfRes, h.DeltaLfMulti, h.CodedLossless, h.AllLossless)
	if h.Segmentation.Enabled {
		s += fmt.Sprintf("\n  seg %+v", h.Segmentation)
	}
	s += fmt.Sprintf("\n  lf %+v\n  cdef %+v\n  lr %+v", h.LoopFilter, h.CDEF, h.LoopRestoration)
	s += fmt.Sprintf("\n  tx %d select %v skip %v %v warped %v reduced %v", h.TxMode, h.ReferenceSelect, h.SkipModePresent, h.SkipModeFrame,
		h.AllowWarpedMotion, h.ReducedTxSet)
	if h.GlobalMotion.Type != [totalRefsPerFrame]uint8{} {
		s += fmt.Sprintf("\n  gm %v %v", h.GlobalMotion.Type, h.GlobalMotion.Params)
	}
	if h.FilmGrain.ApplyGrain {
		s += fmt.Sprintf("\n  grain %+v", h.FilmGrain)
	}
	s += fmt.Sprintf("\n  info %+v", p.Info)
	s += fmt.Sprintf("\n  header %d+%d tiles", p.HeaderOffset, p.HeaderSize)
	for _, t := range p.Tiles {
		s += fmt.Sprintf(" %d,%d:%d+%d", t.Row, t.Col, t.Offset, t.Size)
	}
	return s
}

func describeStream(packets [][]byte) (string, error) {
	var d Decoder
	var out strings.Builder
	seq := (*SequenceHeader)(nil)
	for n, packet := range packets {
		pics, err := d.Decode(packet)
		if s := d.Sequence(); s != seq {
			if seq == nil {
				fmt.Fprintf(&out, "sequence %+v\n", *s)
			}
			seq = s
		}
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
			got, err := describeStream(streamtest.ReadIVF(t, clip))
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
