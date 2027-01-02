//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/hwpic/hwtest"
)

// testdata/layout.txt says what Vulkan's headers do: the size of each struct
// and where its fields are, the names of the bits of its flags, and numbers.
// Few systems have headers with AV1 and VP9, so the tests compare with that
// file, and with VULKAN_HEADERS set to a folder with Vulkan-Headers 1.4.317 or
// later they compare it with the headers too. -update writes it.

var update = flag.Bool("update", false, "write testdata/layout.txt from the headers in VULKAN_HEADERS")

// structs are all structs of the types files that have a name in C.
var structs = []any{
	extent2D{}, offset2D{}, extent3D{}, offset3D{},
	applicationInfo{}, instanceCreateInfo{}, extensionProperties{}, physicalDeviceDriverProperties{}, conformanceVersion{},
	physicalDeviceVulkan12Features{}, physicalDeviceVulkan13Features{}, physicalDeviceVideoDecodeVP9Features{}, queueFamilyProperties2{},
	queueFamilyProperties{}, queueFamilyVideoProperties{}, queueFamilyQueryResultStatusProperties{}, physicalDeviceMemoryProperties{},
	memoryType{}, memoryHeap{}, physicalDeviceExternalMemoryHostPropertiesEXT{}, memoryHostPointerPropertiesEXT{},
	importMemoryHostPointerInfoEXT{}, externalMemoryBufferCreateInfo{},
	externalMemoryImageCreateInfo{}, exportMemoryAllocateInfo{}, memoryDedicatedAllocateInfo{}, memoryGetFdInfo{},
	physicalDeviceIDProperties{}, physicalDeviceImageFormatInfo2{}, physicalDeviceExternalImageFormatInfo{}, imageFormatProperties{},
	imageFormatProperties2{}, externalMemoryProperties{}, externalImageFormatProperties{}, imageCopy{}, deviceQueueCreateInfo{}, deviceCreateInfo{}, imageCreateInfo{},
	imageViewCreateInfo{}, componentMapping{}, imageSubresourceRange{}, memoryRequirements{}, memoryAllocateInfo{}, bufferCreateInfo{},
	commandPoolCreateInfo{}, commandBufferAllocateInfo{}, commandBufferBeginInfo{}, semaphoreCreateInfo{}, semaphoreTypeCreateInfo{},
	semaphoreWaitInfo{}, queryPoolCreateInfo{}, imageMemoryBarrier2{}, memoryBarrier2{}, dependencyInfo{}, bufferImageCopy{},
	imageSubresourceLayers{}, semaphoreSubmitInfo{}, commandBufferSubmitInfo{}, submitInfo2{},
	videoProfileInfo{}, videoProfileListInfo{}, videoCapabilities{}, videoDecodeCapabilities{}, physicalDeviceVideoFormatInfo{},
	videoFormatProperties{}, videoPictureResourceInfo{}, videoReferenceSlotInfo{}, videoSessionMemoryRequirements{},
	bindVideoSessionMemoryInfo{}, videoSessionCreateInfo{}, videoSessionParametersCreateInfo{}, videoBeginCodingInfo{},
	videoEndCodingInfo{}, videoCodingControlInfo{}, videoDecodeInfo{}, videoDecodeUsageInfo{},
	videoDecodeH264ProfileInfo{}, videoDecodeH264Capabilities{}, videoDecodeH264SessionParametersAddInfo{},
	videoDecodeH264SessionParametersCreateInfo{}, videoDecodeH264PictureInfo{}, videoDecodeH264DpbSlotInfo{},
	stdH264SequenceParameterSet{}, stdH264PictureParameterSet{}, stdDecodeH264PictureInfo{}, stdDecodeH264ReferenceInfo{},
	stdH264ScalingLists{}, stdH264SequenceParameterSetVui{},
	videoDecodeH265ProfileInfo{}, videoDecodeH265Capabilities{}, videoDecodeH265SessionParametersAddInfo{},
	videoDecodeH265SessionParametersCreateInfo{}, videoDecodeH265PictureInfo{}, videoDecodeH265DpbSlotInfo{},
	stdH265VideoParameterSet{}, stdH265SequenceParameterSet{}, stdH265PictureParameterSet{}, stdDecodeH265PictureInfo{},
	stdDecodeH265ReferenceInfo{}, stdH265ScalingLists{}, stdH265DecPicBufMgr{}, stdH265ProfileTierLevel{}, stdH265ShortTermRefPicSet{},
	stdH265LongTermRefPicsSps{}, stdH265PredictorPaletteEntries{},
	videoDecodeAV1ProfileInfo{}, videoDecodeAV1Capabilities{}, videoDecodeAV1SessionParametersCreateInfo{}, videoDecodeAV1PictureInfo{},
	videoDecodeAV1DpbSlotInfo{},
	stdAV1SequenceHeader{}, stdAV1ColorConfig{}, stdDecodeAV1PictureInfo{}, stdDecodeAV1ReferenceInfo{}, stdAV1TileInfo{},
	stdAV1Quantization{}, stdAV1Segmentation{}, stdAV1LoopFilter{}, stdAV1CDEF{}, stdAV1LoopRestoration{}, stdAV1GlobalMotion{},
	stdAV1FilmGrain{},
	videoDecodeVP9ProfileInfo{}, videoDecodeVP9Capabilities{}, videoDecodeVP9PictureInfo{}, stdDecodeVP9PictureInfo{},
	stdVP9ColorConfig{}, stdVP9LoopFilter{}, stdVP9Segmentation{},
}

