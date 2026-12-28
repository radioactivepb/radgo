package h265

// Compares what the package reads with what ffmpeg's trace_headers reads from
// the same stream. It runs where ffmpeg is installed.

import (
	"bufio"
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type element struct {
	pos   int // in bits from the start of the NAL unit, without emulation prevention
	bits  int
	name  string
	index []int
	value int64
}

type unit struct {
	kind     string
	elements []element
	// extradata is set for the units of the file's setup data.
	extradata bool
}

var (
	traceLine    = regexp.MustCompile(`^\[trace_headers @ [^]]*\] (.*)$`)
	traceElement = regexp.MustCompile(`^(\d+)\s+([A-Za-z0-9_]+)((?:\[\d+\])*)\s+([01]*)\s*=\s*(-?\d+)$`)
	traceIndex   = regexp.MustCompile(`\d+`)
)

// units of the kinds that the package reads.
var traced = map[string]NALType{
	"Video Parameter Set":    VPSNUT,
	"Sequence Parameter Set": SPSNUT,
	"Picture Parameter Set":  PPSNUT,
	"Slice Segment Header":   TrailR,
}

func ffmpegTrace(t *testing.T, file string) []unit {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-hide_banner", "-i", file, "-c", "copy", "-bsf:v", "trace_headers", "-f", "null", "-")
	var b bytes.Buffer
	cmd.Stderr = &b
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b.String())
	}
	var units []unit
	var cur *unit
	extradata := true
	sc := bufio.NewScanner(&b)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		m := traceLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		if strings.HasPrefix(m[1], "Packet:") {
			extradata, cur = false, nil
			continue
		}
		e := traceElement.FindStringSubmatch(m[1])
		if e == nil {
			if _, ok := traced[m[1]]; ok {
				units = append(units, unit{kind: m[1], extradata: extradata})
				cur = &units[len(units)-1]
			} else {
				cur = nil
			}
			continue
		}
		if cur == nil {
			continue
		}
		el := element{name: e[2], bits: len(e[4])}
		el.pos, _ = strconv.Atoi(e[1])
		el.value, _ = strconv.ParseInt(e[5], 10, 64)
		for _, x := range traceIndex.FindAllString(e[3], -1) {
			i, _ := strconv.Atoi(x)
			el.index = append(el.index, i)
		}
		cur.elements = append(cur.elements, el)
	}
	return units
}

// packetsOnly drops the units of the setup data: for a raw stream ffmpeg makes
// it up from the parameter sets that come again in the packets.
func packetsOnly(u []unit) []unit {
	for len(u) > 0 && u[0].extradata {
		u = u[1:]
	}
	return u
}

// ignored are the elements that the package keeps nowhere.
var ignored = regexp.MustCompile(`^(forbidden_zero_bit|nal_unit_type|nuh_layer_id|nuh_temporal_id_plus1|` +
	`rbsp_.*|alignment_bit_.*|.*reserved.*|general_inbld_flag|general_max_14bit_constraint_flag|` +
	`layer_id_included_flag|hrd_layer_set_idx|cprms_present_flag|sub_layer_profile_.*|sub_layer_tier_flag|` +
	`sub_layer_progressive_source_flag|sub_layer_interlaced_source_flag|sub_layer_non_packed_constraint_flag|` +
	`sub_layer_frame_only_constraint_flag|sub_layer_inbld_flag|sub_layer_.*_constraint_flag|` +
	`scaling_list_pred_mode_flag|scaling_list_pred_matrix_id_delta|scaling_list_dc_coef_minus8|scaling_list_delta_coeff?|` +
	`slice_segment_header_extension_data_byte|sps_extension_data_flag|pps_extension_data_flag)$`)

var aliases = map[string]string{
	"sps_palette_predictor_initializer":  "PredictorPaletteEntries",
	"pps_palette_predictor_initializers": "PredictorPaletteEntries",
	"sps_palette_predictor_initializers": "PredictorPaletteEntries",
	"pps_palette_predictor_initializer":  "PredictorPaletteEntries",
	"matrix_coefficients":                "MatrixCoeffs",
	// ffmpeg's names without the plural.
	"sps_palette_predictor_initializer_present_flag": "SPSPalettePredictorInitializersPresentFlag",
	"intra_boundary_filtering_disable_flag":          "IntraBoundaryFilteringDisabledFlag",
	"sps_num_palette_predictor_initializer_minus1":   "SPSNumPalettePredictorInitializersMinus1",
	"pps_palette_predictor_initializer_present_flag": "PPSPalettePredictorInitializersPresentFlag",
	"pps_num_palette_predictor_initializer":          "PPSNumPalettePredictorInitializers",
	"chroma_offset_l0":                               "delta_chroma_offset_l0",
	"chroma_offset_l1":                               "delta_chroma_offset_l1",
}

