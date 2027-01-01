//go:build linux && (amd64 || arm64)

package vkvideo

import "git.radon.win/radon/radgo/internal/chelper"

// Vulkan's structs, with the field names of vulkan_core.h written the Go way.
// A test compares their layout with the headers. Handles and pointers are
// 64-bit numbers, flags are uint32.

type ptr = chelper.Ptr

type (
	extent2D        struct{ Width, Height uint32 }
	offset2D        struct{ X, Y int32 }
	extent3D        struct{ Width, Height, Depth uint32 }
	offset3D        struct{ X, Y, Z int32 }
	applicationInfo struct {
		SType              uint32
		PNext              ptr
		PApplicationName   ptr
		ApplicationVersion uint32
		PEngineName        ptr
		EngineVersion      uint32
		ApiVersion         uint32
	}
	instanceCreateInfo struct {
		SType                   uint32
		PNext                   ptr
		Flags                   uint32
		PApplicationInfo        ptr
		EnabledLayerCount       uint32
		PpEnabledLayerNames     ptr
		EnabledExtensionCount   uint32
		PpEnabledExtensionNames ptr
	}
	extensionProperties struct {
		ExtensionName [256]byte
		SpecVersion   uint32
	}
	// physicalDeviceProperties leaves out the limits and what follows them.
	physicalDeviceProperties struct {
		ApiVersion        uint32
		DriverVersion     uint32
		VendorID          uint32
		DeviceID          uint32
		DeviceType        uint32
		DeviceName        [256]byte
		PipelineCacheUUID [16]byte
		_                 [66]uint64
	}
	physicalDeviceProperties2 struct {
		SType      uint32
		PNext      ptr
		Properties physicalDeviceProperties
	}
	physicalDeviceDriverProperties struct {
		SType              uint32
		PNext              ptr
		DriverID           uint32
		DriverName         [256]byte
		DriverInfo         [256]byte
		ConformanceVersion conformanceVersion
	}
	physicalDeviceVulkan12Features struct {
		SType                                              uint32
		PNext                                              ptr
		SamplerMirrorClampToEdge                           uint32
		DrawIndirectCount                                  uint32
		StorageBuffer8BitAccess                            uint32
		UniformAndStorageBuffer8BitAccess                  uint32
		StoragePushConstant8                               uint32
		ShaderBufferInt64Atomics                           uint32
		ShaderSharedInt64Atomics                           uint32
		ShaderFloat16                                      uint32
		ShaderInt8                                         uint32
		DescriptorIndexing                                 uint32
		ShaderInputAttachmentArrayDynamicIndexing          uint32
		ShaderUniformTexelBufferArrayDynamicIndexing       uint32
		ShaderStorageTexelBufferArrayDynamicIndexing       uint32
		ShaderUniformBufferArrayNonUniformIndexing         uint32
		ShaderSampledImageArrayNonUniformIndexing          uint32
		ShaderStorageBufferArrayNonUniformIndexing         uint32
		ShaderStorageImageArrayNonUniformIndexing          uint32
		ShaderInputAttachmentArrayNonUniformIndexing       uint32
		ShaderUniformTexelBufferArrayNonUniformIndexing    uint32
		ShaderStorageTexelBufferArrayNonUniformIndexing    uint32
		DescriptorBindingUniformBufferUpdateAfterBind      uint32
		DescriptorBindingSampledImageUpdateAfterBind       uint32
		DescriptorBindingStorageImageUpdateAfterBind       uint32
		DescriptorBindingStorageBufferUpdateAfterBind      uint32
		DescriptorBindingUniformTexelBufferUpdateAfterBind uint32
		DescriptorBindingStorageTexelBufferUpdateAfterBind uint32
		DescriptorBindingUpdateUnusedWhilePending          uint32
		DescriptorBindingPartiallyBound                    uint32
		DescriptorBindingVariableDescriptorCount           uint32
		RuntimeDescriptorArray                             uint32
		SamplerFilterMinmax                                uint32
		ScalarBlockLayout                                  uint32
		ImagelessFramebuffer                               uint32
		UniformBufferStandardLayout                        uint32
		ShaderSubgroupExtendedTypes                        uint32
		SeparateDepthStencilLayouts                        uint32
		HostQueryReset                                     uint32
		TimelineSemaphore                                  uint32
		BufferDeviceAddress                                uint32
		BufferDeviceAddressCaptureReplay                   uint32
		BufferDeviceAddressMultiDevice                     uint32
		VulkanMemoryModel                                  uint32
		VulkanMemoryModelDeviceScope                       uint32
		VulkanMemoryModelAvailabilityVisibilityChains      uint32
		ShaderOutputViewportIndex                          uint32
		ShaderOutputLayer                                  uint32
		SubgroupBroadcastDynamicId                         uint32
	}
	physicalDeviceVulkan13Features struct {
		SType                                              uint32
		PNext                                              ptr
		RobustImageAccess                                  uint32
		InlineUniformBlock                                 uint32
		DescriptorBindingInlineUniformBlockUpdateAfterBind uint32
		PipelineCreationCacheControl                       uint32
		PrivateData                                        uint32
		ShaderDemoteToHelperInvocation                     uint32
		ShaderTerminateInvocation                          uint32
		SubgroupSizeControl                                uint32
		ComputeFullSubgroups                               uint32
		Synchronization2                                   uint32
		TextureCompressionASTCHDR                          uint32
		ShaderZeroInitializeWorkgroupMemory                uint32
		DynamicRendering                                   uint32
		ShaderIntegerDotProduct                            uint32
		Maintenance4                                       uint32
	}
	physicalDeviceVideoDecodeVP9Features struct {
		SType          uint32
		PNext          ptr
		VideoDecodeVP9 uint32
	}
	queueFamilyProperties2 struct {
		SType                 uint32
		PNext                 ptr
		QueueFamilyProperties queueFamilyProperties
	}
	queueFamilyVideoProperties struct {
		SType                uint32
		PNext                ptr
		VideoCodecOperations uint32
	}
	queueFamilyQueryResultStatusProperties struct {
		SType                    uint32
		PNext                    ptr
		QueryResultStatusSupport uint32
	}
	physicalDeviceMemoryProperties struct {
		MemoryTypeCount uint32
		MemoryTypes     [32]memoryType
		MemoryHeapCount uint32
		MemoryHeaps     [16]memoryHeap
	}
	physicalDeviceExternalMemoryHostPropertiesEXT struct {
		SType                           uint32
		PNext                           ptr
		MinImportedHostPointerAlignment uint64
	}
	memoryHostPointerPropertiesEXT struct {
		SType          uint32
		PNext          ptr
		MemoryTypeBits uint32
	}
	importMemoryHostPointerInfoEXT struct {
		SType        uint32
		PNext        ptr
		HandleType   uint32
		PHostPointer ptr
	}
	externalMemoryBufferCreateInfo struct {
		SType       uint32
		PNext       ptr
		HandleTypes uint32
	}
	externalMemoryImageCreateInfo struct {
		SType       uint32
		PNext       ptr
		HandleTypes uint32
	}
	exportMemoryAllocateInfo struct {
		SType       uint32
		PNext       ptr
		HandleTypes uint32
	}
	memoryDedicatedAllocateInfo struct {
		SType  uint32
		PNext  ptr
		Image  uint64
		Buffer uint64
	}
	memoryGetFdInfo struct {
		SType      uint32
		PNext      ptr
		Memory     uint64
		HandleType uint32
	}
	physicalDeviceIDProperties struct {
		SType           uint32
		PNext           ptr
		DeviceUUID      [16]byte
		DriverUUID      [16]byte
		DeviceLUID      [8]byte
		DeviceNodeMask  uint32
		DeviceLUIDValid uint32
	}
	physicalDeviceImageFormatInfo2 struct {
		SType  uint32
		PNext  ptr
		Format uint32
		Type   uint32
		Tiling uint32
		Usage  uint32
		Flags  uint32
	}
	physicalDeviceExternalImageFormatInfo struct {
		SType      uint32
		PNext      ptr
		HandleType uint32
	}
	imageFormatProperties struct {
		MaxExtent       extent3D
		MaxMipLevels    uint32
		MaxArrayLayers  uint32
		SampleCounts    uint32
		MaxResourceSize uint64
	}
	imageFormatProperties2 struct {
		SType                 uint32
		PNext                 ptr
		ImageFormatProperties imageFormatProperties
	}
	externalMemoryProperties struct {
		ExternalMemoryFeatures        uint32
		ExportFromImportedHandleTypes uint32
		CompatibleHandleTypes         uint32
	}
	externalImageFormatProperties struct {
		SType                    uint32
		PNext                    ptr
		ExternalMemoryProperties externalMemoryProperties
	}
	imageCopy struct {
		SrcSubresource imageSubresourceLayers
		SrcOffset      offset3D
		DstSubresource imageSubresourceLayers
		DstOffset      offset3D
		Extent         extent3D
	}
	deviceQueueCreateInfo struct {
		SType            uint32
		PNext            ptr
		Flags            uint32
		QueueFamilyIndex uint32
		QueueCount       uint32
		PQueuePriorities ptr
	}
	deviceCreateInfo struct {
		SType                   uint32
		PNext                   ptr
		Flags                   uint32
		QueueCreateInfoCount    uint32
		PQueueCreateInfos       ptr
		EnabledLayerCount       uint32
		PpEnabledLayerNames     ptr
		EnabledExtensionCount   uint32
		PpEnabledExtensionNames ptr
		PEnabledFeatures        ptr
	}
	imageCreateInfo struct {
		SType                 uint32
		PNext                 ptr
		Flags                 uint32
		ImageType             uint32
		Format                uint32
		Extent                extent3D
		MipLevels             uint32
		ArrayLayers           uint32
		Samples               uint32
		Tiling                uint32
		Usage                 uint32
		SharingMode           uint32
		QueueFamilyIndexCount uint32
		PQueueFamilyIndices   ptr
		InitialLayout         uint32
	}
	imageViewCreateInfo struct {
		SType            uint32
		PNext            ptr
		Flags            uint32
		Image            uint64
		ViewType         uint32
		Format           uint32
		Components       componentMapping
		SubresourceRange imageSubresourceRange
	}
	memoryRequirements struct {
		Size           uint64
		Alignment      uint64
		MemoryTypeBits uint32
	}
	memoryAllocateInfo struct {
		SType           uint32
		PNext           ptr
		AllocationSize  uint64
		MemoryTypeIndex uint32
	}
	bufferCreateInfo struct {
		SType                 uint32
		PNext                 ptr
		Flags                 uint32
		Size                  uint64
		Usage                 uint32
		SharingMode           uint32
		QueueFamilyIndexCount uint32
		PQueueFamilyIndices   ptr
	}
	commandPoolCreateInfo struct {
		SType            uint32
		PNext            ptr
		Flags            uint32
		QueueFamilyIndex uint32
	}
	commandBufferAllocateInfo struct {
		SType              uint32
		PNext              ptr
		CommandPool        uint64
		Level              uint32
		CommandBufferCount uint32
	}
	commandBufferBeginInfo struct {
		SType            uint32
		PNext            ptr
		Flags            uint32
		PInheritanceInfo ptr
	}
	semaphoreCreateInfo struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	semaphoreTypeCreateInfo struct {
		SType         uint32
		PNext         ptr
		SemaphoreType uint32
		InitialValue  uint64
	}
	semaphoreWaitInfo struct {
		SType          uint32
		PNext          ptr
		Flags          uint32
		SemaphoreCount uint32
		PSemaphores    ptr
		PValues        ptr
	}
	queryPoolCreateInfo struct {
		SType              uint32
		PNext              ptr
		Flags              uint32
		QueryType          uint32
		QueryCount         uint32
		PipelineStatistics uint32
	}
	imageMemoryBarrier2 struct {
		SType               uint32
		PNext               ptr
		SrcStageMask        uint64
		SrcAccessMask       uint64
		DstStageMask        uint64
		DstAccessMask       uint64
		OldLayout           uint32
		NewLayout           uint32
		SrcQueueFamilyIndex uint32
		DstQueueFamilyIndex uint32
		Image               uint64
		SubresourceRange    imageSubresourceRange
	}
	memoryBarrier2 struct {
		SType         uint32
		PNext         ptr
		SrcStageMask  uint64
		SrcAccessMask uint64
		DstStageMask  uint64
		DstAccessMask uint64
	}
	dependencyInfo struct {
		SType                    uint32
		PNext                    ptr
		DependencyFlags          uint32
		MemoryBarrierCount       uint32
		PMemoryBarriers          ptr
		BufferMemoryBarrierCount uint32
		PBufferMemoryBarriers    ptr
		ImageMemoryBarrierCount  uint32
		PImageMemoryBarriers     ptr
	}
	bufferImageCopy struct {
		BufferOffset      uint64
		BufferRowLength   uint32
		BufferImageHeight uint32
		ImageSubresource  imageSubresourceLayers
		ImageOffset       offset3D
		ImageExtent       extent3D
	}
	semaphoreSubmitInfo struct {
		SType       uint32
		PNext       ptr
		Semaphore   uint64
		Value       uint64
		StageMask   uint64
		DeviceIndex uint32
	}
	commandBufferSubmitInfo struct {
		SType         uint32
		PNext         ptr
		CommandBuffer uint64
		DeviceMask    uint32
	}
	submitInfo2 struct {
		SType                    uint32
		PNext                    ptr
		Flags                    uint32
		WaitSemaphoreInfoCount   uint32
		PWaitSemaphoreInfos      ptr
		CommandBufferInfoCount   uint32
		PCommandBufferInfos      ptr
		SignalSemaphoreInfoCount uint32
		PSignalSemaphoreInfos    ptr
	}
	conformanceVersion struct {
		Major    uint8
		Minor    uint8
		Subminor uint8
		Patch    uint8
	}
	queueFamilyProperties struct {
		QueueFlags                  uint32
		QueueCount                  uint32
		TimestampValidBits          uint32
		MinImageTransferGranularity extent3D
	}
	memoryType struct {
		PropertyFlags uint32
		HeapIndex     uint32
	}
	memoryHeap struct {
		Size  uint64
		Flags uint32
	}
	componentMapping struct {
		R uint32
		G uint32
		B uint32
		A uint32
	}
	imageSubresourceRange struct {
		AspectMask     uint32
		BaseMipLevel   uint32
		LevelCount     uint32
		BaseArrayLayer uint32
		LayerCount     uint32
	}
	imageSubresourceLayers struct {
		AspectMask     uint32
		MipLevel       uint32
		BaseArrayLayer uint32
		LayerCount     uint32
	}
)