// constants are the numbers of api.go that have a name in C.
var constants = map[string]int64{
	"VK_API_VERSION_1_3": version13, "VK_PHYSICAL_DEVICE_TYPE_DISCRETE_GPU": typeDiscrete, "VK_PHYSICAL_DEVICE_TYPE_INTEGRATED_GPU": typeIntegrated,
	"VK_PHYSICAL_DEVICE_TYPE_CPU": typeCPU, "VK_DRIVER_ID_MESA_RADV": driverRADV, "VK_DRIVER_ID_NVIDIA_PROPRIETARY": driverNVIDIA,
	"VK_DRIVER_ID_INTEL_OPEN_SOURCE_MESA": driverANV, "VK_DRIVER_ID_MESA_NVK": driverNVK,
	"VK_VIDEO_CODEC_OPERATION_DECODE_H264_BIT_KHR": opH264, "VK_VIDEO_CODEC_OPERATION_DECODE_H265_BIT_KHR": opH265,
	"VK_VIDEO_CODEC_OPERATION_DECODE_AV1_BIT_KHR": opAV1, "VK_VIDEO_CODEC_OPERATION_DECODE_VP9_BIT_KHR": opVP9,
	"VK_VIDEO_CHROMA_SUBSAMPLING_MONOCHROME_BIT_KHR": chroma400, "VK_VIDEO_CHROMA_SUBSAMPLING_420_BIT_KHR": chroma420,
	"VK_VIDEO_CHROMA_SUBSAMPLING_422_BIT_KHR": chroma422, "VK_VIDEO_CHROMA_SUBSAMPLING_444_BIT_KHR": chroma444,
	"VK_QUEUE_GRAPHICS_BIT": queueGraphics, "VK_QUEUE_COMPUTE_BIT": queueCompute, "VK_QUEUE_TRANSFER_BIT": queueTransfer,
	"VK_QUEUE_VIDEO_DECODE_BIT_KHR": queueVideoDecode, "VK_FORMAT_R8_UNORM": formatR8, "VK_FORMAT_R10X6_UNORM_PACK16": formatR10X6,
	"VK_FORMAT_G8_B8R8_2PLANE_420_UNORM": formatNV12, "VK_FORMAT_G10X6_B10X6R10X6_2PLANE_420_UNORM_3PACK16": formatP010,
	"VK_IMAGE_USAGE_TRANSFER_SRC_BIT": usageTransferSrc, "VK_IMAGE_USAGE_VIDEO_DECODE_DST_BIT_KHR": usageDecodeDst,
	"VK_IMAGE_USAGE_VIDEO_DECODE_DPB_BIT_KHR": usageDecodeDPB, "VK_BUFFER_USAGE_TRANSFER_DST_BIT": bufferTransferDst,
	"VK_BUFFER_USAGE_VIDEO_DECODE_SRC_BIT_KHR": bufferDecodeSrc, "VK_IMAGE_ASPECT_COLOR_BIT": aspectColor,
	"VK_IMAGE_ASPECT_PLANE_0_BIT": aspectPlane0, "VK_IMAGE_ASPECT_PLANE_1_BIT": aspectPlane1, "VK_QUEUE_FAMILY_IGNORED": familyIgnored,
	"VK_SHARING_MODE_CONCURRENT": sharingConcurrent, "VK_IMAGE_VIEW_TYPE_2D": viewType2D, "VK_IMAGE_VIEW_TYPE_2D_ARRAY": viewType2DArray,
	"VK_IMAGE_TYPE_2D": imageType2D, "VK_EXTERNAL_MEMORY_HANDLE_TYPE_HOST_ALLOCATION_BIT_EXT": hostPointer,
	"VK_MEMORY_PROPERTY_DEVICE_LOCAL_BIT": memoryDeviceLocal, "VK_MEMORY_PROPERTY_HOST_VISIBLE_BIT": memoryHostVisible,
	"VK_MEMORY_PROPERTY_HOST_COHERENT_BIT": memoryHostCoherent, "VK_MEMORY_PROPERTY_HOST_CACHED_BIT": memoryHostCached,
	"VK_IMAGE_LAYOUT_UNDEFINED": layoutUndefined, "VK_IMAGE_LAYOUT_TRANSFER_SRC_OPTIMAL": layoutTransferSrc,
	"VK_IMAGE_LAYOUT_VIDEO_DECODE_DST_KHR": layoutDecodeDst, "VK_IMAGE_LAYOUT_VIDEO_DECODE_DPB_KHR": layoutDecodeDPB,
	"VK_PIPELINE_STAGE_2_ALL_COMMANDS_BIT": stageAll, "VK_PIPELINE_STAGE_2_HOST_BIT": stageHost, "VK_ACCESS_2_HOST_READ_BIT": accessHostRead,
	"VK_ACCESS_2_MEMORY_READ_BIT": accessRead, "VK_ACCESS_2_MEMORY_WRITE_BIT": accessWrite, "VK_QUERY_TYPE_RESULT_STATUS_ONLY_KHR": queryStatus,
	"VK_QUERY_RESULT_WITH_STATUS_BIT_KHR": withStatus, "VK_QUERY_RESULT_STATUS_COMPLETE_KHR": statusComplete,
	"VK_VIDEO_CAPABILITY_SEPARATE_REFERENCE_IMAGES_BIT_KHR": capSeparateImages, "VK_VIDEO_DECODE_CAPABILITY_DPB_AND_OUTPUT_COINCIDE_BIT_KHR": capCoincide,
	"VK_VIDEO_DECODE_CAPABILITY_DPB_AND_OUTPUT_DISTINCT_BIT_KHR": capDistinct, "VK_VIDEO_CODING_CONTROL_RESET_BIT_KHR": codingReset,
	"VK_VIDEO_DECODE_H264_PICTURE_LAYOUT_PROGRESSIVE_KHR":                      layoutProgressive,
	"VK_VIDEO_DECODE_H264_PICTURE_LAYOUT_INTERLACED_INTERLEAVED_LINES_BIT_KHR": layoutInterleaved,
	"VK_SEMAPHORE_TYPE_TIMELINE":                                               semaphoreTimeline, "VK_TIMEOUT": resultTimeout, "VK_INCOMPLETE": resultIncomplete,
	"VK_ERROR_VIDEO_PICTURE_LAYOUT_NOT_SUPPORTED_KHR": errorLayout, "VK_ERROR_VIDEO_PROFILE_OPERATION_NOT_SUPPORTED_KHR": errorOperation,
	"VK_ERROR_VIDEO_PROFILE_FORMAT_NOT_SUPPORTED_KHR": errorFormat, "VK_ERROR_VIDEO_PROFILE_CODEC_NOT_SUPPORTED_KHR": errorCodec,
	"VK_ERROR_INVALID_VIDEO_STD_PARAMETERS_KHR": errorStdParameters, "VK_FORMAT_R8G8_UNORM": formatRG8, "VK_FORMAT_R16_UNORM": formatR16,
	"VK_FORMAT_R16G16_UNORM": formatRG16, "VK_IMAGE_USAGE_TRANSFER_DST_BIT": usageTransferDst, "VK_IMAGE_USAGE_SAMPLED_BIT": usageSampled,
	"VK_QUEUE_FAMILY_EXTERNAL": familyExternal, "VK_EXTERNAL_MEMORY_HANDLE_TYPE_OPAQUE_FD_BIT": opaqueFD, "VK_IMAGE_LAYOUT_GENERAL": layoutGeneral,
}