// find looks for the field named like a syntax element, in v and the structures
// inside it.
func find(v reflect.Value, name string) (reflect.Value, bool) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	for i := range v.NumField() {
		if strings.ToLower(v.Type().Field(i).Name) == name {
			return v.Field(i), true
		}
	}
	for i := range v.NumField() {
		if f, ok := find(v.Field(i), name); ok {
			return f, true
		}
	}
	return reflect.Value{}, false
}

func lookup(v any, name string, index []int) (int64, error) {
	if a, ok := aliases[name]; ok {
		name = a
	}
	want := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	root := reflect.ValueOf(v)
	f, ok := find(root, want)
	if !ok {
		// The names that VPS and SPS share are without their prefix.
		if _, rest, cut := strings.Cut(name, "_"); cut && (strings.HasPrefix(name, "sps_max") || strings.HasPrefix(name, "vps_max")) {
			f, ok = find(root, strings.ToLower(strings.ReplaceAll(rest, "_", "")))
		}
	}
	if !ok {
		// The two lists of the weight table are one field.
		for l, suffix := range []string{"_l0", "_l1"} {
			if strings.Contains(name, suffix) {
				f, ok = find(root, strings.ToLower(strings.ReplaceAll(strings.Replace(name, suffix, "", 1), "_", "")))
				index = append([]int{l}, index...)
			}
		}
	}
	if !ok {
		return 0, fmt.Errorf("no field for %s", name)
	}
	for len(index) > 0 && (f.Kind() == reflect.Array || f.Kind() == reflect.Slice || f.Kind() == reflect.Pointer) {
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
			continue
		}
		if index[0] >= f.Len() {
			return 0, fmt.Errorf("%s[%d]: only %d", name, index[0], f.Len())
		}
		f, index = f.Index(index[0]), index[1:]
	}
	var x int64
	switch {
	case f.Kind() == reflect.Bool:
		if f.Bool() {
			x = 1
		}
	case f.CanInt():
		x = f.Int()
	case f.CanUint():
		x = int64(f.Uint())
	default:
		return 0, fmt.Errorf("%s is a %s", name, f.Kind())
	}
	if len(index) == 1 { // a flag array kept as a bit mask
		x = x >> index[0] & 1
	}
	return x, nil
}

var rpsElement = regexp.MustCompile(`^(inter_ref_pic_set_prediction_flag|delta_idx_minus1|delta_rps_sign|abs_delta_rps_minus1|` +
	`used_by_curr_pic_flag|use_delta_flag|num_negative_pics|num_positive_pics|delta_poc_s[01]_minus1|used_by_curr_pic_s[01]_flag)$`)

// compare checks each element of a traced unit against the structure read from
// the same NAL unit.
func compare(t *testing.T, where string, u unit, v any) (checked int) {
	t.Helper()
	bad := 0
	report := func(format string, a ...any) {
		if bad++; bad <= 5 {
			t.Errorf("%s, %s: "+format, append([]any{where, u.kind}, a...)...)
		}
	}
	set, sub, hrdSeen := -1, 0, 0
	for _, e := range u.elements {
		if ignored.MatchString(e.name) || e.name == "entry_point_offset_minus1" { // passed over
			continue
		}
		var got int64
		var err error
		sps, isSPS := v.(*SPS)
		switch {
		case isSPS && rpsElement.MatchString(e.name):
			if e.name == "inter_ref_pic_set_prediction_flag" || e.name == "num_negative_pics" && set < 0 {
				set++
			}
			if set < 0 || set >= len(sps.ShortTermRefPicSets) {
				report("%s of set %d of %d", e.name, set, len(sps.ShortTermRefPicSets))
				continue
			}
			got, err = lookup(&sps.ShortTermRefPicSets[set], e.name, e.index)
		case e.name == "fixed_pic_rate_general_flag":
			sub, hrdSeen = e.index[0], 0
			got, err = lookup(v, e.name, e.index)
		case e.name == "bit_rate_value_minus1" || e.name == "cpb_size_value_minus1" || e.name == "cbr_flag" ||
			e.name == "cpb_size_du_value_minus1" || e.name == "bit_rate_du_value_minus1":
			// One run of these for the NAL parameters, then one for VCL.
			if e.name == "bit_rate_value_minus1" && e.index[0] == 0 {
				hrdSeen++
			}
			f, ok := find(reflect.ValueOf(v), "hrd")
			if !ok || f.IsNil() {
				report("%s without HRD parameters", e.name)
				continue
			}
			h := f.Interface().(*HRDParameters)
			list := h.VCL
			if hrdSeen == 1 && h.NALHRDParametersPresentFlag {
				list = h.NAL
			}
			if e.name == "cbr_flag" {
				got = int64(list[sub].CBRFlag >> e.index[0] & 1)
			} else {
				got, err = lookup(&list[sub], e.name, e.index)
			}
		default:
			got, err = lookup(v, e.name, e.index)
		}
		if err != nil {
			report("%v", err)
			continue
		}
		if got != e.value {
			report("%s%v = %d, ffmpeg %d", e.name, e.index, got, e.value)
		}
		checked++
	}
	if h, ok := v.(*SliceHeader); ok {
		checkSizes(t, where, u, h)
	}
	return checked
}