// Of VK_KHR_video_queue and VK_KHR_video_decode_queue.
type (
	videoProfileInfo struct {
		SType               uint32
		PNext               ptr
		VideoCodecOperation uint32
		ChromaSubsampling   uint32
		LumaBitDepth        uint32
		ChromaBitDepth      uint32
	}
	videoProfileListInfo struct {
		SType        uint32
		PNext        ptr
		ProfileCount uint32
		PProfiles    ptr
	}
	videoCapabilities struct {
		SType                             uint32
		PNext                             ptr
		Flags                             uint32
		MinBitstreamBufferOffsetAlignment uint64
		MinBitstreamBufferSizeAlignment   uint64
		PictureAccessGranularity          extent2D
		MinCodedExtent                    extent2D
		MaxCodedExtent                    extent2D
		MaxDpbSlots                       uint32
		MaxActiveReferencePictures        uint32
		StdHeaderVersion                  extensionProperties
	}
	videoDecodeCapabilities struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	physicalDeviceVideoFormatInfo struct {
		SType      uint32
		PNext      ptr
		ImageUsage uint32
	}
	videoFormatProperties struct {
		SType            uint32
		PNext            ptr
		Format           uint32
		ComponentMapping componentMapping
		ImageCreateFlags uint32
		ImageType        uint32
		ImageTiling      uint32
		ImageUsageFlags  uint32
	}
	videoPictureResourceInfo struct {
		SType            uint32
		PNext            ptr
		CodedOffset      offset2D
		CodedExtent      extent2D
		BaseArrayLayer   uint32
		ImageViewBinding uint64
	}
	videoReferenceSlotInfo struct {
		SType            uint32
		PNext            ptr
		SlotIndex        int32
		PPictureResource ptr
	}
	videoSessionMemoryRequirements struct {
		SType              uint32
		PNext              ptr
		MemoryBindIndex    uint32
		MemoryRequirements memoryRequirements
	}
	bindVideoSessionMemoryInfo struct {
		SType           uint32
		PNext           ptr
		MemoryBindIndex uint32
		Memory          uint64
		MemoryOffset    uint64
		MemorySize      uint64
	}
	videoSessionCreateInfo struct {
		SType                      uint32
		PNext                      ptr
		QueueFamilyIndex           uint32
		Flags                      uint32
		PVideoProfile              ptr
		PictureFormat              uint32
		MaxCodedExtent             extent2D
		ReferencePictureFormat     uint32
		MaxDpbSlots                uint32
		MaxActiveReferencePictures uint32
		PStdHeaderVersion          ptr
	}
	videoSessionParametersCreateInfo struct {
		SType                          uint32
		PNext                          ptr
		Flags                          uint32
		VideoSessionParametersTemplate uint64
		VideoSession                   uint64
	}
	videoBeginCodingInfo struct {
		SType                  uint32
		PNext                  ptr
		Flags                  uint32
		VideoSession           uint64
		VideoSessionParameters uint64
		ReferenceSlotCount     uint32
		PReferenceSlots        ptr
	}
	videoEndCodingInfo struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	videoCodingControlInfo struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	videoDecodeInfo struct {
		SType               uint32
		PNext               ptr
		Flags               uint32
		SrcBuffer           uint64
		SrcBufferOffset     uint64
		SrcBufferRange      uint64
		DstPictureResource  videoPictureResourceInfo
		PSetupReferenceSlot ptr
		ReferenceSlotCount  uint32
		PReferenceSlots     ptr
	}
	videoDecodeUsageInfo struct {
		SType           uint32
		PNext           ptr
		VideoUsageHints uint32
	}
)
