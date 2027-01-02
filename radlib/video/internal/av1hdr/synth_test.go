package av1hdr

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// synth makes valid streams out of random bits, to reach the syntax that
// encoders seldom use: a header is whatever the parser accepts of a random
// run, and ffmpeg has to read the same from it.
type synth struct {
	r        *rand.Rand
	d        Decoder
	density  int // of one bits, in tenths
	pictures int
}

func (s *synth) noise(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		for range 8 {
			b[i] <<= 1
			if s.r.IntN(10) < s.density {
				b[i] |= 1
			}
		}
	}
	return b
}

// trailing cuts b to pos bits and adds trailing_bits.
func trailing(b []byte, pos int) []byte {
	out := append([]byte{}, b[:pos/8]...)
	last := byte(0)
	if pos%8 != 0 {
		last = b[pos/8] &^ (0xff >> (pos % 8))
	}
	return append(out, last|0x80>>(pos%8))
}

// aligned cuts b to pos bits, filled with zeros to a whole byte.
func aligned(b []byte, pos int) []byte {
	out := append([]byte{}, b[:(pos+7)/8]...)
	if pos%8 != 0 {
		out[len(out)-1] &^= 0xff >> (pos % 8)
	}
	return out
}

func (s *synth) sequence(big bool) []byte {
	for {
		s.density = 2 + s.r.IntN(6)
		b := s.noise(400)
		r := &bitReader{b: b}
		seq, err := parseSequence(r)
		if err != nil {
			continue
		}
		w, h := int(seq.MaxFrameWidthMinus1)+1, int(seq.MaxFrameHeightMinus1)+1
		c := &seq.Color
		switch {
		case w < 16 || h < 16 || h > 600:
		case !big && w > 600, big && (w < 1500 || w > 8192):
		// What ffmpeg refuses: unspecified levels and odd colour codes.
		case c.ColorDescriptionPresent && c.MatrixCoefficients == mcIdentity && c.SubsamplingX != 0:
		case c.ChromaSamplePosition == 3:
		case seq.TimingInfoPresent && (seq.Timing.NumUnitsInDisplayTick == 0 || seq.Timing.TimeScale == 0):
		default:
			return trailing(b, r.pos)
		}
	}
}

// tileData writes the tile groups of a frame: every tile a few bytes.
func (s *synth) tileData(t *TileInfo) [][]byte {
	n := t.TileCols * t.TileRows
	var groups [][]byte
	for first := 0; first < n; {
		last := n - 1
		present := n > 1 && s.r.IntN(2) == 0
		if present && first < n-1 {
			last = first + s.r.IntN(n-first)
		}
		if first > 0 {
			present = true
		}
		var bits uint64
		count := 0
		put := func(n int, v uint64) { bits, count = bits<<n|v, count+n }
		if n > 1 {
			if present {
				w := int(t.TileColsLog2 + t.TileRowsLog2)
				put(1, 1)
				put(w, uint64(first))
				put(w, uint64(last))
			} else {
				put(1, 0)
			}
		}
		var g []byte
		for count%8 != 0 {
			put(1, 0)
		}
		for i := count - 8; i >= 0; i -= 8 {
			g = append(g, byte(bits>>i))
		}
		for num := first; num <= last; num++ {
			size := 1 + s.r.IntN(5)
			if num != last {
				for i := range int(t.TileSizeBytes) {
					g = append(g, byte((size-1)>>(8*i)))
				}
			}
			for range size {
				g = append(g, 0x55)
			}
		}
		groups = append(groups, g)
		first = last + 1
	}
	return groups
}

