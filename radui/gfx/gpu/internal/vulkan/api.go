//go:build linux && (amd64 || arm64)

package vulkan

import (
	"reflect"

	"git.radon.win/radon/radgo/internal/chelper"
)

type fn = chelper.Func

// The functions, by their names without "vk".
type instanceAPI struct {
	CreateInstance, DestroyInstance, EnumerateInstanceVersion,
	EnumeratePhysicalDevices, EnumerateDeviceExtensionProperties,
	GetPhysicalDeviceProperties, GetPhysicalDeviceProperties2,
	GetPhysicalDeviceFeatures2, GetPhysicalDeviceQueueFamilyProperties,
	GetPhysicalDeviceMemoryProperties, GetPhysicalDeviceExternalSemaphoreProperties,
	GetPhysicalDeviceFormatProperties2, GetPhysicalDeviceImageFormatProperties2,
	CreateDevice, GetDeviceProcAddr fn
}

type deviceAPI struct {
	GetDeviceQueue, CreateImage, DestroyImage, GetImageMemoryRequirements,
	CreateBuffer, DestroyBuffer, GetBufferMemoryRequirements,
	AllocateMemory, FreeMemory, BindImageMemory, BindBufferMemory, MapMemory,
	CreateImageView, DestroyImageView, CreateShaderModule,
	CreateDescriptorSetLayout, CreatePipelineLayout, CreateGraphicsPipelines,
	CreateCommandPool, AllocateCommandBuffers, FreeCommandBuffers,
	CreateFence, DestroyFence, ResetFences, WaitForFences,
	CreateSemaphore, DestroySemaphore, BeginCommandBuffer, EndCommandBuffer, ResetCommandBuffer,
	CmdPipelineBarrier, CmdCopyBufferToImage, CmdCopyImageToBuffer, CmdCopyImage,
	CmdBeginRendering, CmdEndRendering, CmdBindPipeline, CmdSetViewport,
	CmdSetScissor, CmdPushConstants, CmdDraw, QueueSubmit,
	CreateSampler, DestroyShaderModule, DestroyPipeline,
	CreatePipelineCache, GetPipelineCacheData, DestroyPipelineCache,
	CreateQueryPool, DestroyQueryPool, GetQueryPoolResults, CmdResetQueryPool, CmdWriteTimestamp,
	CmdBeginQuery, CmdEndQuery,

	CmdPushDescriptorSetKHR, GetSemaphoreFdKHR, GetImageSubresourceLayout,
	GetMemoryFdKHR, GetMemoryFdPropertiesKHR, GetImageDrmFormatModifierPropertiesEXT fn
}

// functions sets every field of the struct at api with get, whose
// argument is the C name.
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

func names(api any) []string {
	t := reflect.TypeOf(api)
	s := make([]string, t.NumField())
	for i := range s {
		s[i] = "vk" + t.Field(i).Name
	}
	return s
}

// Numbers from vulkan_core.h.
const (
	version13 = 1<<22 | 3<<12

	typeDiscrete, typeIntegrated, typeCPU = 2, 1, 4

	formatR8, formatRG8, formatBGRA8, formatR16, formatRG16, formatRGBA16F = 9, 16, 44, 70, 77, 97

	usageTransferSrc, usageTransferDst, usageSampled, usageColor = 1, 2, 4, 16

	bufferTransferSrc, bufferTransferDst, bufferUniform, bufferStorage = 1, 2, 0x10, 0x20

	memoryDeviceLocal, memoryHostVisible, memoryHostCoherent, memoryHostCached = 1, 2, 4, 8

	stageTop, stageVertex, stageFragment, stageColorOutput, stageTransfer, stageHost, stageBottom = 1, 8, 0x80, 0x400, 0x1000, 0x4000, 0x2000

	accessShaderRead, accessColorRead, accessColorWrite     = 0x20, 0x80, 0x100
	accessTransferRead, accessTransferWrite, accessHostRead = 0x800, 0x1000, 0x2000

	layoutUndefined, layoutGeneral, layoutColor, layoutShaderRead, layoutTransferSrc, layoutTransferDst = 0, 1, 2, 5, 6, 7

	descriptorSamplerImage, descriptorSampledImage, descriptorUniformBuffer, descriptorStorageBuffer = 1, 2, 6, 7

	shaderVertex, shaderFragment = 1, 16

	aspectColor    = 1
	familyIgnored  = 1<<32 - 1
	familyForeign  = 1<<32 - 3
	familyExternal = 1<<32 - 2
	opaqueFD       = 1     // VK_EXTERNAL_MEMORY_HANDLE_TYPE_OPAQUE_FD_BIT
	dmaBuf         = 0x200 // VK_EXTERNAL_MEMORY_HANDLE_TYPE_DMA_BUF_BIT_EXT
	tilingModifier = 1000158000
	syncFD         = 0x10 // VK_EXTERNAL_SEMAPHORE_HANDLE_TYPE_SYNC_FD_BIT
	exportable     = 1    // VK_EXTERNAL_SEMAPHORE_FEATURE_EXPORTABLE_BIT
	pushDescriptor = 1    // VK_DESCRIPTOR_SET_LAYOUT_CREATE_PUSH_DESCRIPTOR_BIT_KHR
	resultTimeout  = 2
)

var wholeImage = imageSubresourceRange{AspectMask: aspectColor, LevelCount: 1, LayerCount: 1}
