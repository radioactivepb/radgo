package h264

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// block is a parameter set or a slice header as ffmpeg's trace_headers
// prints it. Fields that come more than once have an index.
type block struct {
	kind   string
	fields map[string]int64
	lists  map[string][]int64
}

var traceLine = regexp.MustCompile(`\] \d+ +([a-zA-Z_0-9]+)((?:\[\d+\])*) +[01?]+ = (-?\d+)`)

func trace(t testing.TB, path string) []block {
	out := string(ffmpeg(t, "ffmpeg", "-hide_banner", "-v", "trace", "-i", path, "-map", "0:v", "-c", "copy", "-bsf:v", "trace_headers", "-f", "null", "-"))
	var bs []block
	for _, l := range strings.Split(out, "\n") {
		_, l, ok := strings.Cut(l, "[trace_headers @")
		if !ok {
			continue
		}
		if m := traceLine.FindStringSubmatch(l); m != nil {
			if len(bs) > 0 {
				b := &bs[len(bs)-1]
				v, _ := strconv.ParseInt(m[3], 10, 64)
				b.fields[m[1]+m[2]] = v
				b.lists[m[1]] = append(b.lists[m[1]], v)
			}
			continue
		}
		_, name, _ := strings.Cut(l, "] ")
		for _, k := range []string{"Sequence Parameter Set", "Picture Parameter Set", "Slice Header", "Supplemental", "Access Unit", "End of"} {
			if strings.HasPrefix(name, k) {
				bs = append(bs, block{k, map[string]int64{}, map[string][]int64{}})
			}
		}
	}
	return bs
}