// frame appends one frame to a temporal unit, if one is found.
func (s *synth) frame(unit []byte, key bool) ([]byte, bool) {
	for try := 0; try < 20000; try++ {
		s.density = []int{1, 2, 3, 5, 5, 7, 8}[s.r.IntN(7)]
		if key {
			s.density = 2 + s.r.IntN(3)
		}
		payload := s.noise(700)
		o := obu{typ: obuFrame, end: len(payload)}
		cur, err := s.d.frameHeader(payload, &o)
		if err != nil {
			continue
		}
		h := &cur.pic.Header
		if key && (h.ShowExistingFrame || h.FrameType != KeyFrame || !h.ShowFrame) {
			continue
		}
		if q := s.d.seq; h.UpscaledWidth > int(q.MaxFrameWidthMinus1)+1 || h.FrameHeight > int(q.MaxFrameHeightMinus1)+1 {
			continue // most would be; there is a clip for it
		}
		g := &h.FilmGrain
		if g.NumYPoints > 2 || g.NumCbPoints > 2 || g.NumCrPoints > 2 || !increasing(g.PointYValue[:g.NumYPoints]) ||
			!increasing(g.PointCbValue[:g.NumCbPoints]) || !increasing(g.PointCrValue[:g.NumCrPoints]) {
			continue
		}
		c := &s.d.seq.Color
		if c.SubsamplingX == 1 && c.SubsamplingY == 1 && (g.NumCbPoints == 0) != (g.NumCrPoints == 0) {
			continue
		}
		if t := &h.TileInfo; !h.ShowExistingFrame && t.TileCols*t.TileRows > 64 {
			continue
		}
		pos := cur.parser.r.pos
		// The sizes and types of the OBUs.
		switch {
		case h.ShowExistingFrame:
			unit = appendOBU(unit, obuFrameHeader, trailing(payload, pos))
		case s.r.IntN(2) == 0:
			groups := s.tileData(&h.TileInfo)
			if len(groups) == 1 {
				unit = appendOBU(unit, obuFrame, append(aligned(payload, pos), groups[0]...))
				break
			}
			fallthrough
		default:
			unit = appendOBU(unit, obuFrameHeader, trailing(payload, pos))
			for i, g := range s.tileData(&h.TileInfo) {
				if i > 0 && s.r.IntN(3) == 0 { // a copy of the header
					unit = appendOBU(unit, obuRedundantFrameHeader, trailing(payload, pos))
				}
				unit = appendOBU(unit, obuTileGroup, g)
			}
		}
		return unit, true
	}
	return unit, false
}

func increasing(v []uint8) bool {
	for i := 1; i < len(v); i++ {
		if v[i] <= v[i-1] {
			return false
		}
	}
	return true
}

// stats counts what the random streams reached.
type stats map[string]int

func (c stats) add(p *Picture) {
	h := &p.Header
	for name, ok := range map[string]bool{
		"existing":              h.ShowExistingFrame,
		"existing key":          h.ShowExistingFrame && h.FrameType == KeyFrame,
		"inter":                 h.FrameType == InterFrame,
		"intra only":            h.FrameType == IntraOnlyFrame,
		"switch":                h.FrameType == SwitchFrame,
		"short refs":            h.FrameRefsShortSignaling,
		"size from ref":         h.SizeRef >= 0,
		"frame ids":             h.CurrentFrameID != 0,
		"removal time":          h.BufferRemovalTimePresent,
		"superres":              h.UseSuperres,
		"intrabc":               h.AllowIntrabc,
		"uneven tiles":          !h.TileInfo.UniformTileSpacing && h.TileInfo.TileCols > 1,
		"segmentation":          h.Segmentation.Enabled && h.Segmentation.UpdateData,
		"seg loaded":            h.Segmentation.Enabled && !h.Segmentation.UpdateData,
		"delta lf":              h.DeltaLfPresent,
		"qmatrix":               h.Quantization.UsingQMatrix,
		"lossless":              h.CodedLossless && !h.ShowExistingFrame,
		"restoration":           h.LoopRestoration.UsesLr,
		"skip mode":             h.SkipModePresent,
		"global affine":         slices.Contains(h.GlobalMotion.Type[:], Affine),
		"global shift":          slices.Contains(h.GlobalMotion.Type[:], Translation),
		"grain":                 h.FilmGrain.ApplyGrain,
		"grain from ref":        h.FilmGrain.ApplyGrain && !h.FilmGrain.UpdateGrain && !h.ShowExistingFrame,
		"error resilient inter": h.ErrorResilientMode && h.FrameType == InterFrame,
	} {
		if ok {
			c[name]++
		}
	}
}

