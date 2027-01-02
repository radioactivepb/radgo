package h265

import (
	"errors"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// A driver takes the numbers of the parameter sets for good, so what doesn't
// fit together is refused before.
func TestSPSCheck(t *testing.T) {
	good := func() *SPS {
		// Blocks of 8 to 64, transforms of 4 to 32.
		return &SPS{ChromaFormatIDC: 1, PicWidthInLumaSamples: 64, PicHeightInLumaSamples: 64,
			Log2DiffMaxMinLumaCodingBlockSize: 3, Log2DiffMaxMinLumaTransformBlockSize: 3,
			MaxTransformHierarchyDepthInter: 4, MaxTransformHierarchyDepthIntra: 4,
			PCMEnabledFlag: true, PCMSampleBitDepthLumaMinus1: 7, PCMSampleBitDepthChromaMinus1: 7, Log2DiffMaxMinPCMLumaCodingBlockSize: 2}
	}
	if err := good().check(); err != nil {
		t.Fatal(err)
	}
	for what, change := range map[string]func(s *SPS){
		"blocks of 8 only": func(s *SPS) {
			s.Log2DiffMaxMinLumaCodingBlockSize, s.Log2DiffMaxMinLumaTransformBlockSize, s.PCMEnabledFlag = 0, 1, false
			s.MaxTransformHierarchyDepthInter, s.MaxTransformHierarchyDepthIntra = 0, 0
		},
		"split too often":              func(s *SPS) { s.Log2DiffMaxMinLumaCodingBlockSize = 2 },
		"PCM below the smallest block": func(s *SPS) { s.Log2MinLumaCodingBlockSizeMinus3 = 1; s.Log2DiffMaxMinLumaCodingBlockSize = 2 },
		"PCM of 64":                    func(s *SPS) { s.Log2MinPCMLumaCodingBlockSizeMinus3 = 1 },
		"PCM of 9 bits":                func(s *SPS) { s.PCMSampleBitDepthLumaMinus1 = 8 },
		"chroma of 9 bits":             func(s *SPS) { s.PCMSampleBitDepthChromaMinus1 = 8 },
	} {
		s := good()
		change(s)
		if err := s.check(); !errors.Is(err, ErrData) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestPPSCheck(t *testing.T) {
	// 8 bits, blocks of 8 to 16, transforms of 4 to 16.
	s := &SPS{ChromaFormatIDC: 1, PicWidthInLumaSamples: 64, PicHeightInLumaSamples: 64,
		Log2DiffMaxMinLumaCodingBlockSize: 1, Log2DiffMaxMinLumaTransformBlockSize: 2}
	good := &PPS{InitQpMinus26: -26, DiffCuQpDeltaDepth: 1, DiffCuChromaQpOffsetDepth: 1, Log2ParallelMergeLevelMinus2: 2,
		Log2MaxTransformSkipBlockSizeMinus2: 2, ChromaQpOffsetListEnabledFlag: true}
	if err := good.Check(s); err != nil {
		t.Fatal(err)
	}
	for what, change := range map[string]func(p *PPS){
		"init_qp":         func(p *PPS) { p.InitQpMinus26 = -27 },
		"delta depth":     func(p *PPS) { p.DiffCuQpDeltaDepth = 2 },
		"chroma depth":    func(p *PPS) { p.DiffCuChromaQpOffsetDepth = 2 },
		"merge level":     func(p *PPS) { p.Log2ParallelMergeLevelMinus2 = 3 },
		"transform skip":  func(p *PPS) { p.Log2MaxTransformSkipBlockSizeMinus2 = 3 },
		"SAO, luma":       func(p *PPS) { p.Log2SaoOffsetScaleLuma = 1 },
		"SAO, chroma":     func(p *PPS) { p.Log2SaoOffsetScaleChroma = 1 },
		"cross component": func(p *PPS) { p.CrossComponentPredictionEnabledFlag = true },
		"tiles":           func(p *PPS) { p.TilesEnabledFlag, p.NumTileColumnsMinus1 = true, 9 },
	} {
		p := *good
		change(&p)
		if err := p.Check(s); !errors.Is(err, ErrData) {
			t.Errorf("%s: %v", what, err)
		}
	}
	s.ChromaFormatIDC = 0
	if err := good.Check(s); !errors.Is(err, ErrData) {
		t.Errorf("chroma offsets without chroma: %v", err)
	}
}

// A packet of nothing but small slices doesn't take many times its size.
func TestManySlices(t *testing.T) {
	track, packets := readClip(t, "testdata/slices.mp4")
	d, err := NewDecoder(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	first := packets[0].Data
	var p []byte
	for len(p) < 4<<20 { // each has the picture anew, with a few slices
		for b := first; len(b) > 4; {
			n := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
			u := b[4:][:n]
			b = b[4+n:]
			if kind, _, _, _ := nalHeader(u); kind.slice() {
				u = u[:min(len(u), 40)]
				p = append(append(p, 0, 0, 0, byte(len(u))), u...)
			}
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	pics, err := d.Decode(media.Packet{Data: p})
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrData) {
		t.Errorf("%v, want ErrData", err)
	}
	total := 0
	for _, p := range pics {
		total += len(p.Slices)
	}
	if len(pics) == 0 || len(pics) > maxPictures || total > maxSlices {
		t.Errorf("%d pictures with %d slices", len(pics), total)
	}
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 64 {
		t.Errorf("a packet of %d MiB had %d MiB allocated", len(p)>>20, got)
	}
}

// A slice whose quantizer, with that of its parameter set, is out of range, or
// with nothing after its header, doesn't go to a driver.
func TestSliceRefused(t *testing.T) {
	n := 0
	for _, clip := range seeds(t) {
		sets := &Sets{}
		for _, nal := range clip {
			switch typ, _, _, _ := nalHeader(nal); {
			case typ == SPSNUT:
				if p, err := ParseSPS(nal); err == nil {
					sets.SPS[p.SPSSeqParameterSetID] = p
				}
			case typ == PPSNUT:
				if p, err := ParsePPS(nal); err == nil {
					sets.PPS[p.PPSPicParameterSetID] = p
				}
			case typ.slice():
				h, err := ParseSliceHeader(nal, sets, nil)
				if err != nil || h.DependentSliceSegmentFlag {
					continue
				}
				n++
				plain := append(nal[:2:2], unescape(nil, nal[2:])...)
				for _, end := range []string{"", "\x80", "\x80\x00\x00"} {
					short := append(plain[:h.HeaderSize:h.HeaderSize], end...)
					if len(unescape(nil, short[2:])) != len(short)-2 {
						continue // it would need escapes
					}
					if _, err := ParseSliceHeader(short, sets, nil); !errors.Is(err, ErrData) {
						t.Errorf("header and %q: %v", end, err)
					}
				}
				pps := sets.PPS[h.SlicePicParameterSetID]
				low := -26 - 6*int(sets.SPS[pps.PPSSeqParameterSetID].BitDepthLumaMinus8)
				for _, c := range []struct {
					qp   int
					good bool
				}{{25, true}, {26, false}, {low, true}, {low - 1, false}} {
					changed := *pps
					changed.InitQpMinus26 = int8(c.qp - int(h.SliceQpDelta))
					with := *sets
					with.PPS[h.SlicePicParameterSetID] = &changed
					if _, err := ParseSliceHeader(nal, &with, nil); c.good && err != nil || !c.good && !errors.Is(err, ErrData) {
						t.Errorf("a quantizer of 26%+d: %v", c.qp, err)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Error("no slices")
	}
}