func num(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// want compares fields that are in the trace; one that isn't must be zero, or
// what the standard says it is then.
func (b *block) want(t testing.TB, fields map[string]int64, absent map[string]int64) {
	t.Helper()
	for k, v := range fields {
		w, ok := b.fields[k]
		if !ok {
			w = absent[k]
		}
		if v != w {
			t.Fatalf("%s: %s is %d, ffmpeg has %d", b.kind, k, v, w)
		}
	}
}

func compareTrace(t testing.TB, config []byte, packets [][]byte, path string) {
	t.Helper()
	bs := trace(t, path)
	next := func(kind string) *block {
		for i := range bs {
			if bs[i].kind == kind {
				b := &bs[i]
				bs = bs[i+1:]
				return b
			}
		}
		t.Fatalf("ffmpeg has no other %s", kind)
		return nil
	}
	d, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range d.Params().SPS {
		compareSPS(t, next("Sequence Parameter Set"), s)
	}
	for _, p := range d.Params().PPS {
		comparePPS(t, next("Picture Parameter Set"), p)
	}
	n := 0
	for i, data := range packets {
		err := d.units(data, func(nal []byte) {
			switch nal[0] & 31 {
			case nalSPS:
				if err := d.parameters(nal); err != nil {
					t.Fatal(err)
				}
				s, _ := ParseSPS(nal)
				compareSPS(t, next("Sequence Parameter Set"), s)
			case nalPPS:
				if err := d.parameters(nal); err != nil {
					t.Fatal(err)
				}
				p, _ := ParsePPS(nal, func(id uint8) *SPS { return d.sps[id] })
				comparePPS(t, next("Picture Parameter Set"), p)
			case nalSlice, nalIDR:
				h, s, _, _, err := parseSlice(nal, nil, d.find)
				if err != nil {
					t.Fatalf("packet %d: %v", i, err)
				}
				compareSlice(t, next("Slice Header"), h, s)
				n++
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n == 0 {
		t.Error("no slices")
	}
}

func compareSPS(t testing.TB, b *block, s *SPS) {
	t.Helper()
	f := map[string]int64{
		"profile_idc": int64(s.ProfileIdc), "level_idc": int64(s.LevelIdc), "seq_parameter_set_id": int64(s.ID),
		"chroma_format_idc": int64(s.ChromaFormatIdc), "separate_colour_plane_flag": num(s.SeparateColourPlane),
		"bit_depth_luma_minus8": int64(s.BitDepthLuma) - 8, "bit_depth_chroma_minus8": int64(s.BitDepthChroma) - 8,
		"qpprime_y_zero_transform_bypass_flag": num(s.QpprimeYZeroTransformBypass),
		"seq_scaling_matrix_present_flag":      num(s.ScalingMatrix != nil),
		"log2_max_frame_num_minus4":            int64(s.Log2MaxFrameNum) - 4,
		"pic_order_cnt_type":                   int64(s.PicOrderCntType),
		"log2_max_pic_order_cnt_lsb_minus4":    int64(s.Log2MaxPicOrderCntLsb) - 4,
		"delta_pic_order_always_zero_flag":     num(s.DeltaPicOrderAlwaysZero),
		"offset_for_non_ref_pic":               int64(s.OffsetForNonRefPic),
		"offset_for_top_to_bottom_field":       int64(s.OffsetForTopToBottomField),
		"max_num_ref_frames":                   int64(s.MaxNumRefFrames),
		"gaps_in_frame_num_allowed_flag":       num(s.GapsInFrameNumAllowed),
		"pic_width_in_mbs_minus1":              int64(s.PicWidthInMbs) - 1,
		"pic_height_in_map_units_minus1":       int64(s.PicHeightInMapUnits) - 1,
		"frame_mbs_only_flag":                  num(s.FrameMbsOnly),
		"mb_adaptive_frame_field_flag":         num(s.MbAdaptiveFrameField),
		"direct_8x8_inference_flag":            num(s.Direct8x8Inference),
		"frame_cropping_flag":                  num(s.FrameCropping),
		"frame_crop_left_offset":               int64(s.CropLeft), "frame_crop_right_offset": int64(s.CropRight),
		"frame_crop_top_offset": int64(s.CropTop), "frame_crop_bottom_offset": int64(s.CropBottom),
		"vui_parameters_present_flag": num(s.VUI != nil),
	}
	for i := range 6 {
		f[fmt.Sprintf("constraint_set%d_flag", i)] = int64(s.Constraints >> i & 1)
	}
	for i, v := range s.OffsetForRefFrame {
		f[fmt.Sprintf("offset_for_ref_frame[%d]", i)] = int64(v)
	}
	if v := s.VUI; v != nil {
		for k, x := range map[string]int64{
			"aspect_ratio_info_present_flag": num(v.AspectRatioInfoPresent), "aspect_ratio_idc": int64(v.AspectRatioIdc),
			"sar_width": int64(v.SarWidth), "sar_height": int64(v.SarHeight),
			"overscan_info_present_flag": num(v.OverscanInfoPresent), "overscan_appropriate_flag": num(v.OverscanAppropriate),
			"video_signal_type_present_flag": num(v.VideoSignalTypePresent), "video_format": int64(v.VideoFormat),
			"video_full_range_flag": num(v.VideoFullRange), "colour_description_present_flag": num(v.ColourDescriptionPresent),
			"colour_primaries": int64(v.ColourPrimaries), "transfer_characteristics": int64(v.TransferCharacteristics),
			"matrix_coefficients": int64(v.MatrixCoefficients), "chroma_loc_info_present_flag": num(v.ChromaLocInfoPresent),
			"chroma_sample_loc_type_top_field": int64(v.ChromaSampleLocTypeTop), "chroma_sample_loc_type_bottom_field": int64(v.ChromaSampleLocTypeBottom),
			"timing_info_present_flag": num(v.TimingInfoPresent), "num_units_in_tick": int64(v.NumUnitsInTick),
			"time_scale": int64(v.TimeScale), "fixed_frame_rate_flag": num(v.FixedFrameRate),
			"nal_hrd_parameters_present_flag": num(v.NalHRD != nil), "vcl_hrd_parameters_present_flag": num(v.VclHRD != nil),
			"low_delay_hrd_flag": num(v.LowDelayHRD), "pic_struct_present_flag": num(v.PicStructPresent),
			"bitstream_restriction_flag": num(v.BitstreamRestriction), "motion_vectors_over_pic_boundaries_flag": num(v.MotionVectorsOverPicBounds),
			"max_bytes_per_pic_denom": int64(v.MaxBytesPerPicDenom), "max_bits_per_mb_denom": int64(v.MaxBitsPerMbDenom),
			"log2_max_mv_length_horizontal": int64(v.Log2MaxMvLengthHorizontal), "log2_max_mv_length_vertical": int64(v.Log2MaxMvLengthVertical),
			"max_num_reorder_frames": int64(v.MaxNumReorderFrames), "max_dec_frame_buffering": int64(v.MaxDecFrameBuffering),
		} {
			f[k] = x
		}
		if h := v.NalHRD; h != nil {
			f["cpb_cnt_minus1"] = int64(len(h.CbrFlag)) - 1
			f["bit_rate_scale"], f["cpb_size_scale"] = int64(h.BitRateScale), int64(h.CpbSizeScale)
			f["bit_rate_value_minus1[0]"], f["cpb_size_value_minus1[0]"] = int64(h.BitRateValueMinus1[0]), int64(h.CpbSizeValueMinus1[0])
			f["cbr_flag[0]"] = num(h.CbrFlag[0])
			f["initial_cpb_removal_delay_length_minus1"] = int64(h.InitialCpbRemovalDelayLengthMinus1)
			f["cpb_removal_delay_length_minus1"] = int64(h.CpbRemovalDelayLengthMinus1)
			f["dpb_output_delay_length_minus1"] = int64(h.DpbOutputDelayLengthMinus1)
			f["time_offset_length"] = int64(h.TimeOffsetLength)
		}
	}
	b.want(t, f, map[string]int64{
		"chroma_format_idc": 1, "log2_max_pic_order_cnt_lsb_minus4": -4,
		"video_format": 5, "colour_primaries": 2, "transfer_characteristics": 2, "matrix_coefficients": 2,
	})
	compareLists(t, b, "seq_scaling_list_present_flag", s.ScalingMatrix)
}

func compareLists(t testing.TB, b *block, name string, s *ScalingLists) {
	t.Helper()
	present := b.lists[name]
	for i, v := range present {
		if s == nil || int64(s.Present>>i&1) != v {
			t.Fatalf("%s: list %d is present: %d", b.kind, i, v)
		}
	}
}

func comparePPS(t testing.TB, b *block, p *PPS) {
	t.Helper()
	b.want(t, map[string]int64{
		"pic_parameter_set_id": int64(p.ID), "seq_parameter_set_id": int64(p.SPSID),
		"entropy_coding_mode_flag":                     num(p.EntropyCodingMode),
		"bottom_field_pic_order_in_frame_present_flag": num(p.BottomFieldPicOrderInFramePresent),
		"num_slice_groups_minus1":                      int64(p.SliceGroups) - 1,
		"num_ref_idx_l0_default_active_minus1":         int64(p.NumRefIdxL0Default) - 1,
		"num_ref_idx_l1_default_active_minus1":         int64(p.NumRefIdxL1Default) - 1,
		"weighted_pred_flag":                           num(p.WeightedPred),
		"weighted_bipred_idc":                          int64(p.WeightedBipredIdc),
		"pic_init_qp_minus26":                          int64(p.PicInitQpMinus26),
		"pic_init_qs_minus26":                          int64(p.PicInitQsMinus26),
		"chroma_qp_index_offset":                       int64(p.ChromaQpIndexOffset),
		"deblocking_filter_control_present_flag":       num(p.DeblockingFilterControlPresent),
		"constrained_intra_pred_flag":                  num(p.ConstrainedIntraPred),
		"redundant_pic_cnt_present_flag":               num(p.RedundantPicCntPresent),
		"transform_8x8_mode_flag":                      num(p.Transform8x8Mode),
		"pic_scaling_matrix_present_flag":              num(p.ScalingMatrix != nil),
		"second_chroma_qp_index_offset":                int64(p.SecondChromaQpIndexOffset),
	}, map[string]int64{"second_chroma_qp_index_offset": int64(p.ChromaQpIndexOffset)})
	compareLists(t, b, "pic_scaling_list_present_flag", p.ScalingMatrix)
}

func compareSlice(t testing.TB, b *block, h *SliceHeader, s *SPS) {
	t.Helper()
	f := map[string]int64{
		"nal_ref_idc": int64(h.NalRefIdc), "nal_unit_type": 1 + 4*num(h.IDR),
		"first_mb_in_slice": int64(h.FirstMb), "slice_type": int64(h.SliceType), "pic_parameter_set_id": int64(h.PPSID),
		"frame_num": int64(h.FrameNum), "field_pic_flag": num(h.FieldPic), "bottom_field_flag": num(h.BottomField),
		"idr_pic_id": int64(h.IdrPicID), "pic_order_cnt_lsb": int64(h.PicOrderCntLsb),
		"delta_pic_order_cnt_bottom": int64(h.DeltaPicOrderCntBottom),
		"delta_pic_order_cnt[0]":     int64(h.DeltaPicOrderCnt[0]), "delta_pic_order_cnt[1]": int64(h.DeltaPicOrderCnt[1]),
		"redundant_pic_cnt": int64(h.RedundantPicCnt), "direct_spatial_mv_pred_flag": num(h.DirectSpatialMvPred),
		"no_output_of_prior_pics_flag": num(h.NoOutputOfPriorPics), "long_term_reference_flag": num(h.LongTermReference),
		"adaptive_ref_pic_marking_mode_flag": num(h.Adaptive),
	}
	if b.fields["num_ref_idx_active_override_flag"] == 1 {
		f["num_ref_idx_l0_active_minus1"] = int64(h.NumRefIdxL0) - 1
		if h.SliceType == SliceB {
			f["num_ref_idx_l1_active_minus1"] = int64(h.NumRefIdxL1) - 1
		}
	}
	if v := b.fields["slice_type"]; v > 4 {
		b.fields["slice_type"] = v - 5
	}
	b.want(t, f, nil)

	ops := b.lists["memory_management_control_operation"]
	if len(ops) > 0 {
		ops = ops[:len(ops)-1] // the end
	}
	if len(ops) != len(h.MMCO) {
		t.Fatalf("%d memory management operations, ffmpeg has %d: %+v %v", len(h.MMCO), len(ops), h, b.fields)
	}
	got := map[string][]int64{}
	add := func(k string, v int64) { got[k] = append(got[k], v) }
	for i, m := range h.MMCO {
		if int64(m.Op) != ops[i] {
			t.Fatalf("memory management operations %v, ffmpeg has %v", h.MMCO, ops)
		}
		switch m.Op {
		case 1, 3:
			add("difference_of_pic_nums_minus1", int64(m.DifferenceOfPicNums)-1)
		case 2:
			add("long_term_pic_num", int64(m.LongTermPicNum))
		case 4:
			add("max_long_term_frame_idx_plus1", int64(m.MaxLongTermFrameIdxPlus1))
		}
		if m.Op == 3 || m.Op == 6 {
			add("long_term_frame_idx", int64(m.LongTermFrameIdx))
		}
	}
	for k, v := range got {
		if fmt.Sprint(v) != fmt.Sprint(b.lists[k]) {
			t.Fatalf("%s is %v, ffmpeg has %v", k, v, b.lists[k])
		}
	}
}