// synthStream writes a stream of n temporal units and checks on the way that
// the slots hold what the references mean.
func synthStream(t *testing.T, seed uint64, n int, count stats) [][]byte {
	s := &synth{r: rand.New(rand.NewPCG(seed, 2))}
	s.d.start()
	seqOBU := s.sequence(seed%7 == 3)
	if err := s.d.sequence(seqOBU); err != nil {
		t.Fatal(err)
	}
	var check Decoder
	content := make([]int, NumSlots)
	var refs [numRefFrames]int // the picture behind each reference index
	var packets [][]byte
	for i := range n {
		var unit []byte
		unit = appendOBU(unit, obuTemporalDelimiter, nil)
		if i == 0 {
			unit = appendOBU(unit, obuSequenceHeader, seqOBU)
		}
		unit, ok := s.frame(unit, i == 0)
		if !ok {
			break
		}
		pics, err := s.d.Decode(unit)
		if err != nil || len(pics) != 1 {
			t.Fatalf("seed %d unit %d: %d pictures, %v", seed, i, len(pics), err)
		}
		got, err := check.Decode(unit)
		if err != nil || len(got) != 1 {
			t.Fatalf("seed %d unit %d again: %d pictures, %v", seed, i, len(got), err)
		}
		p := &got[0]
		checkBounds(t, NumSlots, len(unit), p)
		count.add(p)
		h := &p.Header
		for r, ref := range p.Refs {
			if ref.Slot >= 0 && content[ref.Slot] != refs[r] {
				t.Fatalf("seed %d unit %d: reference %d is slot %d with picture %d, want %d", seed, i, r, ref.Slot, content[ref.Slot], refs[r])
			}
		}
		if h.ShowExistingFrame {
			if content[p.ShownSlot] != refs[h.FrameToShowMapIdx] || p.Slot != -1 {
				t.Fatalf("seed %d unit %d: shows the wrong slot", seed, i)
			}
			if h.FrameType == KeyFrame {
				for r := range refs {
					refs[r] = refs[h.FrameToShowMapIdx]
				}
			}
		} else {
			for j, slot := range p.RefSlots {
				if !h.Intra() && content[slot] != refs[h.RefFrameIdx[j]] {
					t.Fatalf("seed %d unit %d: named reference %d", seed, i, j)
				}
			}
			s.pictures++
			content[p.Slot] = s.pictures
			for r := range refs {
				if h.RefreshFrameFlags>>r&1 != 0 {
					refs[r] = s.pictures
				}
			}
		}
		packets = append(packets, unit)
	}
	return packets
}

func TestSynthetic(t *testing.T) {
	_, err := exec.LookPath("ffmpeg")
	ffmpeg := err == nil
	seeds := uint64(150)
	if testing.Short() {
		seeds = 20
	}
	count := stats{}
	for seed := range seeds {
		packets := synthStream(t, seed, 40, count)
		if ffmpeg {
			path := filepath.Join(t.TempDir(), "synth.ivf")
			if err := os.WriteFile(path, streamtest.MakeIVF("AV01", 128, 96, packets), 0o644); err != nil {
				t.Fatal(err)
			}
			compare(t, path)
		}
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	}
	t.Log(count)
	if seeds > 100 {
		for _, what := range []string{"existing", "existing key", "intra only", "switch", "short refs", "size from ref", "frame ids",
			"removal time", "superres", "intrabc", "uneven tiles", "segmentation", "seg loaded", "delta lf", "qmatrix", "lossless",
			"restoration", "skip mode", "global affine", "global shift", "grain", "grain from ref", "error resilient inter"} {
			if count[what] == 0 {
				t.Errorf("no stream reached %q", what)
			}
		}
	}
}