// checkSizes checks the header's size and that of st_ref_pic_set() in it
// against the positions in the trace.
func checkSizes(t *testing.T, where string, u unit, h *SliceHeader) {
	t.Helper()
	last := u.elements[len(u.elements)-1]
	if size := (last.pos + last.bits + 7) / 8; size != h.HeaderSize {
		t.Errorf("%s: header of %d bytes, ffmpeg %d", where, h.HeaderSize, size)
	}
	want, start := 0, 0
	for _, e := range u.elements {
		switch {
		case e.name == "short_term_ref_pic_set_sps_flag":
			if e.value == 0 {
				start = e.pos + e.bits
			}
		case start != 0 && !rpsElement.MatchString(e.name):
			want, start = e.pos-start, 0
		}
	}
	if want != int(h.NumBitsForSTRefPicSetInSlice) {
		t.Errorf("%s: NumBitsForSTRefPicSetInSlice %d, ffmpeg %d", where, h.NumBitsForSTRefPicSetInSlice, want)
	}
}

// compareStream reads the NAL units in turn and compares each parameter set and
// slice header with the next unit of the trace.
func compareStream(t *testing.T, units []unit, nals [][]byte) {
	t.Helper()
	var sets Sets
	var prev *SliceHeader
	n, checked := 0, 0
	kinds := map[string]int{}
	for i, nal := range nals {
		typ, _, _, _ := nalHeader(nal)
		var v any
		var err error
		switch {
		case typ == VPSNUT:
			var p *VPS
			if p, err = ParseVPS(nal); err == nil {
				sets.VPS[p.VPSVideoParameterSetID], v = p, p
			}
		case typ == SPSNUT:
			var p *SPS
			if p, err = ParseSPS(nal); err == nil {
				sets.SPS[p.SPSSeqParameterSetID], v = p, p
			}
		case typ == PPSNUT:
			var p *PPS
			if p, err = ParsePPS(nal); err == nil {
				sets.PPS[p.PPSPicParameterSetID], v = p, p
			}
		case typ.slice():
			var h *SliceHeader
			if h, err = ParseSliceHeader(nal, &sets, prev); err == nil {
				v = h
				if !h.DependentSliceSegmentFlag {
					prev = h
				}
			}
		default:
			continue
		}
		where := fmt.Sprintf("NAL unit %d (type %d)", i, typ)
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		if n >= len(units) {
			t.Fatalf("%s: the trace has only %d units", where, len(units))
		}
		kind := traced[units[n].kind]
		if kind != typ && !(kind == TrailR && typ.slice()) {
			t.Fatalf("%s: the trace has a %s here", where, units[n].kind)
		}
		kinds[units[n].kind]++
		checked += compare(t, where, units[n], v)
		n++
		if t.Failed() {
			t.FailNow()
		}
	}
	if n != len(units) {
		t.Fatalf("%d units compared, the trace has %d", n, len(units))
	}
	t.Logf("%d elements of %v", checked, kinds)
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("no %s", p)
		}
	}
}

func clips(t *testing.T) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join("testdata", "*.mp4"))
	if err != nil || len(m) == 0 {
		t.Fatal("no clips")
	}
	return m
}

func TestFFmpegTrace(t *testing.T) {
	needFFmpeg(t)
	for _, file := range clips(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			compareStream(t, ffmpegTrace(t, file), allNALs(t, file))
		})
	}
}
