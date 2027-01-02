//go:build linux && (amd64 || arm64)

package vaapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// structs are the structs of types.go with their names in C.
var structs = map[string]any{
	"VAConfigAttrib": configAttrib{}, "VASurfaceAttrib": surfaceAttrib{}, "VAGenericValue": genericValue{}, "VAImageFormat": imageFormat{}, "VAImage": imageInfo{},
	"VADRMPRIMESurfaceDescriptor": primeDescriptor{}, "VAPictureH264": pictureH264{}, "VAPictureParameterBufferH264": pictureParameterBufferH264{},
	"VAIQMatrixBufferH264": iqMatrixBufferH264{}, "VASliceParameterBufferH264": sliceParameterBufferH264{}, "VAPictureHEVC": pictureHEVC{},
	"VAPictureParameterBufferHEVC": pictureParameterBufferHEVC{}, "VAIQMatrixBufferHEVC": iqMatrixBufferHEVC{},
	"VASliceParameterBufferHEVC": sliceParameterBufferHEVC{}, "VADecPictureParameterBufferVP9": decPictureParameterBufferVP9{},
	"VASegmentParameterVP9": segmentParameterVP9{}, "VASliceParameterBufferVP9": sliceParameterBufferVP9{},
	"VASegmentationStructAV1": segmentationStructAV1{}, "VAFilmGrainStructAV1": filmGrainStructAV1{}, "VAWarpedMotionParamsAV1": warpedMotionParamsAV1{},
	"VADecPictureParameterBufferAV1": decPictureParameterBufferAV1{}, "VASliceParameterBufferAV1": sliceParameterBufferAV1{},
}

// constants are the numbers of api.go with their names in C.
var constants = map[string]uint32{
	"VAProfileH264Main": profileH264Main, "VAProfileH264High": profileH264High, "VAProfileH264ConstrainedBaseline": profileH264ConstrainedBaseline,
	"VAProfileHEVCMain": profileHEVCMain, "VAProfileHEVCMain10": profileHEVCMain10, "VAProfileVP9Profile0": profileVP9Profile0,
	"VAProfileVP9Profile2": profileVP9Profile2, "VAProfileAV1Profile0": profileAV1Profile0, "VAProfileH264High10": profileH264High10,
	"VAEntrypointVLD": entrypointVLD, "VAConfigAttribRTFormat": configRTFormat, "VAConfigAttribMaxPictureWidth": configMaxPictureWidth,
	"VAConfigAttribMaxPictureHeight": configMaxPictureHeight, "VA_ATTRIB_NOT_SUPPORTED": attribNotSupported, "VA_RT_FORMAT_YUV420": rtFormatYUV420,
	"VA_RT_FORMAT_YUV420_10": rtFormatYUV42010, "VA_FOURCC_NV12": fourccNV12, "VA_FOURCC_P010": fourccP010, "VA_LSB_FIRST": lsbFirst,
	"VASurfaceAttribPixelFormat": surfacePixelFormat, "VASurfaceAttribMinWidth": surfaceMinWidth, "VASurfaceAttribMaxWidth": surfaceMaxWidth,
	"VASurfaceAttribMinHeight": surfaceMinHeight, "VASurfaceAttribMaxHeight": surfaceMaxHeight, "VA_SURFACE_ATTRIB_SETTABLE": surfaceSettable,
	"VAGenericValueTypeInteger": valueInteger, "VA_INVALID_ID": invalidID, "VA_PROGRESSIVE": progressive,
	"VAPictureParameterBufferType": bufferPictureParameter, "VAIQMatrixBufferType": bufferIQMatrix, "VASliceParameterBufferType": bufferSliceParameter,
	"VASliceDataBufferType": bufferSliceData, "VASurfaceRendering": surfaceRendering, "VASurfaceReady": surfaceReady,
	"VA_SURFACE_ATTRIB_MEM_TYPE_DRM_PRIME_2": memoryDRMPrime2, "VA_EXPORT_SURFACE_READ_ONLY": exportReadOnly,
	"VA_EXPORT_SURFACE_SEPARATE_LAYERS": exportSeparateLayers, "VA_PICTURE_H264_INVALID": pictureInvalid, "VA_PICTURE_HEVC_INVALID": pictureInvalid,
	"VA_PICTURE_H264_TOP_FIELD": h264TopField, "VA_PICTURE_H264_BOTTOM_FIELD": h264BottomField,
	"VA_PICTURE_H264_SHORT_TERM_REFERENCE": h264ShortTerm, "VA_PICTURE_H264_LONG_TERM_REFERENCE": h264LongTerm,
	"VA_PICTURE_HEVC_LONG_TERM_REFERENCE": hevcLongTerm, "VA_PICTURE_HEVC_RPS_ST_CURR_BEFORE": hevcStCurrBefore,
	"VA_PICTURE_HEVC_RPS_ST_CURR_AFTER": hevcStCurrAfter, "VA_PICTURE_HEVC_RPS_LT_CURR": hevcLtCurr, "VA_STATUS_SUCCESS": statusSuccess,
}

