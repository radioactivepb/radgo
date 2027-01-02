package av1hdr

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

func b(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

func index(idx []int, n int) int {
	if len(idx) > n {
		return idx[n]
	}
	return 0
}

// sequenceValue returns what the header says for a traced syntax element.
func sequenceValue(s *SequenceHeader, name string) (int64, bool) {
	base, idx := streamtest.Index(name)
	i := index(idx, 0)
	c, t, m := &s.Color, &s.Timing, &s.DecoderModel
	op := OperatingPoint{}
	if i < len(s.OperatingPoints) {
		op = s.OperatingPoints[i]
	}
	switch base {
	case "seq_profile":
		return int64(s.Profile), true
	case "still_picture":
		return b(s.StillPicture), true
	case "reduced_still_picture_header":
		return b(s.ReducedStillPictureHeader), true
	case "timing_info_present_flag":
		return b(s.TimingInfoPresent), true
	case "num_units_in_display_tick":
		return int64(t.NumUnitsInDisplayTick), true
	case "time_scale":
		return int64(t.TimeScale), true
	case "equal_picture_interval":
		return b(t.EqualPictureInterval), true
	case "num_ticks_per_picture_minus_1":
		return int64(t.NumTicksPerPictureMinus1), true
	case "decoder_model_info_present_flag":
		return b(s.DecoderModelInfoPresent), true
	case "buffer_delay_length_minus_1":
		return int64(m.BufferDelayLengthMinus1), true
	case "num_units_in_decoding_tick":
		return int64(m.NumUnitsInDecodingTick), true
	case "buffer_removal_time_length_minus_1":
		return int64(m.BufferRemovalTimeLengthMinus1), true
	case "frame_presentation_time_length_minus_1":
		return int64(m.FramePresentationTimeLengthMinus1), true
	case "initial_display_delay_present_flag":
		return b(s.InitialDisplayDelayPresent), true
	case "operating_points_cnt_minus_1":
		return int64(len(s.OperatingPoints) - 1), true
	case "operating_point_idc":
		return int64(op.Idc), true
	case "seq_level_idx":
		return int64(op.LevelIdx), true
	case "seq_tier":
		return int64(op.Tier), true
	case "decoder_model_present_for_this_op":
		return b(op.DecoderModelPresent), true
	case "decoder_buffer_delay":
		return int64(op.DecoderBufferDelay), true
	case "encoder_buffer_delay":
		return int64(op.EncoderBufferDelay), true
	case "low_delay_mode_flag":
		return b(op.LowDelayMode), true
	case "initial_display_delay_present_for_this_op":
		return b(op.InitialDisplayDelayPresent), true
	case "initial_display_delay_minus_1":
		return int64(op.InitialDisplayDelayMinus1), true
	case "frame_width_bits_minus_1":
		return int64(s.FrameWidthBitsMinus1), true
	case "frame_height_bits_minus_1":
		return int64(s.FrameHeightBitsMinus1), true
	case "max_frame_width_minus_1":
		return int64(s.MaxFrameWidthMinus1), true
	case "max_frame_height_minus_1":
		return int64(s.MaxFrameHeightMinus1), true
	case "frame_id_numbers_present_flag":
		return b(s.FrameIDNumbersPresent), true
	case "delta_frame_id_length_minus_2":
		return int64(s.DeltaFrameIDLengthMinus2), true
	case "additional_frame_id_length_minus_1":
		return int64(s.AdditionalFrameIDLengthMinus1), true
	case "use_128x128_superblock":
		return b(s.Use128x128Superblock), true
	case "enable_filter_intra":
		return b(s.EnableFilterIntra), true
	case "enable_intra_edge_filter":
		return b(s.EnableIntraEdgeFilter), true
	case "enable_interintra_compound":
		return b(s.EnableInterintraCompound), true
	case "enable_masked_compound":
		return b(s.EnableMaskedCompound), true
	case "enable_warped_motion":
		return b(s.EnableWarpedMotion), true
	case "enable_dual_filter":
		return b(s.EnableDualFilter), true
	case "enable_order_hint":
		return b(s.EnableOrderHint), true
	case "enable_jnt_comp":
		return b(s.EnableJntComp), true
	case "enable_ref_frame_mvs":
		return b(s.EnableRefFrameMVs), true
	case "seq_choose_screen_content_tools":
		return b(s.SeqChooseScreenContentTools), true
	case "seq_force_screen_content_tools":
		return int64(s.SeqForceScreenContentTools), true
	case "seq_choose_integer_mv":
		return b(s.SeqChooseIntegerMV), true
	case "seq_force_integer_mv":
		return int64(s.SeqForceIntegerMV), true
	case "order_hint_bits_minus_1":
		return int64(s.OrderHintBitsMinus1), true
	case "enable_superres":
		return b(s.EnableSuperres), true
	case "enable_cdef":
		return b(s.EnableCdef), true
	case "enable_restoration":
		return b(s.EnableRestoration), true
	case "high_bitdepth":
		return b(c.HighBitdepth), true
	case "twelve_bit":
		return b(c.TwelveBit), true
	case "mono_chrome":
		return b(c.Monochrome), true
	case "color_description_present_flag":
		return b(c.ColorDescriptionPresent), true
	case "color_primaries":
		return int64(c.ColorPrimaries), true
	case "transfer_characteristics":
		return int64(c.TransferCharacteristics), true
	case "matrix_coefficients":
		return int64(c.MatrixCoefficients), true
	case "color_range":
		return b(c.ColorRange), true
	case "subsampling_x":
		return int64(c.SubsamplingX), true
	case "subsampling_y":
		return int64(c.SubsamplingY), true
	case "chroma_sample_position":
		return int64(c.ChromaSamplePosition), true
	case "separate_uv_delta_q":
		return b(c.SeparateUVDeltaQ), true
	case "film_grain_params_present":
		return b(s.FilmGrainParamsPresent), true
	case "trailing_one_bit":
		return 1, true
	case "trailing_zero_bit":
		return 0, true
	}
	return 0, false
}

// frameValue returns what the header says for a traced syntax element. ok is
// false for a name it does not know; checked is false for the pieces of a
// code whose value the header does not keep.
func frameValue(h *FrameHeader, name string) (v int64, ok, checked bool) {
	base, idx := streamtest.Index(name)
	i, j := index(idx, 0), index(idx, 1)
	q, g, l, c, lr, t, fg := &h.Quantization, &h.Segmentation, &h.LoopFilter, &h.CDEF, &h.LoopRestoration, &h.TileInfo, &h.FilmGrain
	at := func(a []uint8) int64 { return int64(a[min(i, len(a)-1)]) }
	sec := func(v uint8) int64 {
		if v == 4 {
			return 3
		}
		return int64(v)
	}
	yes := func(v int64) (int64, bool, bool) { return v, true, true }
	switch base {
	case "show_existing_frame":
		return yes(b(h.ShowExistingFrame))
	case "frame_to_show_map_idx":
		return yes(int64(h.FrameToShowMapIdx))
	case "frame_presentation_time":
		return yes(int64(h.FramePresentationTime))
	case "display_frame_id":
		return yes(int64(h.DisplayFrameID))
	case "frame_type":
		return yes(int64(h.FrameType))
	case "show_frame":
		return yes(b(h.ShowFrame))
	case "showable_frame":
		return yes(b(h.ShowableFrame))
	case "error_resilient_mode":
		return yes(b(h.ErrorResilientMode))
	case "disable_cdf_update":
		return yes(b(h.DisableCdfUpdate))
	case "allow_screen_content_tools":
		return yes(b(h.AllowScreenContentTools))
	case "force_integer_mv":
		return v, true, false // overridden in intra frames
	case "current_frame_id":
		return yes(int64(h.CurrentFrameID))
	case "frame_size_override_flag":
		return yes(b(h.FrameSizeOverride))
	case "order_hint":
		return yes(int64(h.OrderHint))
	case "primary_ref_frame":
		return yes(int64(h.PrimaryRefFrame))
	case "buffer_removal_time_present_flag":
		return yes(b(h.BufferRemovalTimePresent))
	case "buffer_removal_time":
		return yes(int64(h.BufferRemovalTime[i]))
	case "refresh_frame_flags":
		return yes(int64(h.RefreshFrameFlags))
	case "ref_order_hint":
		return yes(int64(h.RefOrderHint[i]))
	case "allow_intrabc":
		return yes(b(h.AllowIntrabc))
	case "frame_refs_short_signaling":
		return yes(b(h.FrameRefsShortSignaling))
	case "last_frame_idx":
		return yes(int64(h.LastFrameIdx))
	case "golden_frame_idx", "gold_frame_idx":
		return yes(int64(h.GoldFrameIdx))
	case "ref_frame_idx":
		return yes(int64(h.RefFrameIdx[i]))
	case "delta_frame_id_minus1", "delta_frame_id_minus_1":
		return yes(int64(h.DeltaFrameIDMinus1[i]))
	case "found_ref":
		return yes(b(int(h.SizeRef) == i))
	case "frame_width_minus_1":
		return yes(int64(h.UpscaledWidth - 1))
	case "frame_height_minus_1":
		return yes(int64(h.FrameHeight - 1))
	case "use_superres":
		return yes(b(h.UseSuperres))
	case "coded_denom":
		return yes(int64(h.CodedDenom))
	case "render_and_frame_size_different":
		return yes(b(h.RenderAndFrameSizeDifferent))
	case "render_width_minus_1":
		return yes(int64(h.RenderWidth - 1))
	case "render_height_minus_1":
		return yes(int64(h.RenderHeight - 1))
	case "allow_high_precision_mv":
		return yes(b(h.AllowHighPrecisionMV))
	case "is_filter_switchable":
		return yes(b(h.IsFilterSwitchable))
	case "interpolation_filter":
		return yes(int64(h.InterpolationFilter))
	case "is_motion_mode_switchable":
		return yes(b(h.IsMotionModeSwitchable))
	case "use_ref_frame_mvs":
		return yes(b(h.UseRefFrameMVs))
	case "disable_frame_end_update_cdf":
		return yes(b(h.DisableFrameEndUpdateCdf))
	case "uniform_tile_spacing_flag":
		return yes(b(t.UniformTileSpacing))
	case "tile_cols_log2":
		return yes(int64(t.TileColsLog2))
	case "tile_rows_log2":
		return yes(int64(t.TileRowsLog2))
	case "width_in_sbs_minus_1":
		return yes(int64(t.WidthInSbsMinus1[i]))
	case "height_in_sbs_minus_1":
		return yes(int64(t.HeightInSbsMinus1[i]))
	case "context_update_tile_id":
		return yes(int64(t.ContextUpdateTileID))
	case "tile_size_bytes_minus1", "tile_size_bytes_minus_1":
		return yes(int64(t.TileSizeBytes) - 1)
	case "base_q_idx":
		return yes(int64(q.BaseQIdx))
	case "delta_q_y_dc.delta_coded":
		return v, true, false
	case "delta_q_u_dc.delta_coded", "delta_q_u_ac.delta_coded", "delta_q_v_dc.delta_coded", "delta_q_v_ac.delta_coded":
		return v, true, false
	case "delta_q_y_dc.delta_q":
		return yes(int64(q.DeltaQYDc))
	case "delta_q_u_dc.delta_q":
		return yes(int64(q.DeltaQUDc))
	case "delta_q_u_ac.delta_q":
		return yes(int64(q.DeltaQUAc))
	case "delta_q_v_dc.delta_q":
		return yes(int64(q.DeltaQVDc))
	case "delta_q_v_ac.delta_q":
		return yes(int64(q.DeltaQVAc))
	case "diff_uv_delta":
		return yes(b(q.DiffUVDelta))
	case "using_qmatrix":
		return yes(b(q.UsingQMatrix))
	case "qm_y":
		return yes(int64(q.QMY))
	case "qm_u":
		return yes(int64(q.QMU))
	case "qm_v":
		return yes(int64(q.QMV))
	case "segmentation_enabled":
		return yes(b(g.Enabled))
	case "segmentation_update_map":
		return yes(b(g.UpdateMap))
	case "segmentation_temporal_update":
		return yes(b(g.TemporalUpdate))
	case "segmentation_update_data":
		return yes(b(g.UpdateData))
	case "feature_enabled":
		return yes(int64(g.FeatureEnabled[i] >> j & 1))
	case "feature_value":
		return yes(int64(g.FeatureData[i][j]))
	case "delta_q_present":
		return yes(b(h.DeltaQPresent))
	case "delta_q_res":
		return yes(int64(h.DeltaQRes))
	case "delta_lf_present":
		return yes(b(h.DeltaLfPresent))
	case "delta_lf_res":
		return yes(int64(h.DeltaLfRes))
	case "delta_lf_multi":
		return yes(b(h.DeltaLfMulti))
	case "loop_filter_level":
		return yes(int64(l.Level[i]))
	case "loop_filter_sharpness":
		return yes(int64(l.Sharpness))
	case "loop_filter_delta_enabled":
		return yes(b(l.DeltaEnabled))
	case "loop_filter_delta_update":
		return yes(b(l.DeltaUpdate))
	case "update_ref_delta":
		return yes(int64(l.UpdateRefDelta >> i & 1))
	case "loop_filter_ref_deltas":
		return yes(int64(l.RefDeltas[i]))
	case "update_mode_delta":
		return yes(int64(l.UpdateModeDelta >> i & 1))
	case "loop_filter_mode_deltas":
		return yes(int64(l.ModeDeltas[i]))
	case "cdef_damping_minus_3":
		return yes(int64(c.DampingMinus3))
	case "cdef_bits":
		return yes(int64(c.Bits))
	case "cdef_y_pri_strength":
		return yes(at(c.YPriStrength[:]))
	case "cdef_y_sec_strength":
		return yes(sec(c.YSecStrength[i]))
	case "cdef_uv_pri_strength":
		return yes(at(c.UVPriStrength[:]))
	case "cdef_uv_sec_strength":
		return yes(sec(c.UVSecStrength[i]))
	case "lr_type":
		for coded, typ := range remapLrType {
			if typ == lr.Type[i] {
				return yes(int64(coded))
			}
		}
	case "lr_unit_shift": // ffmpeg reports both bits as one value
		return yes(int64(lr.UnitShift))
	case "lr_uv_shift":
		return yes(int64(lr.UVShift))
	case "tx_mode", "tx_mode_select":
		return yes(int64(h.TxMode))
	case "reference_select":
		return yes(b(h.ReferenceSelect))
	case "skip_mode_present":
		return yes(b(h.SkipModePresent))
	case "allow_warped_motion":
		return yes(b(h.AllowWarpedMotion))
	case "reduced_tx_set":
		return yes(b(h.ReducedTxSet))
	case "is_global":
		return yes(b(h.GlobalMotion.Type[i] != Identity))
	case "is_rot_zoom":
		return yes(b(h.GlobalMotion.Type[i] == RotZoom))
	case "is_translation":
		return yes(b(h.GlobalMotion.Type[i] == Translation))
	case "apply_grain":
		// The coded flag, also where the reference has no grain: then there is a
		// seed without grain.
		return yes(b(fg.ApplyGrain || fg.GrainSeed != 0))
	case "grain_seed":
		return yes(int64(fg.GrainSeed))
	case "update_grain":
		return yes(b(fg.UpdateGrain))
	case "film_grain_params_ref_idx":
		return yes(int64(fg.ParamsRefIdx))
	case "num_y_points":
		return yes(int64(fg.NumYPoints))
	case "point_y_value":
		return yes(at(fg.PointYValue[:]))
	case "point_y_scaling":
		return yes(at(fg.PointYScaling[:]))
	case "chroma_scaling_from_luma":
		return yes(b(fg.ChromaScalingFromLuma))
	case "num_cb_points":
		return yes(int64(fg.NumCbPoints))
	case "point_cb_value":
		return yes(at(fg.PointCbValue[:]))
	case "point_cb_scaling":
		return yes(at(fg.PointCbScaling[:]))
	case "num_cr_points":
		return yes(int64(fg.NumCrPoints))
	case "point_cr_value":
		return yes(at(fg.PointCrValue[:]))
	case "point_cr_scaling":
		return yes(at(fg.PointCrScaling[:]))
	case "grain_scaling_minus_8":
		return yes(int64(fg.GrainScalingMinus8))
	case "ar_coeff_lag":
		return yes(int64(fg.ArCoeffLag))
	case "ar_coeffs_y_plus_128":
		return yes(at(fg.ArCoeffsYPlus128[:]))
	case "ar_coeffs_cb_plus_128":
		return yes(at(fg.ArCoeffsCbPlus128[:]))
	case "ar_coeffs_cr_plus_128":
		return yes(at(fg.ArCoeffsCrPlus128[:]))
	case "ar_coeff_shift_minus_6":
		return yes(int64(fg.ArCoeffShiftMinus6))
	case "grain_scale_shift":
		return yes(int64(fg.GrainScaleShift))
	case "cb_mult":
		return yes(int64(fg.CbMult))
	case "cb_luma_mult":
		return yes(int64(fg.CbLumaMult))
	case "cb_offset":
		return yes(int64(fg.CbOffset))
	case "cr_mult":
		return yes(int64(fg.CrMult))
	case "cr_luma_mult":
		return yes(int64(fg.CrLumaMult))
	case "cr_offset":
		return yes(int64(fg.CrOffset))
	case "overlap_flag":
		return yes(b(fg.OverlapFlag))
	case "clip_to_restricted_range":
		return yes(b(fg.ClipToRestrictedRange))
	case "zero_bit", "trailing_zero_bit", "trailing_one_bit",
		"subexp_more_bits", "subexp_bits", "subexp_final_bits",
		"gm_params": // the code, before it is taken from the previous value
		return 0, true, false
	}
	return 0, false, false
}

// compare checks every syntax element ffmpeg reads in the file against what
// this package reads, and returns the pictures.
func compare(t *testing.T, path string) []Picture {
	t.Helper()
	packets := streamtest.ReadIVF(t, path)
	trace := streamtest.Trace(t, path)
	if len(trace) != len(packets) {
		t.Fatalf("ffmpeg saw %d packets, the file has %d", len(trace), len(packets))
	}
	var d Decoder
	var all []Picture
	fields, unknown := 0, map[string]bool{}
	for n, packet := range packets {
		pics, err := d.Decode(packet)
		if err != nil {
			t.Fatalf("packet %d: %v", n, err)
		}
		all = append(all, pics...)
		next := 0
		var pic *Picture
		for _, s := range trace[n] {
			switch s.Title {
			case "OBU header", "Temporal Delimiter", "Padding", "Metadata", "Scalability Metadata", "Frame", "Redundant Frame Header":
			case "Sequence Header":
				for _, f := range s.Fields {
					got, ok := sequenceValue(d.Sequence(), f.Name)
					if !ok {
						unknown[f.Name] = true
					} else if got != f.Value {
						t.Errorf("packet %d: %s is %d, ffmpeg says %d", n, f.Name, got, f.Value)
					}
					fields++
				}
			case "Frame Header":
				if next >= len(pics) {
					t.Fatalf("packet %d: ffmpeg saw more frames than %d", n, len(pics))
				}
				pic = &pics[next]
				next++
				end := 0
				for _, f := range s.Fields {
					got, ok, checked := frameValue(&pic.Header, f.Name)
					if base, idx := streamtest.Index(f.Name); base == "feature_value" {
						// ffmpeg reports the value before it is clipped.
						limit := int64(featureMax[idx[1]])
						f.Value = min(max(f.Value, -limit), limit)
					}
					switch {
					case !ok:
						unknown[f.Name] = true
					case checked && got != f.Value:
						t.Errorf("packet %d frame %d: %s is %d, ffmpeg says %d", n, next-1, f.Name, got, f.Value)
					}
					fields++
					if f.Name != "zero_bit" && f.Name != "trailing_zero_bit" && f.Name != "trailing_one_bit" {
						end = max(end, f.Pos+f.Len)
					}
				}
				if got := pic.HeaderOffset - pic.Offset + pic.HeaderSize; (end+7)/8 != got {
					t.Errorf("packet %d frame %d: header ends at byte %d of its OBU, ffmpeg's at %d", n, next-1, got, (end+7)/8)
				}
			case "Tile Group":
				for _, f := range s.Fields {
					if (f.Name == "tg_start" || f.Name == "tg_end") && f.Value >= int64(len(pic.Tiles)) {
						t.Errorf("packet %d: %s %d with %d tiles", n, f.Name, f.Value, len(pic.Tiles))
					}
				}
			default:
				t.Errorf("packet %d: unknown trace section %q", n, s.Title)
			}
		}
		if next != len(pics) {
			t.Errorf("packet %d: %d pictures, ffmpeg saw %d frame headers", n, len(pics), next)
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	for name := range unknown {
		t.Errorf("no value for %s", name)
	}
	t.Logf("%d packets, %d frames, %d fields compared", len(packets), len(all), fields)
	return all
}
