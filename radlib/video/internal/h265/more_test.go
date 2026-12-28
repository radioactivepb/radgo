package h265

import (
	"bytes"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func TestScalingLists(t *testing.T) {
	// The default lists: flat for 4x4, rising along the diagonals above.
	d := defaultLists
	if d.ScalingList4x4[3] != [16]uint8{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16} {
		t.Error("4x4", d.ScalingList4x4[3])
	}
	if d.ScalingList8x8[0][63] != 115 || d.ScalingList8x8[3][63] != 91 || d.ScalingList32x32[1][63] != 91 ||
		d.ScalingList16x16[2][0] != 16 || d.ScalingListDCCoef32x32[1] != 16 {
		t.Error("corners", d.ScalingList8x8[0])
	}
	s, err := ParseSPS(synthSPS())
	if err != nil {
		t.Fatal(err)
	}
	l := s.ScalingLists
	switch {
	case l.ScalingList4x4[0][0] != 5 || l.ScalingList4x4[0][15] != 20:
		t.Error("coded 4x4", l.ScalingList4x4[0])
	case l.ScalingList4x4[2] != d.ScalingList4x4[2] || l.ScalingList8x8[0] != d.ScalingList8x8[0]:
		t.Error("default by prediction")
	case l.ScalingList16x16[4] != l.ScalingList16x16[2] || l.ScalingListDCCoef16x16[4] != l.ScalingListDCCoef16x16[2]:
		t.Error("copy two lists back")
	case l.ScalingList32x32[1] != l.ScalingList32x32[0] || l.ScalingListDCCoef32x32[1] != l.ScalingListDCCoef32x32[0]:
		t.Error("copy of 32x32")
	case l.ScalingListDCCoef32x32[0] != 8+5-3:
		t.Error("dc", l.ScalingListDCCoef32x32)
	}
}

func TestPredictedSets(t *testing.T) {
	s, err := ParseSPS(synthSPS())
	if err != nil {
		t.Fatal(err)
	}
	// The sets of rpsSets, worked out by hand from 7.4.8.
	want := [][2][]int32{
		{{-1, -3}, {2}},
		{{-1, -2, -4}, {1}},
		{{-1}, {2, 3, 4}},
		{{-2, -3}, {1, 2}},
	}
	for i, set := range s.ShortTermRefPicSets {
		neg, pos := set.DeltaPocS0[:set.NumNegativePics], set.DeltaPocS1[:set.NumPositivePics]
		if !equal(neg, want[i][0]) || !equal(pos, want[i][1]) {
			t.Errorf("set %d: %v %v, want %v", i, neg, pos, want[i])
		}
	}
	// Vulkan's differences follow.
	if s1 := s.ShortTermRefPicSets[1]; s1.DeltaPocS0Minus1[2] != 1 || s1.DeltaPocS1Minus1[0] != 0 {
		t.Errorf("differences %v %v", s1.DeltaPocS0Minus1, s1.DeltaPocS1Minus1)
	}
}

func equal(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTiles(t *testing.T) {
	s, err := ParseSPS(synthSPS())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pps           []byte
		width, height []int
	}{
		{synthPPS(), []int{4, 5, 7}, []int{5, 7}},
		{synthPPS2(), []int{4, 4, 4, 4}, []int{4, 4, 4}},
	} {
		p, err := ParsePPS(tc.pps)
		if err != nil {
			t.Fatal(err)
		}
		w, h, err := p.Tiles(s)
		if err != nil || !equalInts(w, tc.width) || !equalInts(h, tc.height) {
			t.Errorf("tiles %v %v %v, want %v %v", w, h, err, tc.width, tc.height)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The same stream with start codes, without an hvcC.
func TestByteStream(t *testing.T) {
	track, packets := readClip(t, "testdata/opengop.mp4")
	want, _ := play(t, track.CodecPrivate, packets)
	c, err := ParseConfig(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range packets {
		nals, err := splitLength(nil, p.Data, c.LengthSize)
		if err != nil {
			t.Fatal(err)
		}
		var b []byte
		for _, n := range nals {
			b = append(b, byteStream(p.Data[n.Offset:n.Offset+n.Size])...)
			b = append(b, 0, 0) // trailing zeros
		}
		packets[i].Data = b
	}
	// Each slice's place in the packet is that of its NAL unit.
	got, pics := play(t, nil, packets)
	if !equal(got.shown, want.shown) {
		t.Errorf("shown %v, want %v", got.shown, want.shown)
	}
	for i, p := range pics {
		for _, s := range p.Slices {
			data := packets[i].Data
			if typ, _, _, ok := nalHeader(data[s.Offset : s.Offset+s.Size]); !ok || typ != p.NALType ||
				!bytes.HasSuffix(data[:s.Offset], startCode) {
				t.Fatalf("picture %d: slice at %d", i, s.Offset)
			}
		}
	}
}

// Parameter sets keep their pointers while the stream repeats them.
func TestSetsAreKept(t *testing.T) {
	track, packets := readClip(t, "testdata/opengop.mp4")
	d, err := NewDecoder(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	sps, pps := d.Sets().SPS[0], d.Sets().PPS[0]
	if sps == nil || pps == nil {
		t.Fatal("no sets from the hvcC")
	}
	for _, p := range packets {
		pics, err := d.Decode(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, pic := range pics {
			if pic.SPS != sps || pic.PPS != pps {
				t.Fatal("another pointer for the same set")
			}
		}
	}
}

func TestReorderDepth(t *testing.T) {
	for file, want := range map[string]int{"opengop": 2, "refresh": 0, "idr": 2} {
		track, _ := readClip(t, "testdata/"+file+".mp4")
		got, err := ReorderDepth(track.CodecPrivate)
		if err != nil || got != want {
			t.Errorf("%s: %d, %v, want %d", file, got, err, want)
		}
	}
	for _, bad := range [][]byte{nil, {1, 2, 3}, make([]byte, 23)} {
		if _, err := ReorderDepth(bad); !errors.Is(err, ErrData) {
			t.Errorf("%x: %v", bad, err)
		}
	}
}

// A recovery point is another place to begin at; what comes before its count
// is not shown.
func TestRecoveryPoint(t *testing.T) {
	sets := bufferSets(3, 0, 0)
	d, err := NewDecoder(byteStream(sets...))
	if err != nil {
		t.Fatal(err)
	}
	// recovery_point with recovery_poc_cnt 2.
	sei := &writer{}
	sei.u(8, 6)
	sei.u(8, 1)
	sei.se(2)
	sei.f(0, 0)
	sei.trailing()
	sei.trailing()
	var shown []int32
	var made int
	for i, f := range []frame{
		{t: TrailR, poc: 5, refs: []int{4}},
		{t: TrailR, poc: 6, refs: []int{5}},
		{t: TrailR, poc: 7, refs: []int{6}},
		{t: TrailR, poc: 8, refs: []int{7}},
	} {
		data := byteStream(f.nal())
		if i == 0 {
			data = append(byteStream(sei.nal(PrefixSEI, 0)), data...)
		}
		pics, err := d.Decode(media.Packet{Data: data})
		if err != nil || len(pics) != 1 {
			t.Fatal(i, len(pics), err)
		}
		made += len(pics[0].Made)
		for _, o := range pics[0].After {
			shown = append(shown, o.POC)
		}
	}
	if !equal(shown, []int32{7, 8}) || made != 1 {
		t.Errorf("shown %v, made %d", shown, made)
	}
}

func TestDecodeErrors(t *testing.T) {
	track, packets := readClip(t, "testdata/opengop.mp4")
	d, err := NewDecoder(track.CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{
		{0, 0},                       // ends inside a length
		{0, 0, 0, 9, 1},              // longer than what is left
		{0, 0, 0, 1, 2},              // no NAL unit header
		{0, 0, 0, 3, 2, 1, 0x80},     // a slice header cut short
		bytes.Repeat([]byte{255}, 8), // nonsense
	} {
		if pics, err := d.Decode(media.Packet{Data: data}); !errors.Is(err, ErrData) || len(pics) != 0 {
			t.Errorf("%x: %d pictures, %v", data, len(pics), err)
		}
	}
	// The decoder goes on.
	pics, err := d.Decode(packets[0])
	if err != nil || len(pics) != 1 {
		t.Fatal(len(pics), err)
	}
	if out := d.Drain(); len(out) != 1 {
		t.Error("drained", out)
	}
}

func TestStdLevel(t *testing.T) {
	for idc, want := range map[uint8]int{30: 0, 60: 1, 63: 2, 120: 5, 153: 8, 186: 12, 255: 12} {
		p := ProfileTierLevel{GeneralLevelIDC: idc}
		if got := p.StdLevelIDC(); got != want {
			t.Errorf("level %d: %d, want %d", idc, got, want)
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	track, packets := readClip(b, "testdata/opengop.mp4")
	d, err := NewDecoder(track.CodecPrivate)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		if _, err := d.Decode(packets[i%len(packets)]); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
