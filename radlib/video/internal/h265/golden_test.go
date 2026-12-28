package h265

// What the decoder says of the clips, kept so that a change shows where ffmpeg
// is not at hand. "go test -run TestGolden -update" writes the files again; do
// that only after TestFFmpegTrace and TestFFmpegOrder pass.

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the golden files")

func describe(t *testing.T, file string) []byte {
	track, packets := readClip(t, file)
	c, pics := play(t, track.CodecPrivate, packets)
	var b bytes.Buffer
	s := pics[0].SPS
	luma, chroma := s.BitDepth()
	x, y, w, h := s.Crop()
	depth, err := ReorderDepth(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "profile %d level %d chroma %d depth %d/%d size %dx%d crop %d,%d %dx%d ctb %d dpb %d reorder %d scaling %v\n",
		s.ProfileTierLevel.GeneralProfileIDC, s.ProfileTierLevel.Level(), s.ChromaFormatIDC, luma, chroma,
		s.PicWidthInLumaSamples, s.PicHeightInLumaSamples, x, y, w, h, s.CtbSize(), s.DPBSize(), depth,
		s.ScalingLists != nil)
	refs := func(list []Ref) string {
		var out []string
		for _, r := range list {
			out = append(out, fmt.Sprintf("%d@%d", r.POC, r.Slot))
		}
		return strings.Join(out, " ")
	}
	outputs := func(list []Output) string {
		var out []string
		for _, o := range list {
			out = append(out, fmt.Sprintf("%d@%d", o.POC, o.Slot))
		}
		return strings.Join(out, " ")
	}
	for _, p := range pics {
		sh := p.Slices[0].Header
		fmt.Fprintf(&b, "type %d/%d poc %d slot %d slices %d slice %d header %d rpsbits %d deltas %d before [%s] after [%s] lt [%s] held %d show [%s|%s] struct %d\n",
			p.NALType, p.TemporalID, p.Info.PicOrderCntVal, p.Slot, len(p.Slices), sh.SliceType, sh.HeaderSize,
			p.Info.NumBitsForSTRefPicSetInSlice, p.Info.NumDeltaPocsOfRefRpsIdx,
			refs(p.StCurrBefore), refs(p.StCurrAfter), refs(p.LtCurr), len(p.References),
			outputs(p.Before), outputs(p.After), p.PicStruct)
	}
	fmt.Fprintln(&b, "shown", c.shown)
	return b.Bytes()
}

func TestGolden(t *testing.T) {
	for _, file := range clips(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			got := describe(t, file)
			golden := strings.TrimSuffix(file, ".mp4") + ".golden"
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			// A checkout on Windows may end lines otherwise.
			want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
			g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
			for i := range max(len(g), len(w)) {
				if i >= len(g) || i >= len(w) || g[i] != w[i] {
					t.Fatalf("line %d differs:\n%s", i+1, strings.Join(g[i:min(i+3, len(g))], "\n"))
				}
			}
		})
	}
}
