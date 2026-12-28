//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"fmt"
	"math/bits"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
	"git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// TestNames checks what is written into the Std structs: it changes one field
// of the parsers' structs after the other and looks whether the field or the
// bit of the same name changes, and nothing else.
func TestNames(t *testing.T) {
	layout, _ := readLayout(t)
	p, err := chelper.Start(chelper.Options{Memory: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	b := p.NewBatch()

	// The names of the values where they aren't the same; "" means that the
	// value is not for Vulkan or can't be tried alone.
	type names = map[string]string

	{
		s := h264.SPS{ChromaFormatIdc: 1, BitDepthLuma: 12 /* so the profile stays the same */, BitDepthChroma: 12, Log2MaxFrameNum: 4, Log2MaxPicOrderCntLsb: 4, PicWidthInMbs: 1, PicHeightInMapUnits: 1, LevelIdc: 10}
		probe(t, layout, b, &s, func() any { return h264SPS(b, &s) }, names{
			"ProfileIdc": "", "Constraints": "constraintset0", "LevelIdc": "", "ID": "seqparametersetid", "BitDepthLuma": "bitdepthlumaminus8",
			"BitDepthChroma": "bitdepthchromaminus8", "Log2MaxFrameNum": "log2maxframenumminus4", "Log2MaxPicOrderCntLsb": "log2maxpicordercntlsbminus4",
			"PicWidthInMbs": "picwidthinmbsminus1", "PicHeightInMapUnits": "picheightinmapunitsminus1", "CropLeft": "framecropleftoffset",
			"CropRight": "framecroprightoffset", "CropTop": "framecroptopoffset", "CropBottom": "framecropbottomoffset",
			"GapsInFrameNumAllowed": "gapsinframenumvalueallowed", "MbAdaptiveFrameField": "mbadaptiveframefield", "Direct8x8Inference": "direct8x8inference",
			"DeltaPicOrderAlwaysZero": "deltapicorderalwayszero",
			"OffsetForRefFrame":       "", "ScalingMatrix": "", "VUI": "",
		})
		u := h264.VUI{}
		probe(t, layout, b, &u, func() any { return h264VUI(&u) }, names{
			"MotionVectorsOverPicBounds": "", "MaxBytesPerPicDenom": "", "MaxBitsPerMbDenom": "", "Log2MaxMvLengthHorizontal": "",
			"Log2MaxMvLengthVertical": "", "NalHRD": "", "VclHRD": "", "LowDelayHRD": "", "PicStructPresent": "", "NalHrd": "", "VclHrd": "",
			"ColourDescriptionPresent": "colordescriptionpresent", "ChromaSampleLocTypeTop": "chromasampleloctypetopfield", "ChromaSampleLocTypeBottom": "chromasampleloctypebottomfield",
			"VideoFullRange": "videofullrange", "OverscanAppropriate": "overscanappropriate", "NAL": "", "VCL": "",
		})
		pps := h264.PPS{NumRefIdxL0Default: 1, NumRefIdxL1Default: 1}
		probe(t, layout, b, &pps, func() any { return h264PPS(b, &pps, &s) }, names{
			"ID": "picparametersetid", "SPSID": "seqparametersetid", "NumRefIdxL0Default": "numrefidxl0defaultactiveminus1",
			"NumRefIdxL1Default": "numrefidxl1defaultactiveminus1", "SliceGroups": "", "SliceGroup": "", "ScalingMatrix": "",
		})
		pic := h264.Picture{SPS: &s, PPS: &pps, Header: &h264.SliceHeader{}, Complete: true}
		probe(t, layout, b, pic.Header, func() any { return h264PictureInfo(&pic) }, names{
			"NalRefIdc": "isreference", "IDR": "idrpic", "FieldPic": "fieldpic", "BottomField": "bottomfield", "FrameNum": "framenum",
		}, "may be of no use")
		r := h264.Ref{Fields: h264.Both}
		probe(t, layout, b, &r, func() any { return h264ReferenceInfo(r) }, names{
			"Slot": "", "Fields": "", "CodedFields": "", "LongTerm": "usedforlongtermreference", "NonExisting": "isnonexisting",
			"POC": "picordercnt", "Frame": "", "LongTermFrameIdx": "", "LongTermPicNum": "", "PicNum": "",
		}, "may be of no use")
	}

	{
		s := h265.SPS{Log2MinLumaCodingBlockSizeMinus3: 1, PicWidthInLumaSamples: 64, PicHeightInLumaSamples: 64, ChromaFormatIDC: 1}
		probe(t, layout, b, &s, func() any { return h265SPS(b, &s) }, names{
			"SPSScalingListDataPresentFlag": "", "VUIParametersPresentFlag": "", "VUI": "", "SPSMultilayerExtensionFlag": "", "SPS3DExtensionFlag": "",
			"SPSExtension4Bits": "", "InterViewMvVertConstraintFlag": "", "LtRefPicPocLsbSPS": "", "UsedByCurrPicLtSPSFlag": "",
			"PersistentRiceAdaptationEnabledFlag": "persistentriceadaptationenabled",
		})
		v := h265.VPS{}
		probe(t, layout, b, &v, func() any { return h265VPS(b, &v, &s) }, names{}, "may be of no use")
		pps := h265.PPS{}
		probe(t, layout, b, &pps, func() any { return h265PPS(b, &pps, &s) }, names{
			"PPSScalingListDataPresentFlag": "", "ColumnWidthMinus1": "", "RowHeightMinus1": "", "PPSMultilayerExtensionFlag": "", "PPS3DExtensionFlag": "",
			"PPSSCCExtensionFlag": "", "PPSExtension4Bits": "", "NumTileColumnsMinus1": "", "NumTileRowsMinus1": "",
		})
		r := h265.ShortTermRefPicSet{}
		probe(t, layout, b, &r, func() any { return h265RefPicSet(&r) }, names{"DeltaPocS0": "", "DeltaPocS1": ""})
		i := h265.ReferenceInfo{}
		probe(t, layout, b, &i, func() any { return h265ReferenceInfo(i) }, nil)
		pic := h265.Picture{}
		all := func(int) bool { return true }
		for slot := range 8 {
			pic.References = append(pic.References, h265.Ref{Slot: slot})
		}
		probe(t, layout, b, &pic.Info, func() any { return h265PictureInfo(&pic, all) }, nil)
	}

	{
		h := vp9.Header{}
		probe(t, layout, b, &h, func() any { return vp9PictureInfo(b, &h) }, names{
			"RefFrameSignBias": "refframesignbiasmask",
		}, "may be of no use")
		probe(t, layout, b, &h.Quantization, func() any { return vp9PictureInfo(b, &h) }, nil)
		probe(t, layout, b, &h.Segmentation, func() any { return vp9PictureInfo(b, &h) }, names{"Enabled": "segmentationenabled"}, "the others are elsewhere")
	}

	{
		q := av1hdr.SequenceHeader{}
		probe(t, layout, b, &q, func() any { return av1SequenceHeader(b, &q) }, names{"Profile": "seqprofile"}, "may be of no use")
		h := av1hdr.FrameHeader{}
		probe(t, layout, b, &h, func() any { return av1PictureInfo(b, &q, &h, false) }, nil, "may be of no use")
		probe(t, layout, b, &h.LoopRestoration, func() any { return av1PictureInfo(b, &q, &h, false) }, nil, "the others are elsewhere")
		probe(t, layout, b, &h.Segmentation, func() any { return av1PictureInfo(b, &q, &h, false) }, names{
			"Enabled": "segmentationenabled", "UpdateMap": "segmentationupdatemap", "TemporalUpdate": "segmentationtemporalupdate",
			"UpdateData": "segmentationupdatedata",
		}, "the others are elsewhere")
		k := av1hdr.ColorConfig{}
		probe(t, layout, b, &k, func() any { return av1ColorConfig(&k) }, names{
			"HighBitdepth": "", "TwelveBit": "", "Monochrome": "monochrome",
		})
		z := av1hdr.Quantization{}
		probe(t, layout, b, &z, func() any { return av1Quantization(&z) }, nil)
		l := av1hdr.LoopFilter{}
		probe(t, layout, b, &l, func() any { return av1LoopFilter(&l) }, names{
			"Level": "loopfilterlevel", "Sharpness": "loopfiltersharpness", "DeltaEnabled": "loopfilterdeltaenabled", "DeltaUpdate": "loopfilterdeltaupdate",
			"RefDeltas": "loopfilterrefdeltas", "ModeDeltas": "loopfiltermodedeltas",
		})
		c := av1hdr.CDEF{}
		probe(t, layout, b, &c, func() any { return av1CDEF(&c) }, names{
			"DampingMinus3": "cdefdampingminus3", "Bits": "cdefbits", "YPriStrength": "cdefypristrength", "YSecStrength": "cdefysecstrength",
			"UVPriStrength": "cdefuvpristrength", "UVSecStrength": "cdefuvsecstrength",
		})
		f := av1hdr.FilmGrain{}
		probe(t, layout, b, &f, func() any { return av1FilmGrain(&f) }, names{"ApplyGrain": "", "ParamsRefIdx": "filmgrainparamsrefidx"})
		r := av1hdr.ReferenceInfo{}
		probe(t, layout, b, &r, func() any { return av1ReferenceInfo(&r) }, nil)
	}

	// Values that are written in another form.
	c := av1CDEF(&av1hdr.CDEF{YSecStrength: [8]uint8{0, 1, 2, 4}, UVSecStrength: [8]uint8{4}})
	if c.CdefYSecStrength != [8]uint8{0, 1, 2, 3} || c.CdefUvSecStrength != [8]uint8{3} {
		t.Errorf("CDEF %+v", c)
	}
	if r := av1LoopRestoration(&av1hdr.LoopRestoration{Type: [3]uint8{0, 1, 3}, Size: [3]uint16{0, 64, 256}}); r.LoopRestorationSize != [3]uint16{0, 1, 3} ||
		r.FrameRestorationType != [3]uint32{0, 1, 3} {
		t.Errorf("loop restoration %+v", r)
	}
}

func ends(s string) string {
	return strings.TrimSuffix(plain(s), "flag")
}

// probe sets each field at in, one at a time, and compares the names of what
// changes in the struct that out returns. With loose, a field may change
// nothing.
func probe(t *testing.T, layout map[string]*cStruct, b *chelper.Batch, in any, out func() any, names map[string]string, loose ...string) {
	t.Helper()
	v := reflect.ValueOf(in).Elem()
	b.Reset()
	before := reflect.ValueOf(out())
	c := layout[plain(cName(before.Type()))]
	covered := map[string]bool{}
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		f := v.Field(i)
		want, given := names[name]
		if given && want == "" {
			continue
		}
		if !given {
			want = ends(name)
		}
		old := reflect.New(f.Type()).Elem()
		old.Set(f)
		if !change(f) {
			continue // a struct or a pointer
		}
		b.Reset()
		after := reflect.ValueOf(out())
		f.Set(old)
		got := changes(c, before, after)
		for _, g := range got {
			covered[g] = true
		}
		if len(got) == 0 && loose != nil {
			continue
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%v.%s changes %q of %v, not %q", v.Type(), name, got, before.Type(), want)
		}
	}
	for i, bit := range c.bits {
		if !covered[ends(bit)] {
			t.Logf("%v: nothing here sets bit %d, %s", before.Type(), i, bit)
		}
	}
	for i := range before.NumField() {
		if f := before.Type().Field(i); f.Name != "_" && f.Name != "Flags" && f.Type != reflect.TypeFor[ptr]() && !covered[ends(f.Name)] {
			t.Logf("%v: nothing here sets %s", before.Type(), f.Name)
		}
	}
}

// change gives a value another value.
func change(f reflect.Value) bool {
	switch f.Kind() {
	case reflect.Bool:
		f.SetBool(!f.Bool())
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f.SetUint(f.Uint() ^ 1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		f.SetInt(f.Int() ^ 1)
	case reflect.Array:
		return change(f.Index(f.Len() - 1))
	default:
		return false
	}
	return true
}

// changes returns the names of the fields and the bits that differ.
func changes(c *cStruct, a, b reflect.Value) (names []string) {
	for i := range a.NumField() {
		f := a.Type().Field(i)
		if f.Name == "_" || f.Type == reflect.TypeFor[ptr]() {
			continue
		}
		x, y := a.Field(i), b.Field(i)
		if f.Name == "Flags" {
			d := uint32(x.Uint()) ^ uint32(y.Uint())
			for ; d != 0; d &= d - 1 {
				k := bits.TrailingZeros32(d)
				if k >= len(c.bits) {
					names = append(names, fmt.Sprint("bit ", k))
				} else {
					names = append(names, ends(c.bits[k]))
				}
			}
		} else if !x.Equal(y) {
			names = append(names, ends(f.Name))
		}
	}
	return names
}