// TestLayout compares the structs and numbers with libva's headers, by a C
// program.
func TestLayout(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		hwtest.Missing(t, "no C compiler")
	}
	var headers strings.Builder
	for _, name := range []string{"va", "va_drmcommon", "va_dec_hevc", "va_dec_vp9", "va_dec_av1"} {
		b, err := os.ReadFile("/usr/include/va/" + name + ".h")
		if err != nil {
			hwtest.Missing(t, "no headers of libva")
		}
		headers.Write(b)
	}
	text := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(headers.String(), "")
	plain := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }

	var c strings.Builder
	c.WriteString("#include <stddef.h>\n#include <stdio.h>\n#include <va/va.h>\n#include <va/va_drmcommon.h>\nint main() {\n")
	type field struct {
		name        string
		offset, len uintptr
	}
	var want []field
	for name, v := range structs {
		typ := reflect.TypeOf(v)
		want = append(want, field{name, 0, typ.Size()})
		fmt.Fprintf(&c, "printf(\"0 %%zu\\n\", sizeof(%s));\n", name)
		end := strings.Index(text, "} "+name+";")
		if end < 0 {
			end = strings.Index(text, "}\n"+name+";")
		}
		if end < 0 {
			t.Errorf("the headers have no %s", name)
			continue
		}
		body := text[:end]
		body = body[max(0, strings.LastIndex(body, "\ntypedef struct")):]
		names := map[string]string{}
		for _, w := range regexp.MustCompile(`\w+`).FindAllString(body, -1) {
			names[plain(w)] = w
		}
		for _, f := range reflect.VisibleFields(typ) {
			if f.Anonymous || name == "VAGenericValue" && f.Name == "Value" {
				continue
			}
			in := names[plain(f.Name)]
			if in == "" {
				t.Errorf("%s has no %s", name, f.Name)
				continue
			}
			want = append(want, field{name + "." + in, f.Offset, f.Type.Size()})
			fmt.Fprintf(&c, "printf(\"%%zu %%zu\\n\", offsetof(%s, %s), sizeof(((%[1]s *)0)->%[2]s));\n", name, in)
		}
	}
	for name, v := range constants {
		want = append(want, field{name, uintptr(v), 0})
		fmt.Fprintf(&c, "printf(\"%%u 0\\n\", (unsigned)(%s));\n", name)
	}
	c.WriteString("}\n")
	dir := t.TempDir()
	source, exe := filepath.Join(dir, "layout.c"), filepath.Join(dir, "layout")
	if err := os.WriteFile(source, []byte(c.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-o", exe, source).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(want) {
		t.Fatalf("%d lines for %d", len(lines), len(want))
	}
	for i, w := range want {
		var a, b uintptr
		fmt.Sscan(lines[i], &a, &b)
		if a != w.offset || b != w.len {
			t.Errorf("%s: %d and %d bytes, in C %d and %d", w.name, w.offset, w.len, a, b)
		}
	}
}