// plain makes names of Go and C the same.
func plain(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }

func cName(t reflect.Type) string {
	if s, ok := strings.CutPrefix(t.Name(), "std"); ok {
		return "StdVideo" + s
	}
	return "Vk" + strings.ToUpper(t.Name()[:1]) + t.Name()[1:]
}

// fromHeaders makes layout.txt.
func fromHeaders(t *testing.T, dir string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		hwtest.Missing(t, "no C compiler")
	}
	files := []string{"vulkan/vulkan_core.h"}
	for _, c := range []string{"h264", "h265", "av1", "vp9"} {
		files = append(files, "vk_video/vulkan_video_codec_"+c+"std.h", "vk_video/vulkan_video_codec_"+c+"std_decode.h")
	}
	var all, c strings.Builder
	c.WriteString("#include <stddef.h>\n#include <stdio.h>\n")
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			b, err = os.ReadFile(filepath.Join("/usr/include", f))
		}
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
		fmt.Fprintf(&c, "#include <%s>\n", f)
	}
	c.WriteString("int main(void) {\n")
	bodies := map[string]string{}
	for _, m := range regexp.MustCompile(`(?s)typedef struct (\w+) \{(.*?)\n\} \w+;`).FindAllStringSubmatch(all.String(), -1) {
		bodies[m[1]] = m[2]
	}
	kinds := map[string]string{}
	for _, m := range regexp.MustCompile(`(VK_STRUCTURE_TYPE_\w+) = \d+,`).FindAllStringSubmatch(all.String(), -1) {
		kinds[plain(strings.TrimPrefix(m[1], "VK_STRUCTURE_TYPE"))] = m[1]
	}
	field := regexp.MustCompile(`(?m)^\s+[\w* ]+?[ *](\w+)(?:\[\w+\])*(?::\s*\d+)?;`)
	bit := regexp.MustCompile(`uint32_t\s+(\w+)\s*:\s*1;`)
	for _, v := range structs {
		name := cName(reflect.TypeOf(v))
		if bodies[name] == "" {
			name += "KHR"
		}
		body := bodies[name]
		if body == "" {
			t.Errorf("the headers have no %s", name)
			continue
		}
		fmt.Fprintf(&c, "printf(\"struct %s %%zu\\n\", sizeof(%s));\n", name, name)
		if k := kinds[plain(strings.TrimPrefix(name, "Vk"))]; k != "" && strings.Contains(body, "sType") {
			fmt.Fprintf(&c, "printf(\"type %%d\\n\", %s);\n", k)
		}
		for _, m := range field.FindAllStringSubmatch(body, -1) {
			if !strings.HasPrefix(m[1], "reserved") {
				fmt.Fprintf(&c, "printf(\"field %s %%zu %%zu\\n\", offsetof(%s, %s), sizeof(((%s *)0)->%s));\n", m[1], name, m[1], name, m[1])
			}
		}
		if strings.HasPrefix(name, "Std") {
			if m := regexp.MustCompile(`(\w+)\s+flags;`).FindStringSubmatch(body); m != nil {
				for _, b := range bit.FindAllStringSubmatch(bodies[m[1]], -1) {
					fmt.Fprintf(&c, "puts(\"bit %s\");\n", b[1])
				}
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(constants)) {
		fmt.Fprintf(&c, "printf(\"number %s %%lld\\n\", (long long)%s);\n", n, n)
	}
	c.WriteString("}\n")
	src, exe := filepath.Join(t.TempDir(), "layout.c"), filepath.Join(t.TempDir(), "layout")
	if err := os.WriteFile(src, []byte(c.String()), 0o666); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-I"+dir, "-o", exe, src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// cStruct is a struct of layout.txt.
type cStruct struct {
	size, kind int
	fields     [][3]any // name, offset, size
	bits       []string
}

const layoutFile = "testdata/layout.txt"

func readLayout(t *testing.T) (map[string]*cStruct, map[string]int64) {
	t.Helper()
	b, err := os.ReadFile(layoutFile)
	if err != nil {
		t.Fatal(err)
	}
	all, numbers := map[string]*cStruct{}, map[string]int64{}
	var s *cStruct
	for l := range strings.Lines(string(b)) {
		var name string
		var x, y int
		w, l, _ := strings.Cut(strings.TrimSpace(l), " ")
		n := 0
		switch w {
		case "struct":
			n, _ = fmt.Sscan(l, &name, &x)
			s = &cStruct{size: x}
			all[plain(strings.TrimSuffix(name, "KHR"))] = s
		case "type":
			n, _ = fmt.Sscan(l, &s.kind)
		case "field":
			n, _ = fmt.Sscan(l, &name, &x, &y)
			s.fields = append(s.fields, [3]any{name, x, y})
		case "bit":
			n, s.bits = 1, append(s.bits, l)
		case "number":
			var v int64
			n, _ = fmt.Sscan(l, &name, &v)
			numbers[name] = v
		}
		if n == 0 {
			t.Fatalf("%s: %q", layoutFile, l)
		}
	}
	return all, numbers
}

func TestLayout(t *testing.T) {
	if dir := os.Getenv("VULKAN_HEADERS"); dir != "" {
		now := fromHeaders(t, dir)
		if *update && !t.Failed() {
			if err := os.WriteFile(layoutFile, []byte(now), 0o666); err != nil {
				t.Fatal(err)
			}
		}
		if b, _ := os.ReadFile(layoutFile); string(b) != now {
			t.Errorf("%s differs from the headers", layoutFile)
		}
	}
	all, numbers := readLayout(t)
	kinds := map[string]int{}
	for _, v := range structs {
		typ := reflect.TypeOf(v)
		c := all[plain(cName(typ))]
		if c == nil {
			t.Errorf("%s has no %s", layoutFile, cName(typ))
			continue
		}
		kinds[typ.Name()] = c.kind
		if int(typ.Size()) != c.size {
			t.Errorf("%s has %d bytes, not %d", typ.Name(), c.size, typ.Size())
		}
		k := 0
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Name == "_" {
				continue
			}
			if k == len(c.fields) {
				t.Errorf("%s has no %s", typ.Name(), f.Name)
				break
			}
			w := c.fields[k]
			k++
			if plain(f.Name) != plain(w[0].(string)) || int(f.Offset) != w[1] || int(f.Type.Size()) != w[2] {
				t.Errorf("%s: %s at %d with %d bytes, C has %v", typ.Name(), f.Name, f.Offset, f.Type.Size(), w)
			}
		}
		if k != len(c.fields) {
			t.Errorf("%s lacks %v", typ.Name(), c.fields[k:])
		}
	}
	for n, v := range constants {
		if numbers[n] != v {
			t.Errorf("%s is %d, not %d", n, numbers[n], v)
		}
	}
	checkSource(t, kinds)
}

// checkSource looks at each struct that the package writes: it must have its
// own sType. And no struct may be missing in the list above.
func checkSource(t *testing.T, kinds map[string]int) {
	files, _ := filepath.Glob("*.go")
	set := token.NewFileSet()
	seen := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeSpec:
				if _, ok := kinds[n.Name.Name]; !ok && strings.HasPrefix(name, "types") && n.Name.Name != "ptr" && n.Name.Name != "physicalDeviceProperties" && n.Name.Name != "physicalDeviceProperties2" {
					t.Errorf("%s isn't tested", n.Name.Name)
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "SType" {
					t.Errorf("%v: an sType that this test can't check", set.Position(n.Pos()))
				}
			case *ast.CompositeLit:
				id, ok := n.Type.(*ast.Ident)
				if !ok || kinds[id.Name] == 0 {
					break
				}
				seen[id.Name] = true
				got := "none"
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == "SType" {
						got = kv.Value.(*ast.BasicLit).Value
					}
				}
				if got != fmt.Sprint(kinds[id.Name]) {
					t.Errorf("%v: %s has the sType %s, not %d", set.Position(n.Pos()), id.Name, got, kinds[id.Name])
				}
			}
			return true
		})
	}
	for name, k := range kinds {
		if k != 0 && !seen[name] && name != "videoDecodeUsageInfo" {
			t.Logf("%s isn't used", name)
		}
	}
}
