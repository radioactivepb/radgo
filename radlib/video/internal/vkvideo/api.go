//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"reflect"
	"strings"

	"git.radon.win/radon/radgo/internal/chelper"
)

type fn = chelper.Func

// The functions, by their names without "vk". The loader has those of
// loaderAPI, and tells the addresses of the others.
type (
	loaderAPI struct {
		GetInstanceProcAddr, CreateInstance, EnumerateInstanceVersion fn
	}
	instanceAPI struct {
		EnumeratePhysicalDevices, EnumerateDeviceExtensionProperties, GetPhysicalDeviceProperties2,
		GetPhysicalDeviceQueueFamilyProperties2, GetPhysicalDeviceMemoryProperties,
		GetPhysicalDeviceVideoCapabilitiesKHR, GetPhysicalDeviceVideoFormatPropertiesKHR,
		GetPhysicalDeviceImageFormatProperties2, CreateDevice, GetDeviceProcAddr fn
	}
	deviceAPI struct {
		GetDeviceQueue, CreateImage, DestroyImage, GetImageMemoryRequirements, BindImageMemory,
		CreateImageView, DestroyImageView, CreateBuffer, DestroyBuffer, GetBufferMemoryRequirements, BindBufferMemory,
		AllocateMemory, FreeMemory, MapMemory, CreateCommandPool, AllocateCommandBuffers, BeginCommandBuffer, EndCommandBuffer,
		CreateSemaphore, GetSemaphoreCounterValue, WaitSemaphores, QueueSubmit2,
		CreateQueryPool, DestroyQueryPool, GetQueryPoolResults, CmdResetQueryPool, CmdBeginQuery, CmdEndQuery,
		CmdPipelineBarrier2, CmdCopyImageToBuffer, CmdCopyImage,
		CreateVideoSessionKHR, DestroyVideoSessionKHR, GetVideoSessionMemoryRequirementsKHR, BindVideoSessionMemoryKHR,
		CreateVideoSessionParametersKHR, DestroyVideoSessionParametersKHR,
		CmdBeginVideoCodingKHR, CmdEndVideoCodingKHR, CmdControlVideoCodingKHR, CmdDecodeVideoKHR,
		GetMemoryHostPointerPropertiesEXT, GetMemoryFdKHR fn
	}
)

// functions sets every field of the struct at api with get, whose argument is
// the C name.
func functions(api any, get func(name string) (fn, error)) error {
	v := reflect.ValueOf(api).Elem()
	for i := range v.NumField() {
		f, err := get("vk" + v.Type().Field(i).Name)
		if err != nil {
			return err
		}
		v.Field(i).Set(reflect.ValueOf(f))
	}
	return nil
}

func text(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	return strings.ToValidUTF8(s, "\uFFFD")
}

// flags returns a word with bit i set if the i-th value is true, as compilers
// lay out bit fields on every system there is.
func flags(set ...bool) (f uint32) {
	for i, b := range set {
		if b {
			f |= 1 << i
		}
	}
	return f
}

// Numbers from vulkan_core.h.
const (
	version13 = 1<<22 | 3<<12

	typeDiscrete, typeIntegrated, typeCPU = 2, 1, 4

	driverRADV, driverNVIDIA, driverANV, driverNVK = 3, 4, 6, 24

	opH264, opH265, opAV1, opVP9 = 1, 2, 4, 8

	chroma400, chroma420, chroma422, chroma444 = 1, 2, 4, 8

	queueGraphics, queueCompute, queueTransfer, queueVideoDecode = 1, 2, 4, 0x20

	formatR8, formatR10X6                       = 9, 1000156007
	formatRG8, formatR16, formatRG16            = 16, 70, 77
	formatNV12, formatP010                      = 1000156003, 1000156013
	usageTransferSrc, usageTransferDst          = 1, 2
	usageSampled                                = 4
	usageDecodeDst, usageDecodeDPB              = 0x400, 0x1000
	bufferTransferDst, bufferDecodeSrc          = 2, 0x2000
	aspectColor, aspectPlane0, aspectPlane1     = 1, 0x10, 0x20
	familyIgnored, familyExternal               = 1<<32 - 1, 1<<32 - 2
	opaqueFD                                    = 1 // VK_EXTERNAL_MEMORY_HANDLE_TYPE_OPAQUE_FD_BIT
	sharingConcurrent                           = 1
	viewType2D, viewType2DArray                 = 1, 5
	imageType2D                                 = 1
	hostPointer                                 = 0x80 // VK_EXTERNAL_MEMORY_HANDLE_TYPE_HOST_ALLOCATION_BIT_EXT
	memoryDeviceLocal, memoryHostVisible        = 1, 2
	memoryHostCoherent, memoryHostCached        = 4, 8
	layoutUndefined, layoutTransferSrc          = 0, 6
	layoutGeneral                               = 1
	layoutDecodeDst, layoutDecodeDPB            = 1000024000, 1000024002
	stageAll, stageHost                         = 0x10000, 0x4000
	accessHostRead, accessRead, accessWrite     = 0x2000, 0x8000, 0x10000
	queryStatus                                 = 1000023000 // VK_QUERY_TYPE_RESULT_STATUS_ONLY_KHR
	withStatus                                  = 0x10       // VK_QUERY_RESULT_WITH_STATUS_BIT_KHR
	statusComplete                              = 1
	capSeparateImages                           = 2
	capCoincide, capDistinct                    = 1, 2
	codingReset                                 = 1
	layoutProgressive, layoutInterleaved        = 0, 1 // VkVideoDecodeH264PictureLayoutFlagBitsKHR
	semaphoreTimeline                           = 1
	resultTimeout, resultIncomplete             = 2, 5
	errorLayout, errorOperation                 = -1000023001, -1000023002
	errorFormat, errorCodec, errorStdParameters = -1000023003, -1000023004, -1000299000
)
