package h264

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
)

// hostilePacket is one packet with 255 picture parameter sets of junk extra
// bytes each, and then pictures pairs of a changed parameter set and a tiny
// slice, each of them a picture of its own.
func hostilePacket(pictures, junk int) []byte {
	sps := (&SPS{ProfileIdc: 77, LevelIdc: 40, ChromaFormatIdc: 1, BitDepthLuma: 8, BitDepthChroma: 8,
		Log2MaxFrameNum: 4, PicOrderCntType: 2, MaxNumRefFrames: 1, PicWidthInMbs: 1, PicHeightInMapUnits: 1,
		FrameMbsOnly: true, Direct8x8Inference: true, VUI: &VUI{}}).write()
	pps := func(id, extra int, qp int) []byte {
		w := new(bitWriter)
		w.ue(id)
		w.ue(0)
		w.flag(false)
		w.flag(false)
		for range 3 {
			w.ue(0)
		}
		w.u(3, 0)
		w.se(qp)
		w.se(0)
		w.se(0)
		w.u(3, 0)
		b := w.nal(0x68)
		for range extra {
			b = append(b, 0x55)
		}
		return b
	}
	var pkt []byte
	add := func(nal []byte) {
		pkt = append(binary.BigEndian.AppendUint32(pkt, uint32(len(nal))), nal...)
	}
	add(sps)
	for id := 1; id < 256; id++ {
		add(pps(id, junk, 1))
	}
	for i := range pictures {
		add(pps(0, 0, 1+i%2))
		w := new(bitWriter)
		w.ue(0) // first_mb_in_slice
		w.ue(7) // I
		w.ue(0) // pic_parameter_set_id
		w.u(4, 0)
		w.ue(i % 2) // idr_pic_id
		w.u(2, 0)
		w.se(0)
		w.ue(0)
		w.u(8, 0x55)
		add(w.nal(0x65))
	}
	return pkt
}

// A packet of some hundred KB once cost seconds and hundreds of MB: every
// changed parameter set had all of them read again, and every picture kept a
// copy of them.
func TestHostilePacketCost(t *testing.T) {
	for _, c := range []struct {
		name           string
		pictures, junk int
	}{
		{"many pictures", 20000, 0},
		{"many pictures, large parameter sets", 10000, 2000},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := New([]byte{1, 77, 0, 40, 255, 224, 0})
			if err != nil {
				t.Fatal(err)
			}
			pkt := hostilePacket(c.pictures, c.junk)
			var a, b runtime.MemStats
			runtime.ReadMemStats(&a)
			pics, _, err := d.Decode(pkt)
			runtime.ReadMemStats(&b)
			if !errors.Is(err, ErrData) {
				t.Errorf("err = %v, want ErrData", err)
			}
			if len(pics) > maxPictures {
				t.Errorf("%d pictures of one packet, want at most %d", len(pics), maxPictures)
			}
			if got, most := (b.TotalAlloc-a.TotalAlloc)>>20, uint64(len(pkt)>>20+32); got > most {
				t.Errorf("a packet of %d bytes had %d MiB allocated, want at most %d", len(pkt), got, most)
			}
		})
	}
}

// Parameter sets of a size that no encoder makes are refused before they are
// read.
func TestHugeParameterSets(t *testing.T) {
	d, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []byte{0x67, 0x68} {
		nal := append([]byte{typ}, make([]byte, 1<<15)...)
		if err := d.parameters(nal); !errors.Is(err, ErrData) {
			t.Errorf("NAL type %d of %d bytes: err = %v, want ErrData", typ&31, len(nal), err)
		}
	}
}

