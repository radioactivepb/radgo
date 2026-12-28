package vp9

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/streamtest"
)

// rawFilter is the raw_interpolation_filter of an interpolation_filter.
func rawFilter(v uint8) int64 {
	for raw, f := range literalToType {
		if f == v {
			return int64(raw)
		}
	}
	return -1
}

func b(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

// value returns what the header says for a traced syntax element.
func value(h *Header, name string) (int64, bool) {
	base, idx := streamtest.Index(name)
	i, j := 0, 0
	if len(idx) > 0 {
		i = idx[0]
	}
	if len(idx) > 1 {
		j = idx[1]
	}
	l, q, s, c := &h.LoopFilter, &h.Quantization, &h.Segmentation, &h.Color
	switch base {
	case "frame_marker":
		return 2, true
	case "profile_low_bit":
		return int64(h.Profile & 1), true
	case "profile_high_bit":
		return int64(h.Profile >> 1), true
	case "reserved_zero", "zero_bit":
		return 0, true
	case "show_existing_frame":
		return b(h.ShowExistingFrame), true
	case "frame_to_show_map_idx":
		return int64(h.FrameToShowMapIdx), true
	case "frame_type":
		return int64(h.FrameType), true
	case "show_frame":
		return b(h.ShowFrame), true
	case "error_resilient_mode":
		return b(h.ErrorResilientMode), true
	case "intra_only":
		return b(h.IntraOnly), true
	case "reset_frame_context":
		return int64(h.ResetFrameContext), true
	case "frame_sync_byte_0":
		return 0x49, true
	case "frame_sync_byte_1":
		return 0x83, true
	case "frame_sync_byte_2":
		return 0x42, true
	case "ten_or_twelve_bit":
		return b(c.BitDepth == 12), true
	case "color_space":
		return int64(c.ColorSpace), true
	case "color_range":
		return b(c.ColorRange), true
	case "subsampling_x":
		return int64(c.SubsamplingX), true
	case "subsampling_y":
		return int64(c.SubsamplingY), true
	case "refresh_frame_flags":
		return int64(h.RefreshFrameFlags), true
	case "frame_width_minus_1":
		return int64(h.Width - 1), true
	case "frame_height_minus_1":
		return int64(h.Height - 1), true
	case "render_and_frame_size_different":
		return b(h.RenderAndFrameSizeDifferent), true
	case "render_width_minus_1":
		return int64(h.RenderWidth - 1), true
	case "render_height_minus_1":
		return int64(h.RenderHeight - 1), true
	case "ref_frame_idx":
		return int64(h.RefFrameIdx[i]), true
	case "ref_frame_sign_bias":
		return int64(h.RefFrameSignBias >> i & 1), true
	case "found_ref":
		return b(int(h.SizeRef) == i), true
	case "allow_high_precision_mv":
		return b(h.AllowHighPrecisionMV), true
	case "is_filter_switchable":
		return b(h.IsFilterSwitchable), true
	case "raw_interpolation_filter_type", "raw_interpolation_filter":
		return rawFilter(h.InterpolationFilter), true
	case "refresh_frame_context":
		return b(h.RefreshFrameContext), true
	case "frame_parallel_decoding_mode":
		return b(h.FrameParallelDecodingMode), true
	case "frame_context_idx":
		return int64(h.CodedFrameContextIdx), true
	case "loop_filter_level":
		return int64(l.Level), true
	case "loop_filter_sharpness":
		return int64(l.Sharpness), true
	case "loop_filter_delta_enabled":
		return b(l.DeltaEnabled), true
	case "loop_filter_delta_update":
		return b(l.DeltaUpdate), true
	case "update_ref_delta":
		return int64(l.UpdateRefDelta >> i & 1), true
	case "loop_filter_ref_deltas":
		return int64(l.RefDeltas[i]), true
	case "update_mode_delta":
		return int64(l.UpdateModeDelta >> i & 1), true
	case "loop_filter_mode_deltas":
		return int64(l.ModeDeltas[i]), true
	case "base_q_idx":
		return int64(q.BaseQIdx), true
	case "delta_q_y_dc.delta_coded":
		return b(q.DeltaQYDc != 0), true
	case "delta_q_uv_dc.delta_coded":
		return b(q.DeltaQUVDc != 0), true
	case "delta_q_uv_ac.delta_coded":
		return b(q.DeltaQUVAc != 0), true
	case "delta_q_y_dc.delta_q":
		return int64(q.DeltaQYDc), true
	case "delta_q_uv_dc.delta_q":
		return int64(q.DeltaQUVDc), true
	case "delta_q_uv_ac.delta_q":
		return int64(q.DeltaQUVAc), true
	case "segmentation_enabled":
		return b(s.Enabled), true
	case "segmentation_update_map":
		return b(s.UpdateMap), true
	case "segmentation_tree_probs.prob_coded":
		return b(s.TreeProbs[i] != 255), true
	case "segmentation_tree_probs.prob":
		return int64(s.TreeProbs[i]), true
	case "segmentation_temporal_update":
		return b(s.TemporalUpdate), true
	case "segmentation_pred_prob.prob_coded":
		return b(s.PredProbs[i] != 255), true
	case "segmentation_pred_prob.prob":
		return int64(s.PredProbs[i]), true
	case "segmentation_update_data":
		return b(s.UpdateData), true
	case "segmentation_abs_or_delta_update":
		return b(s.AbsOrDeltaUpdate), true
	case "feature_enabled":
		return int64(s.FeatureEnabled[i] >> j & 1), true
	case "feature_value":
		v := int64(s.FeatureData[i][j])
		return max(v, -v), true
	case "feature_sign":
		return b(s.FeatureData[i][j] < 0), true
	case "tile_cols_log2":
		return int64(h.TileColsLog2), true
	case "tile_rows_log2":
		return int64(h.TileRowsLog2), true
	case "header_size_in_bytes":
		return int64(h.CompressedSize), true
	}
	return 0, false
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
	fields := 0
	for n, packet := range packets {
		pics, err := d.Decode(packet)
		if err != nil {
			t.Fatalf("packet %d: %v", n, err)
		}
		all = append(all, pics...)
		var frames []streamtest.Section
		for _, s := range trace[n] {
			switch s.Title {
			case "Frame":
				frames = append(frames, s)
			case "Superframe Index":
				k := 0
				for _, f := range s.Fields {
					if base, idx := streamtest.Index(f.Name); base == "frame_sizes" {
						if idx[0] >= len(pics) || int64(pics[idx[0]].Size) != f.Value {
							t.Errorf("packet %d: frame %d size differs from the index's %d", n, idx[0], f.Value)
						}
						k++
					}
				}
				if k != len(pics) {
					t.Errorf("packet %d: %d pictures, the index has %d", n, len(pics), k)
				}
			default:
				t.Errorf("packet %d: unknown trace section %q", n, s.Title)
			}
		}
		if len(frames) != len(pics) {
			t.Fatalf("packet %d: %d pictures, ffmpeg saw %d frames", n, len(pics), len(frames))
		}
		for i, s := range frames {
			h := &pics[i].Header
			for _, f := range s.Fields {
				got, ok := value(h, f.Name)
				if base, idx := streamtest.Index(f.Name); base == "feature_sign" && h.Segmentation.FeatureData[idx[0]][idx[1]] == 0 {
					got = f.Value // minus zero is zero
				}
				switch {
				case !ok:
					t.Fatalf("packet %d: no value for %s", n, f.Name)
				case got != f.Value:
					t.Errorf("packet %d frame %d: %s is %d, ffmpeg says %d", n, i, f.Name, got, f.Value)
				}
				fields++
				if f.Name == "header_size_in_bytes" && (f.Pos+f.Len+7)/8 != h.UncompressedSize {
					t.Errorf("packet %d frame %d: header ends at byte %d, ffmpeg's at %d", n, i, h.UncompressedSize, (f.Pos+f.Len+7)/8)
				}
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	t.Logf("%d packets, %d frames, %d fields compared", len(packets), len(all), fields)
	return all
}
