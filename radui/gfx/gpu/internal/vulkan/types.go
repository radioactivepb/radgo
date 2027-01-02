//go:build linux && (amd64 || arm64)

package vulkan

import "git.radon.win/radon/radgo/internal/chelper"

// Vulkan's structs, with the field names of vulkan_core.h in upper case.
// A test compares their layout with the header. Handles and pointers are
// 64-bit numbers.

type ptr = chelper.Ptr

type (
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
	// physicalDeviceProperties is VkPhysicalDeviceProperties with the
	// limits that are used here.
	physicalDeviceProperties struct {
		ApiVersion        uint32
		DriverVersion     uint32
		VendorID          uint32
		DeviceID          uint32
		DeviceType        uint32
		DeviceName        [256]byte
		PipelineCacheUUID [16]byte
		Limits            physicalDeviceLimits
		SparseProperties  [5]uint32
	}
	physicalDeviceLimits struct {
		MaxImageDimension1D   uint32
		MaxImageDimension2D   uint32
		_                     [5]uint32
		MaxStorageBufferRange uint32
		_                     [49]uint64
		TimestampPeriod       float32
		_                     [19]uint32
	}
	physicalDeviceDriverProperties struct {
		SType              uint32
		PNext              ptr
		DriverID           uint32
		DriverName         [256]byte
		DriverInfo         [256]byte
		ConformanceVersion [4]byte
	}
	physicalDeviceProperties2 struct {
		SType      uint32
		PNext      ptr
		Properties physicalDeviceProperties
	}
	physicalDeviceDrmPropertiesEXT struct {
		SType        uint32
		PNext        ptr
		HasPrimary   uint32
		HasRender    uint32
		PrimaryMajor int64
		PrimaryMinor int64
		RenderMajor  int64
		RenderMinor  int64
	}
	physicalDeviceFeatures struct {
		RobustBufferAccess  uint32
		FullDrawIndexUint32 uint32
		ImageCubeArray      uint32
		IndependentBlend    uint32
		GeometryShader      uint32
		TessellationShader  uint32
		SampleRateShading   uint32
		DualSrcBlend        uint32
		_                   [15]uint32

		OcclusionQueryPrecise uint32
		_                     [31]uint32
	}
	physicalDeviceFeatures2 struct {
		SType    uint32
		PNext    ptr
		Features physicalDeviceFeatures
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
		TextureCompressionASTC_HDR                         uint32
		ShaderZeroInitializeWorkgroupMemory                uint32
		DynamicRendering                                   uint32
		ShaderIntegerDotProduct                            uint32
		Maintenance4                                       uint32
	}
	queueFamilyProperties struct {
		QueueFlags                  uint32
		QueueCount                  uint32
		TimestampValidBits          uint32
		MinImageTransferGranularity [3]uint32
	}
	memoryType struct {
		PropertyFlags uint32
		HeapIndex     uint32
	}
	memoryHeap struct {
		Size  uint64
		Flags uint32
		_     uint32
	}
	physicalDeviceMemoryProperties struct {
		MemoryTypeCount uint32
		MemoryTypes     [32]memoryType
		MemoryHeapCount uint32
		MemoryHeaps     [16]memoryHeap
	}
	physicalDeviceExternalSemaphoreInfo struct {
		SType      uint32
		PNext      ptr
		HandleType uint32
	}
	externalSemaphoreProperties struct {
		SType                         uint32
		PNext                         ptr
		ExportFromImportedHandleTypes uint32
		CompatibleHandleTypes         uint32
		ExternalSemaphoreFeatures     uint32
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
		Extent                [3]uint32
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
	memoryDedicatedAllocateInfo struct {
		SType  uint32
		PNext  ptr
		Image  uint64
		Buffer uint64
	}
	imageSubresourceRange struct {
		AspectMask     uint32
		BaseMipLevel   uint32
		LevelCount     uint32
		BaseArrayLayer uint32
		LayerCount     uint32
	}
	imageViewCreateInfo struct {
		SType            uint32
		PNext            ptr
		Flags            uint32
		Image            uint64
		ViewType         uint32
		Format           uint32
		Components       [4]uint32
		SubresourceRange imageSubresourceRange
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
	samplerCreateInfo struct {
		SType                   uint32
		PNext                   ptr
		Flags                   uint32
		MagFilter               uint32
		MinFilter               uint32
		MipmapMode              uint32
		AddressModeU            uint32
		AddressModeV            uint32
		AddressModeW            uint32
		MipLodBias              float32
		AnisotropyEnable        uint32
		MaxAnisotropy           float32
		CompareEnable           uint32
		CompareOp               uint32
		MinLod                  float32
		MaxLod                  float32
		BorderColor             uint32
		UnnormalizedCoordinates uint32
	}
	queryPoolCreateInfo struct {
		SType              uint32
		PNext              ptr
		Flags              uint32
		QueryType          uint32
		QueryCount         uint32
		PipelineStatistics uint32
	}
	pipelineCacheCreateInfo struct {
		SType           uint32
		PNext           ptr
		Flags           uint32
		InitialDataSize uint64
		PInitialData    ptr
	}
	shaderModuleCreateInfo struct {
		SType    uint32
		PNext    ptr
		Flags    uint32
		CodeSize uint64
		PCode    ptr
	}
	descriptorSetLayoutBinding struct {
		Binding            uint32
		DescriptorType     uint32
		DescriptorCount    uint32
		StageFlags         uint32
		PImmutableSamplers ptr
	}
	descriptorSetLayoutCreateInfo struct {
		SType        uint32
		PNext        ptr
		Flags        uint32
		BindingCount uint32
		PBindings    ptr
	}
	pushConstantRange struct {
		StageFlags uint32
		Offset     uint32
		Size       uint32
	}
	pipelineLayoutCreateInfo struct {
		SType                  uint32
		PNext                  ptr
		Flags                  uint32
		SetLayoutCount         uint32
		PSetLayouts            ptr
		PushConstantRangeCount uint32
		PPushConstantRanges    ptr
	}
	pipelineShaderStageCreateInfo struct {
		SType               uint32
		PNext               ptr
		Flags               uint32
		Stage               uint32
		Module              uint64
		PName               ptr
		PSpecializationInfo ptr
	}
	pipelineVertexInputStateCreateInfo struct {
		SType                           uint32
		PNext                           ptr
		Flags                           uint32
		VertexBindingDescriptionCount   uint32
		PVertexBindingDescriptions      ptr
		VertexAttributeDescriptionCount uint32
		PVertexAttributeDescriptions    ptr
	}
	pipelineInputAssemblyStateCreateInfo struct {
		SType                  uint32
		PNext                  ptr
		Flags                  uint32
		Topology               uint32
		PrimitiveRestartEnable uint32
	}
	pipelineViewportStateCreateInfo struct {
		SType         uint32
		PNext         ptr
		Flags         uint32
		ViewportCount uint32
		PViewports    ptr
		ScissorCount  uint32
		PScissors     ptr
	}
	pipelineRasterizationStateCreateInfo struct {
		SType                   uint32
		PNext                   ptr
		Flags                   uint32
		DepthClampEnable        uint32
		RasterizerDiscardEnable uint32
		PolygonMode             uint32
		CullMode                uint32
		FrontFace               uint32
		DepthBiasEnable         uint32
		DepthBiasConstantFactor float32
		DepthBiasClamp          float32
		DepthBiasSlopeFactor    float32
		LineWidth               float32
	}
	pipelineMultisampleStateCreateInfo struct {
		SType                 uint32
		PNext                 ptr
		Flags                 uint32
		RasterizationSamples  uint32
		SampleShadingEnable   uint32
		MinSampleShading      float32
		PSampleMask           ptr
		AlphaToCoverageEnable uint32
		AlphaToOneEnable      uint32
	}
	pipelineColorBlendAttachmentState struct {
		BlendEnable         uint32
		SrcColorBlendFactor uint32
		DstColorBlendFactor uint32
		ColorBlendOp        uint32
		SrcAlphaBlendFactor uint32
		DstAlphaBlendFactor uint32
		AlphaBlendOp        uint32
		ColorWriteMask      uint32
	}
	pipelineColorBlendStateCreateInfo struct {
		SType           uint32
		PNext           ptr
		Flags           uint32
		LogicOpEnable   uint32
		LogicOp         uint32
		AttachmentCount uint32
		PAttachments    ptr
		BlendConstants  [4]float32
	}
	pipelineDynamicStateCreateInfo struct {
		SType             uint32
		PNext             ptr
		Flags             uint32
		DynamicStateCount uint32
		PDynamicStates    ptr
	}
	pipelineRenderingCreateInfo struct {
		SType                   uint32
		PNext                   ptr
		ViewMask                uint32
		ColorAttachmentCount    uint32
		PColorAttachmentFormats ptr
		DepthAttachmentFormat   uint32
		StencilAttachmentFormat uint32
	}
	graphicsPipelineCreateInfo struct {
		SType               uint32
		PNext               ptr
		Flags               uint32
		StageCount          uint32
		PStages             ptr
		PVertexInputState   ptr
		PInputAssemblyState ptr
		PTessellationState  ptr
		PViewportState      ptr
		PRasterizationState ptr
		PMultisampleState   ptr
		PDepthStencilState  ptr
		PColorBlendState    ptr
		PDynamicState       ptr
		Layout              uint64
		RenderPass          uint64
		Subpass             uint32
		BasePipelineHandle  uint64
		BasePipelineIndex   int32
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
	fenceCreateInfo struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	semaphoreCreateInfo struct {
		SType uint32
		PNext ptr
		Flags uint32
	}
	exportSemaphoreCreateInfo struct {
		SType       uint32
		PNext       ptr
		HandleTypes uint32
	}
	semaphoreGetFdInfoKHR struct {
		SType      uint32
		PNext      ptr
		Semaphore  uint64
		HandleType uint32
	}
	imageMemoryBarrier struct {
		SType               uint32
		PNext               ptr
		SrcAccessMask       uint32
		DstAccessMask       uint32
		OldLayout           uint32
		NewLayout           uint32
		SrcQueueFamilyIndex uint32
		DstQueueFamilyIndex uint32
		Image               uint64
		SubresourceRange    imageSubresourceRange
	}
	memoryBarrier struct {
		SType         uint32
		PNext         ptr
		SrcAccessMask uint32
		DstAccessMask uint32
	}
	imageSubresourceLayers struct {
		AspectMask     uint32
		MipLevel       uint32
		BaseArrayLayer uint32
		LayerCount     uint32
	}
	bufferImageCopy struct {
		BufferOffset      uint64
		BufferRowLength   uint32
		BufferImageHeight uint32
		ImageSubresource  imageSubresourceLayers
		ImageOffset       [3]int32
		ImageExtent       [3]uint32
	}
	imageCopy struct {
		SrcSubresource imageSubresourceLayers
		SrcOffset      [3]int32
		DstSubresource imageSubresourceLayers
		DstOffset      [3]int32
		Extent         [3]uint32
	}
	renderingAttachmentInfo struct {
		SType              uint32
		PNext              ptr
		ImageView          uint64
		ImageLayout        uint32
		ResolveMode        uint32
		ResolveImageView   uint64
		ResolveImageLayout uint32
		LoadOp             uint32
		StoreOp            uint32
		ClearValue         [4]float32
	}
	renderingInfo struct {
		SType                uint32
		PNext                ptr
		Flags                uint32
		RenderArea           rect2D
		LayerCount           uint32
		ViewMask             uint32
		ColorAttachmentCount uint32
		PColorAttachments    ptr
		PDepthAttachment     ptr
		PStencilAttachment   ptr
	}
	rect2D struct {
		X, Y          int32
		Width, Height uint32
	}
	viewport struct {
		X, Y, Width, Height, MinDepth, MaxDepth float32
	}
	descriptorImageInfo struct {
		Sampler     uint64
		ImageView   uint64
		ImageLayout uint32
	}
	descriptorBufferInfo struct {
		Buffer uint64
		Offset uint64
		Range  uint64
	}
	writeDescriptorSet struct {
		SType            uint32
		PNext            ptr
		DstSet           uint64
		DstBinding       uint32
		DstArrayElement  uint32
		DescriptorCount  uint32
		DescriptorType   uint32
		PImageInfo       ptr
		PBufferInfo      ptr
		PTexelBufferView ptr
	}
	submitInfo struct {
		SType                uint32
		PNext                ptr
		WaitSemaphoreCount   uint32
		PWaitSemaphores      ptr
		PWaitDstStageMask    ptr
		CommandBufferCount   uint32
		PCommandBuffers      ptr
		SignalSemaphoreCount uint32
		PSignalSemaphores    ptr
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
	importMemoryFdInfoKHR struct {
		SType      uint32
		PNext      ptr
		HandleType uint32
		Fd         int32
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
	memoryGetFdInfoKHR struct {
		SType      uint32
		PNext      ptr
		Memory     uint64
		HandleType uint32
	}
	imageDrmFormatModifierListCreateInfoEXT struct {
		SType                  uint32
		PNext                  ptr
		DrmFormatModifierCount uint32
		PDrmFormatModifiers    ptr
	}
	imageDrmFormatModifierExplicitCreateInfoEXT struct {
		SType                       uint32
		PNext                       ptr
		DrmFormatModifier           uint64
		DrmFormatModifierPlaneCount uint32
		PPlaneLayouts               ptr
	}
	memoryFdPropertiesKHR struct {
		SType          uint32
		PNext          ptr
		MemoryTypeBits uint32
	}
	drmFormatModifierPropertiesListEXT struct {
		SType                        uint32
		PNext                        ptr
		DrmFormatModifierCount       uint32
		PDrmFormatModifierProperties ptr
	}
	drmFormatModifierPropertiesEXT struct {
		DrmFormatModifier               uint64
		DrmFormatModifierPlaneCount     uint32
		DrmFormatModifierTilingFeatures uint32
	}
	formatProperties2 struct {
		SType            uint32
		PNext            ptr
		FormatProperties [3]uint32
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
	physicalDeviceImageDrmFormatModifierInfoEXT struct {
		SType                 uint32
		PNext                 ptr
		DrmFormatModifier     uint64
		SharingMode           uint32
		QueueFamilyIndexCount uint32
		PQueueFamilyIndices   ptr
	}
	imageFormatProperties struct {
		MaxExtent       [3]uint32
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
	imageDrmFormatModifierPropertiesEXT struct {
		SType             uint32
		PNext             ptr
		DrmFormatModifier uint64
	}
	imageSubresource struct {
		AspectMask uint32
		MipLevel   uint32
		ArrayLayer uint32
	}
	subresourceLayout struct {
		Offset     uint64
		Size       uint64
		RowPitch   uint64
		ArrayPitch uint64
		DepthPitch uint64
	}
)