// A slice has to begin inside of its picture, and a picture has no more slices
// than macroblocks.
func TestSlicesOutside(t *testing.T) {
	sps := &SPS{ProfileIdc: 77, LevelIdc: 40, ChromaFormatIdc: 1, BitDepthLuma: 8, BitDepthChroma: 8,
		Log2MaxFrameNum: 4, PicOrderCntType: 2, MaxNumRefFrames: 1, PicWidthInMbs: 2, PicHeightInMapUnits: 2,
		FrameMbsOnly: true, Direct8x8Inference: true, VUI: &VUI{}}
	find := func(uint8) (*SPS, *PPS, error) { return sps, &PPS{NumRefIdxL0Default: 1, NumRefIdxL1Default: 1}, nil }
	slice := func(first int, field bool) []byte {
		w := new(bitWriter)
		w.ue(first)
		w.ue(7) // I
		w.ue(0)
		w.u(4, 0) // frame_num
		if !sps.FrameMbsOnly {
			w.flag(field)
			if field {
				w.flag(false)
			}
		}
		w.ue(0) // idr_pic_id
		w.u(2, 0)
		w.u(8, 0x55)
		return w.nal(0x65)
	}
	for _, c := range []struct {
		what               string
		first              int
		progressive, mbaff bool
		field, good        bool
	}{
		{"the last macroblock", 3, true, false, false, true},
		{"after the last", 4, true, false, false, false},
		{"far outside", 1 << 30, true, false, false, false},
		{"the last of an interlaced frame", 7, false, false, false, true},
		{"the last of a field", 3, false, false, true, true},
		{"after the last of a field", 4, false, false, true, false},
		{"the last pair", 3, false, true, false, true},
		{"after the last pair", 4, false, true, false, false},
	} {
		sps.FrameMbsOnly, sps.MbAdaptiveFrameField = c.progressive, c.mbaff
		_, _, _, _, err := parseSlice(slice(c.first, c.field), nil, find)
		if (err == nil) != c.good || err != nil && !errors.Is(err, ErrData) {
			t.Errorf("%s: %v", c.what, err)
		}
	}
}

func TestTooManySlices(t *testing.T) {
	pkt := hostilePacket(1, 0) // one macroblock
	d, err := New([]byte{1, 77, 0, 40, 0xff, 0xe0, 0})
	if err != nil {
		t.Fatal(err)
	}
	last := pkt
	for b := pkt; len(b) > 4; b = b[4+binary.BigEndian.Uint32(b):] {
		last = b
	}
	pkt = append(pkt, last...)
	pics, _, err := d.Decode(pkt)
	if !errors.Is(err, ErrData) || len(pics) != 1 || len(pics[0].Slices) != 1 {
		t.Errorf("%d pictures, %v", len(pics), err)
	}
}

// A slice whose quantizer, with that of its parameter set, is out of range, or
// with nothing after its header, doesn't go to a driver.
func TestSliceRefused(t *testing.T) {
	sps := &SPS{BitDepthLuma: 10, BitDepthChroma: 8, ChromaFormatIdc: 1, Log2MaxFrameNum: 4, PicOrderCntType: 2, PicWidthInMbs: 1, PicHeightInMapUnits: 1, FrameMbsOnly: true}
	for _, c := range []struct {
		name            string
		init, delta     int
		cabac           bool
		initQs, deltaQs int // of an SI slice if one isn't 0
		data            string
		good            bool
	}{
		{"most", 10, 15, false, 0, 0, "01", true},
		{"above", 10, 16, false, 0, 0, "01", false},
		{"least", -10, -28, false, 0, 0, "01", true},
		{"below", -10, -29, false, 0, 0, "01", false},
		{"most QS", 0, 0, false, 5, 20, "01", true},
		{"QS above", 0, 0, false, 5, 21, "01", false},
		{"least QS", 0, 0, false, -6, -20, "01", true},
		{"QS below", 0, 0, false, -6, -21, "01", false},
		{"no data", 0, 0, false, 0, 0, "", false},
		{"alignment only", 0, 0, true, 0, 0, "aligned", false},
		{"CABAC", 0, 0, true, 0, 0, "aligned01", true},
	} {
		pps := &PPS{PicInitQpMinus26: int8(c.init), PicInitQsMinus26: int8(c.initQs), EntropyCodingMode: c.cabac}
		w := new(bitWriter)
		w.ue(0)
		if c.initQs != 0 {
			w.ue(SliceSI)
		} else {
			w.ue(SliceI)
		}
		w.ue(0)
		w.u(4, 0)
		w.ue(0)
		w.u(2, 0)
		w.se(c.delta)
		if c.initQs != 0 {
			w.se(c.deltaQs)
		}
		data, aligned := strings.CutPrefix(c.data, "aligned")
		for aligned && w.n%8 != 0 {
			w.u(1, 1)
		}
		for _, b := range data {
			w.u(1, int(b-'0'))
		}
		_, _, _, _, err := parseSlice(w.nal(0x65), nil, func(uint8) (*SPS, *PPS, error) { return sps, pps, nil })
		if c.good && err != nil || !c.good && !errors.Is(err, ErrData) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
