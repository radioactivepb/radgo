// A Vulkan layer that gives a driver without a video unit one that only seems
// to decode: it knows the bitstream of each picture of the tests' clips by its
// hash, and copies the picture that ffmpeg made of it into the image. It also
// checks what a real driver relies on and may not say: the state of the slots,
// the layouts, the order of the calls and the numbers of the references. What
// is wrong goes to stderr as "fake: ...".
//
// The environment sets how it behaves:
//	VK_FAKE_DATA       the file with the pictures, see fake_test.go
//	VK_FAKE_TRANSFER   the decode queue can copy
//	VK_FAKE_CAPS       VkVideoDecodeCapabilityFlagsKHR, 1 if not set
//	VK_FAKE_ARRAY      the slots have to be layers of one image
//	VK_FAKE_FAIL       every how many pictures one fails
//	VK_FAKE_NOSTATUS   there are no status queries
//	VK_FAKE_HANG       the submission that the card never ends, from 1
//	VK_FAKE_LOST       the submission that says that the card is gone
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <vulkan/vulkan.h>
#include <vulkan/vk_layer.h>

#define LAYER "VK_LAYER_RADGO_fake_video"
#define EXPORT __attribute__((visibility("default")))
#define wrong(...) (fprintf(stderr, "fake: " __VA_ARGS__), fputc('\n', stderr), fflush(stderr))

#ifndef VK_KHR_video_decode_av1
#define VK_VIDEO_CODEC_OPERATION_DECODE_AV1_BIT_KHR 4
typedef struct {
	VkStructureType sType; const void *pNext; const void *pStdPictureInfo; int32_t referenceNameSlotIndices[7];
	uint32_t frameHeaderOffset, tileCount; const uint32_t *pTileOffsets, *pTileSizes;
} VkVideoDecodeAV1PictureInfoKHR;
typedef struct { VkStructureType sType; const void *pNext; const void *pStdReferenceInfo; } VkVideoDecodeAV1DpbSlotInfoKHR;
#endif
#ifndef VK_KHR_video_decode_vp9
#define VK_VIDEO_CODEC_OPERATION_DECODE_VP9_BIT_KHR 8
typedef struct {
	VkStructureType sType; const void *pNext; const void *pStdPictureInfo; int32_t referenceNameSlotIndices[3];
	uint32_t uncompressedHeaderOffset, compressedHeaderOffset, tilesOffset;
} VkVideoDecodeVP9PictureInfoKHR;
#endif

enum { videoFamily = 1, maxSlots = 17, maxImages = 512 };

static PFN_vkGetInstanceProcAddr nextInstance;
static PFN_vkGetDeviceProcAddr nextDevice;
static PFN_vkSetDeviceLoaderData setLoaderData;
static VkInstance instance;
static VkPhysicalDevice phys;
static VkDevice device;

#define DOWN(name) ((PFN_vk##name)nextDevice(device, "vk" #name))
#define DOWNI(name) ((PFN_vk##name)nextInstance(instance, "vk" #name))

static int option(const char *name, int none) {
	const char *s = getenv(name);
	return s && *s ? atoi(s) : none;
}

static const void *find(const void *chain, VkStructureType t) {
	for (const VkBaseInStructure *s = chain; s; s = s->pNext)
		if (s->sType == t) return s;
	return 0;
}

// drop takes a struct out of a chain. The app builds each chain anew, so it may
// be changed.
static void drop(const void **chain, VkStructureType t) {
	while (*chain) {
		const VkBaseInStructure *s = *chain;
		if (s->sType == t) *chain = s->pNext;
		else chain = (const void **)&s->pNext;
	}
}

// The pictures.

struct entry {
	uint64_t hash;
	uint32_t x, y, w, h; // where it is in the coded picture
	uint32_t bits, field; // field: 0 for both
	uint32_t missing, _;  // there is no picture for it, so it is grey
	uint64_t offset;      // in the file
};
static struct { uint64_t n, size; struct entry *e; } data;
static VkBuffer pictures;

static void loadPictures(void) {
	const char *name = getenv("VK_FAKE_DATA");
	FILE *f = name ? fopen(name, "rb") : 0;
	if (!f || fread(&data, 16, 1, f) != 1) { wrong("no data"); exit(1); }
	data.e = malloc(data.n * sizeof *data.e + 1);
	if (fread(data.e, sizeof *data.e, data.n, f) != data.n) { wrong("short data"); exit(1); }
	VkBufferCreateInfo c = {VK_STRUCTURE_TYPE_BUFFER_CREATE_INFO, .size = data.size + 4, .usage = VK_BUFFER_USAGE_TRANSFER_SRC_BIT};
	DOWN(CreateBuffer)(device, &c, 0, &pictures);
	VkMemoryRequirements r;
	DOWN(GetBufferMemoryRequirements)(device, pictures, &r);
	VkMemoryAllocateInfo a = {VK_STRUCTURE_TYPE_MEMORY_ALLOCATE_INFO, .allocationSize = r.size, .memoryTypeIndex = __builtin_ctz(r.memoryTypeBits)};
	VkDeviceMemory m;
	void *p = 0;
	if (DOWN(AllocateMemory)(device, &a, 0, &m) || DOWN(MapMemory)(device, m, 0, VK_WHOLE_SIZE, 0, &p) ||
		fread(p, 1, data.size, f) != data.size) { wrong("no room for the data"); exit(1); }
	DOWN(BindBufferMemory)(device, pictures, m, 0);
	fclose(f);
}

static uint64_t hash(const uint8_t *p, size_t n) {
	uint64_t h = 14695981039346656037ull;
	for (size_t i = 0; i < n; i++) h = (h ^ p[i]) * 1099511628211ull;
	return h;
}

// What the app made. One list serves all kinds, by handle.

struct object {
	uint64_t handle, memory;
	void *mapped;
	uint32_t family, layers, layout[maxSlots], usage; // of images
	uint32_t w, h;
	uint64_t image; // of views
};
static struct object objects[8192];
static struct object *object(uint64_t h) {
	struct object *free = 0;
	for (int i = 0; i < 8192; i++) {
		if (objects[i].handle == h) return &objects[i];
		if (!free && !objects[i].handle) free = &objects[i];
	}
	if (!free) { wrong("too many objects"); exit(1); }
	memset(free, 0, sizeof *free);
	free->handle = h;
	return free;
}
static void forget(uint64_t h) { if (h) object(h)->handle = 0; }

struct session {
	VkVideoCodecOperationFlagBitsKHR op;
	VkExtent2D max;
	uint32_t slots, refs;
	int reset, live;
	struct slot { int active, field; uint64_t view; uint32_t layer; int32_t poc[2]; } slot[maxSlots];
};
struct params { struct session *s; int live; };
struct queue { void *dispatch; VkQueue real; };
static struct queue videoQueue;

// The order of the queues. Vulkan's validation layer of 2024 doesn't follow
// timeline semaphores, so what goes over two queues is checked here. A clock
// says how many submissions of each queue are known to be done before.
struct clock { uint64_t n[2]; };
static struct clock queueClock[2], hostClock;
static struct { uint64_t semaphore, value; struct clock c; } raised[256];
static unsigned numRaised;
// What a command buffer does to layers of images; a barrier writes too.
static struct access { uint64_t cb, image; uint32_t layer; int writes; } todo[1024];
static int numTodo;
static struct { uint64_t image; uint32_t layer; int queue; uint64_t wrote, read[2]; } touched[1024];
static int numTouched;

static void uses(VkCommandBuffer c, uint64_t image, uint32_t layer, int writes) {
	if (numTodo == 1024) { wrong("too much at once"); return; }
	todo[numTodo++] = (struct access){(uint64_t)c, image, layer, writes};
}

static void join(struct clock *a, struct clock b) {
	for (int i = 0; i < 2; i++) if (b.n[i] > a->n[i]) a->n[i] = b.n[i];
}

static void reached(struct clock *a, uint64_t semaphore, uint64_t value) {
	for (int i = 0; i < 256; i++) if (raised[i].semaphore == semaphore && raised[i].value <= value) join(a, raised[i].c);
}

static void submitted(int q, const VkSubmitInfo2 *s) {
	struct clock *c = &queueClock[q];
	join(c, hostClock);
	for (uint32_t i = 0; i < s->waitSemaphoreInfoCount; i++) reached(c, (uint64_t)s->pWaitSemaphoreInfos[i].semaphore, s->pWaitSemaphoreInfos[i].value);
	c->n[q]++;
	int left = 0;
	for (int i = 0; i < numTodo; i++) {
		struct access a = todo[i];
		int mine = 0;
		for (uint32_t k = 0; k < s->commandBufferInfoCount; k++) mine |= a.cb == (uint64_t)s->pCommandBufferInfos[k].commandBuffer;
		if (!mine) { todo[left++] = a; continue; }
		int t = 0;
		while (t < numTouched && !(touched[t].image == a.image && touched[t].layer == a.layer)) t++;
		if (t == 1024) { wrong("too many layers"); return; }
		if (t == numTouched) numTouched++, memset(&touched[t], 0, sizeof *touched), touched[t].image = a.image, touched[t].layer = a.layer;
		int other = !q;
		if (touched[t].queue == other && touched[t].wrote > c->n[other]) wrong("queue %d uses a layer that queue %d still writes to", q, other);
		if (a.writes && touched[t].read[other] > c->n[other]) wrong("queue %d writes to a layer that queue %d still reads", q, other);
		if (a.writes) touched[t].queue = q, touched[t].wrote = c->n[q];
		else touched[t].read[q] = c->n[q];
	}
	numTodo = left;
	for (uint32_t i = 0; i < s->signalSemaphoreInfoCount; i++) {
		unsigned r = numRaised++ % 256;
		raised[r].semaphore = (uint64_t)s->pSignalSemaphoreInfos[i].semaphore, raised[r].value = s->pSignalSemaphoreInfos[i].value, raised[r].c = *c;
	}
}

// Only one command buffer is recorded at a time.
static struct {
	struct session *s;
	struct { int slot; uint64_t view; uint32_t layer; } bound[2 * maxSlots];
	int n, decoded, query;
} now;
static int32_t status[64];
static int queries;

// Instance level.

static VKAPI_ATTR VkResult VKAPI_CALL EnumeratePhysicalDevices_(VkInstance i, uint32_t *n, VkPhysicalDevice *d) {
	VkResult r = DOWNI(EnumeratePhysicalDevices)(i, n, d);
	if (d && *n) phys = d[0];
	return r;
}

static const char *extensions[] = {
	"VK_KHR_video_queue", "VK_KHR_video_decode_queue", "VK_KHR_video_decode_h264", "VK_KHR_video_decode_h265",
	"VK_KHR_video_decode_av1", "VK_KHR_video_decode_vp9",
};
enum { numExtensions = sizeof extensions / sizeof *extensions };

static VKAPI_ATTR VkResult VKAPI_CALL EnumerateDeviceExtensionProperties_(VkPhysicalDevice d, const char *layer, uint32_t *n, VkExtensionProperties *p) {
	if (layer) { *n = 0; return VK_SUCCESS; }
	uint32_t have = 0;
	DOWNI(EnumerateDeviceExtensionProperties)(d, 0, &have, 0);
	if (!p) { *n = have + numExtensions; return VK_SUCCESS; }
	if (*n < have + numExtensions) return VK_INCOMPLETE;
	DOWNI(EnumerateDeviceExtensionProperties)(d, 0, &have, p);
	for (int i = 0; i < numExtensions; i++) {
		memset(&p[have], 0, sizeof *p);
		strcpy(p[have].extensionName, extensions[i]);
		p[have++].specVersion = 1;
	}
	*n = have;
	return VK_SUCCESS;
}

static VKAPI_ATTR void VKAPI_CALL GetPhysicalDeviceQueueFamilyProperties2_(VkPhysicalDevice d, uint32_t *n, VkQueueFamilyProperties2 *p) {
	if (!p) { *n = 2; return; }
	uint32_t one = 1;
	DOWNI(GetPhysicalDeviceQueueFamilyProperties2)(d, &one, p);
	if (*n < 2) return;
	*n = 2;
	p[1].queueFamilyProperties = (VkQueueFamilyProperties){
		.queueFlags = VK_QUEUE_VIDEO_DECODE_BIT_KHR | (option("VK_FAKE_TRANSFER", 0) ? VK_QUEUE_TRANSFER_BIT : 0), .queueCount = 1,
		.minImageTransferGranularity = {1, 1, 1},
	};
	VkQueueFamilyVideoPropertiesKHR *v = (void *)find(p[1].pNext, VK_STRUCTURE_TYPE_QUEUE_FAMILY_VIDEO_PROPERTIES_KHR);
	if (v) v->videoCodecOperations = 15;
	VkQueueFamilyQueryResultStatusPropertiesKHR *s = (void *)find(p[1].pNext, VK_STRUCTURE_TYPE_QUEUE_FAMILY_QUERY_RESULT_STATUS_PROPERTIES_KHR);
	if (s) s->queryResultStatusSupport = !option("VK_FAKE_NOSTATUS", 0);
}

static VKAPI_ATTR void VKAPI_CALL GetPhysicalDeviceQueueFamilyProperties_(VkPhysicalDevice d, uint32_t *n, VkQueueFamilyProperties *p) {
	VkQueueFamilyProperties2 q[2] = {{VK_STRUCTURE_TYPE_QUEUE_FAMILY_PROPERTIES_2}, {VK_STRUCTURE_TYPE_QUEUE_FAMILY_PROPERTIES_2}};
	uint32_t two = 2;
	GetPhysicalDeviceQueueFamilyProperties2_(d, &two, q);
	if (p) for (uint32_t i = 0; i < *n && i < 2; i++) p[i] = q[i].queueFamilyProperties;
	*n = 2;
}

static VKAPI_ATTR VkResult VKAPI_CALL GetPhysicalDeviceVideoCapabilitiesKHR_(VkPhysicalDevice d, const VkVideoProfileInfoKHR *p, VkVideoCapabilitiesKHR *c) {
	if (p->chromaSubsampling != VK_VIDEO_CHROMA_SUBSAMPLING_420_BIT_KHR && p->chromaSubsampling != VK_VIDEO_CHROMA_SUBSAMPLING_MONOCHROME_BIT_KHR)
		return VK_ERROR_VIDEO_PROFILE_FORMAT_NOT_SUPPORTED_KHR;
	c->flags = option("VK_FAKE_ARRAY", 0) ? 0 : VK_VIDEO_CAPABILITY_SEPARATE_REFERENCE_IMAGES_BIT_KHR;
	c->minBitstreamBufferOffsetAlignment = 256;
	c->minBitstreamBufferSizeAlignment = 128;
	c->pictureAccessGranularity = (VkExtent2D){32, 16};
	c->minCodedExtent = (VkExtent2D){16, 16};
	c->maxCodedExtent = (VkExtent2D){4096, 4096};
	c->maxDpbSlots = maxSlots;
	c->maxActiveReferencePictures = 32;
	const char *name = VK_STD_VULKAN_VIDEO_CODEC_H264_DECODE_EXTENSION_NAME;
	uint32_t version = VK_STD_VULKAN_VIDEO_CODEC_H264_DECODE_SPEC_VERSION;
	switch ((int)p->videoCodecOperation) {
	case 2: name = VK_STD_VULKAN_VIDEO_CODEC_H265_DECODE_EXTENSION_NAME; version = VK_STD_VULKAN_VIDEO_CODEC_H265_DECODE_SPEC_VERSION; break;
	case 4: name = "VK_STD_vulkan_video_codec_av1_decode"; version = 1 << 22; break;
	case 8: name = "VK_STD_vulkan_video_codec_vp9_decode"; version = 1 << 22; break;
	}
	strcpy(c->stdHeaderVersion.extensionName, name);
	c->stdHeaderVersion.specVersion = version;
	VkVideoDecodeCapabilitiesKHR *v = (void *)find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_CAPABILITIES_KHR);
	if (!v) { wrong("no VkVideoDecodeCapabilitiesKHR"); return VK_ERROR_UNKNOWN; }
	v->flags = option("VK_FAKE_CAPS", 1);
	VkVideoDecodeH264CapabilitiesKHR *h = (void *)find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H264_CAPABILITIES_KHR);
	if (h) h->maxLevelIdc = STD_VIDEO_H264_LEVEL_IDC_6_2, h->fieldOffsetGranularity = (VkOffset2D){0, 0};
	VkVideoDecodeH265CapabilitiesKHR *e = (void *)find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H265_CAPABILITIES_KHR);
	if (e) e->maxLevelIdc = STD_VIDEO_H265_LEVEL_IDC_6_2;
	return VK_SUCCESS;
}

// Image views are checked against these features too, independently of
// GetPhysicalDeviceVideoFormatPropertiesKHR. Only the two formats that
// the layer actually decodes gain video support.
static VkFormatFeatureFlags videoFeatures(VkFormat f) {
	if (f == VK_FORMAT_G8_B8R8_2PLANE_420_UNORM || f == VK_FORMAT_G10X6_B10X6R10X6_2PLANE_420_UNORM_3PACK16)
		return VK_FORMAT_FEATURE_VIDEO_DECODE_OUTPUT_BIT_KHR | VK_FORMAT_FEATURE_VIDEO_DECODE_DPB_BIT_KHR;
	return 0;
}

static VKAPI_ATTR void VKAPI_CALL GetPhysicalDeviceFormatProperties_(VkPhysicalDevice d, VkFormat f, VkFormatProperties *p) {
	DOWNI(GetPhysicalDeviceFormatProperties)(d, f, p);
	p->optimalTilingFeatures |= videoFeatures(f);
}

static VKAPI_ATTR void VKAPI_CALL GetPhysicalDeviceFormatProperties2_(VkPhysicalDevice d, VkFormat f, VkFormatProperties2 *p) {
	DOWNI(GetPhysicalDeviceFormatProperties2)(d, f, p);
	p->formatProperties.optimalTilingFeatures |= videoFeatures(f);
	VkFormatProperties3 *more = (void *)find(p->pNext, VK_STRUCTURE_TYPE_FORMAT_PROPERTIES_3);
	if (more) more->optimalTilingFeatures |= videoFeatures(f);
}

static VKAPI_ATTR VkResult VKAPI_CALL GetPhysicalDeviceVideoFormatPropertiesKHR_(VkPhysicalDevice d, const VkPhysicalDeviceVideoFormatInfoKHR *i, uint32_t *n, VkVideoFormatPropertiesKHR *p) {
	const VkVideoProfileListInfoKHR *l = find(i->pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_LIST_INFO_KHR);
	if (!l) { wrong("no profile list"); return VK_ERROR_UNKNOWN; }
	int caps = option("VK_FAKE_CAPS", 1), both = VK_IMAGE_USAGE_VIDEO_DECODE_DST_BIT_KHR | VK_IMAGE_USAGE_VIDEO_DECODE_DPB_BIT_KHR;
	if ((i->imageUsage & both) == both && !(caps & 1)) return VK_ERROR_IMAGE_USAGE_NOT_SUPPORTED_KHR;
	if (p) {
		if (*n < 1) return VK_INCOMPLETE;
		p->format = l->pProfiles->lumaBitDepth == VK_VIDEO_COMPONENT_BIT_DEPTH_8_BIT_KHR ? VK_FORMAT_G8_B8R8_2PLANE_420_UNORM : VK_FORMAT_G10X6_B10X6R10X6_2PLANE_420_UNORM_3PACK16;
		p->imageCreateFlags = 0;
		p->imageType = VK_IMAGE_TYPE_2D;
		p->imageTiling = VK_IMAGE_TILING_OPTIMAL;
		p->imageUsageFlags = both | VK_IMAGE_USAGE_TRANSFER_SRC_BIT | VK_IMAGE_USAGE_TRANSFER_DST_BIT | VK_IMAGE_USAGE_SAMPLED_BIT;
	}
	*n = 1;
	return VK_SUCCESS;
}

// Device level.

static VKAPI_ATTR void VKAPI_CALL GetDeviceQueue_(VkDevice d, uint32_t family, uint32_t i, VkQueue *q) {
	if (family != videoFamily) { DOWN(GetDeviceQueue)(d, family, i, q); return; }
	DOWN(GetDeviceQueue)(d, 0, 0, &videoQueue.real);
	setLoaderData(d, videoQueue.real);
	setLoaderData(d, &videoQueue);
	*q = (VkQueue)&videoQueue;
}

static VKAPI_ATTR VkResult VKAPI_CALL QueueSubmit2_(VkQueue q, uint32_t n, const VkSubmitInfo2 *s, VkFence f) {
	static int count;
	count++;
	if (count == option("VK_FAKE_LOST", 0)) return VK_ERROR_DEVICE_LOST;
	for (uint32_t i = 0; i < n; i++) submitted(q == (VkQueue)&videoQueue, &s[i]);
	VkSubmitInfo2 silent;
	if (option("VK_FAKE_HANG", 0) && count >= option("VK_FAKE_HANG", 0)) {
		silent = *s, silent.signalSemaphoreInfoCount = 0, silent.waitSemaphoreInfoCount = 0;
		s = &silent;
	}
	return DOWN(QueueSubmit2)(q == (VkQueue)&videoQueue ? videoQueue.real : q, n, s, f);
}

static VKAPI_ATTR VkResult VKAPI_CALL WaitSemaphores_(VkDevice d, const VkSemaphoreWaitInfo *w, uint64_t t) {
	VkResult r = DOWN(WaitSemaphores)(d, w, t);
	if (!r) reached(&hostClock, (uint64_t)w->pSemaphores[0], w->pValues[0]);
	return r;
}

static VKAPI_ATTR VkResult VKAPI_CALL GetSemaphoreCounterValue_(VkDevice d, VkSemaphore s, uint64_t *v) {
	VkResult r = DOWN(GetSemaphoreCounterValue)(d, s, v);
	if (!r) reached(&hostClock, (uint64_t)s, *v);
	return r;
}

static VKAPI_ATTR VkResult VKAPI_CALL CreateCommandPool_(VkDevice d, const VkCommandPoolCreateInfo *c, const VkAllocationCallbacks *a, VkCommandPool *p) {
	VkCommandPoolCreateInfo x = *c;
	x.queueFamilyIndex = 0;
	return DOWN(CreateCommandPool)(d, &x, a, p);
}

static VKAPI_ATTR VkResult VKAPI_CALL CreateImage_(VkDevice d, const VkImageCreateInfo *c, const VkAllocationCallbacks *a, VkImage *p) {
	VkImageCreateInfo x = *c;
	if (find(c->pNext, VK_STRUCTURE_TYPE_EXTERNAL_MEMORY_IMAGE_CREATE_INFO)) { // for other programs
		VkResult r = DOWN(CreateImage)(d, c, a, p);
		if (!r) object((uint64_t)*p)->layers = 1;
		return r;
	}
	if (!find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_LIST_INFO_KHR)) wrong("an image without a profile");
	drop(&x.pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_LIST_INFO_KHR);
	x.usage = VK_IMAGE_USAGE_TRANSFER_SRC_BIT | VK_IMAGE_USAGE_TRANSFER_DST_BIT | VK_IMAGE_USAGE_SAMPLED_BIT;
	x.flags |= VK_IMAGE_CREATE_MUTABLE_FORMAT_BIT;
	x.sharingMode = VK_SHARING_MODE_EXCLUSIVE;
	x.queueFamilyIndexCount = 0;
	VkResult r = DOWN(CreateImage)(d, &x, a, p);
	if (r) return r;
	struct object *o = object((uint64_t)*p);
	o->layers = c->arrayLayers, o->usage = c->usage, o->w = c->extent.width, o->h = c->extent.height;
	o->family = c->sharingMode == VK_SHARING_MODE_CONCURRENT;
	return r;
}

static VKAPI_ATTR void VKAPI_CALL DestroyImage_(VkDevice d, VkImage i, const VkAllocationCallbacks *a) {
	for (int k = 0; k < numTouched; k++) if (touched[k].image == (uint64_t)i) touched[k--] = touched[--numTouched];
	forget((uint64_t)i);
	DOWN(DestroyImage)(d, i, a);
}

static VKAPI_ATTR VkResult VKAPI_CALL CreateImageView_(VkDevice d, const VkImageViewCreateInfo *c, const VkAllocationCallbacks *a, VkImageView *v) {
	// Nothing here needs a real one, and one for sampling would need a
	// conversion of the colours.
	static uint64_t last = 0x7000000000;
	*v = (VkImageView)++last;
	object(last)->image = (uint64_t)c->image;
	return VK_SUCCESS;
}

static VKAPI_ATTR void VKAPI_CALL DestroyImageView_(VkDevice d, VkImageView v, const VkAllocationCallbacks *a) { forget((uint64_t)v); }

static VKAPI_ATTR VkResult VKAPI_CALL CreateBuffer_(VkDevice d, const VkBufferCreateInfo *c, const VkAllocationCallbacks *a, VkBuffer *b) {
	VkBufferCreateInfo x = *c;
	if (c->usage & VK_BUFFER_USAGE_VIDEO_DECODE_SRC_BIT_KHR) {
		if (!find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_LIST_INFO_KHR)) wrong("a bitstream buffer without a profile");
		x.usage = VK_BUFFER_USAGE_TRANSFER_SRC_BIT;
	}
	drop(&x.pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_LIST_INFO_KHR);
	return DOWN(CreateBuffer)(d, &x, a, b);
}

static VKAPI_ATTR void VKAPI_CALL DestroyBuffer_(VkDevice d, VkBuffer b, const VkAllocationCallbacks *a) {
	forget((uint64_t)b);
	DOWN(DestroyBuffer)(d, b, a);
}

static VKAPI_ATTR VkResult VKAPI_CALL BindBufferMemory_(VkDevice d, VkBuffer b, VkDeviceMemory m, VkDeviceSize at) {
	object((uint64_t)b)->memory = (uint64_t)m;
	return DOWN(BindBufferMemory)(d, b, m, at);
}

static VKAPI_ATTR VkResult VKAPI_CALL MapMemory_(VkDevice d, VkDeviceMemory m, VkDeviceSize at, VkDeviceSize n, VkMemoryMapFlags f, void **p) {
	VkResult r = DOWN(MapMemory)(d, m, at, n, f, p);
	object((uint64_t)m)->mapped = *p;
	return r;
}

static VKAPI_ATTR void VKAPI_CALL FreeMemory_(VkDevice d, VkDeviceMemory m, const VkAllocationCallbacks *a) {
	forget((uint64_t)m);
	DOWN(FreeMemory)(d, m, a);
}

static VkImageLayout real(VkImageLayout l) {
	return l == VK_IMAGE_LAYOUT_VIDEO_DECODE_DPB_KHR || l == VK_IMAGE_LAYOUT_VIDEO_DECODE_DST_KHR ? VK_IMAGE_LAYOUT_GENERAL : l;
}

static VKAPI_ATTR void VKAPI_CALL CmdPipelineBarrier2_(VkCommandBuffer c, const VkDependencyInfo *i) {
	if (now.s) wrong("a barrier inside a video coding scope");
	VkDependencyInfo x = *i;
	VkImageMemoryBarrier2 b[64];
	if (x.imageMemoryBarrierCount > 64) { wrong("too many barriers"); return; }
	x.pImageMemoryBarriers = b;
	for (uint32_t k = 0; k < x.imageMemoryBarrierCount; k++) {
		b[k] = i->pImageMemoryBarriers[k];
		struct object *o = object((uint64_t)b[k].image);
		VkImageSubresourceRange r = b[k].subresourceRange;
		for (uint32_t l = r.baseArrayLayer; l < r.baseArrayLayer + r.layerCount && l < maxSlots; l++) {
			if (b[k].oldLayout != VK_IMAGE_LAYOUT_UNDEFINED && o->layout[l] != b[k].oldLayout) wrong("a barrier from layout %d, it is %d", b[k].oldLayout, o->layout[l]);
			o->layout[l] = b[k].newLayout;
			uses(c, o->handle, l, 1);
		}
		if (b[k].srcQueueFamilyIndex == videoFamily) b[k].srcQueueFamilyIndex = 0;
		if (b[k].dstQueueFamilyIndex == videoFamily) b[k].dstQueueFamilyIndex = 0;
		b[k].oldLayout = real(b[k].oldLayout);
		b[k].newLayout = real(b[k].newLayout);
	}
	DOWN(CmdPipelineBarrier2)(c, &x);
}

static VKAPI_ATTR void VKAPI_CALL CmdCopyImageToBuffer_(VkCommandBuffer c, VkImage i, VkImageLayout l, VkBuffer b, uint32_t n, const VkBufferImageCopy *r) {
	struct object *o = object((uint64_t)i);
	for (uint32_t k = 0; k < n; k++) {
		if (o->layout[r[k].imageSubresource.baseArrayLayer] != l) wrong("a copy from an image in another layout");
		uses(c, o->handle, r[k].imageSubresource.baseArrayLayer, 0);
	}
	DOWN(CmdCopyImageToBuffer)(c, i, l, b, n, r);
}

static VKAPI_ATTR void VKAPI_CALL CmdCopyImage_(VkCommandBuffer c, VkImage i, VkImageLayout l, VkImage to, VkImageLayout m, uint32_t n, const VkImageCopy *r) {
	struct object *o = object((uint64_t)i), *t = object((uint64_t)to);
	for (uint32_t k = 0; k < n; k++) {
		if (o->layout[r[k].srcSubresource.baseArrayLayer] != l || t->layout[r[k].dstSubresource.baseArrayLayer] != m) wrong("a copy between images in another layout");
		uses(c, o->handle, r[k].srcSubresource.baseArrayLayer, 0);
		uses(c, t->handle, r[k].dstSubresource.baseArrayLayer, 1);
	}
	DOWN(CmdCopyImage)(c, i, l, to, m, n, r);
}

// Status queries.

static VKAPI_ATTR VkResult VKAPI_CALL CreateQueryPool_(VkDevice d, const VkQueryPoolCreateInfo *c, const VkAllocationCallbacks *a, VkQueryPool *p) {
	if (c->queryType != VK_QUERY_TYPE_RESULT_STATUS_ONLY_KHR || !find(c->pNext, VK_STRUCTURE_TYPE_VIDEO_PROFILE_INFO_KHR) || c->queryCount > 64) wrong("a bad query pool");
	if (option("VK_FAKE_NOSTATUS", 0)) wrong("a query pool without support for it");
	memset(status, 0, sizeof status);
	*p = (VkQueryPool)(uintptr_t)(0x7700000000 + ++queries);
	return VK_SUCCESS;
}
static VKAPI_ATTR void VKAPI_CALL DestroyQueryPool_(VkDevice d, VkQueryPool p, const VkAllocationCallbacks *a) {}

static VKAPI_ATTR VkResult VKAPI_CALL GetQueryPoolResults_(VkDevice d, VkQueryPool p, uint32_t first, uint32_t n, size_t size, void *to, VkDeviceSize stride, VkQueryResultFlags f) {
	if (!(f & VK_QUERY_RESULT_WITH_STATUS_BIT_KHR) || first + n > 64 || size < n * stride) wrong("bad query results");
	VkResult r = VK_SUCCESS;
	for (uint32_t i = 0; i < n; i++) {
		int32_t s = status[first + i];
		memcpy((char *)to + i * stride, &s, 4);
		if (!s) r = VK_NOT_READY;
	}
	return r;
}
static VKAPI_ATTR void VKAPI_CALL CmdResetQueryPool_(VkCommandBuffer c, VkQueryPool p, uint32_t first, uint32_t n) {
	if (now.s) wrong("a query reset inside a video coding scope");
	for (uint32_t i = first; i < first + n && i < 64; i++) status[i] = 0;
}
static VKAPI_ATTR void VKAPI_CALL CmdBeginQuery_(VkCommandBuffer c, VkQueryPool p, uint32_t q, VkQueryControlFlags f) {
	if (!now.s || now.query >= 0 || q >= 64 || status[q]) wrong("a query that can't begin");
	now.query = q;
}
static VKAPI_ATTR void VKAPI_CALL CmdEndQuery_(VkCommandBuffer c, VkQueryPool p, uint32_t q) {
	if (now.query != (int)q) wrong("a query that didn't begin");
	now.query = -1;
}

// Video.

static VKAPI_ATTR VkResult VKAPI_CALL CreateVideoSessionKHR_(VkDevice d, const VkVideoSessionCreateInfoKHR *c, const VkAllocationCallbacks *a, VkVideoSessionKHR *p) {
	struct session *s = calloc(1, sizeof *s);
	s->op = c->pVideoProfile->videoCodecOperation, s->max = c->maxCodedExtent, s->slots = c->maxDpbSlots, s->refs = c->maxActiveReferencePictures;
	s->live = 1;
	if (c->queueFamilyIndex != videoFamily || s->slots > maxSlots || !s->slots || !s->refs) wrong("a bad session");
	*p = (VkVideoSessionKHR)s;
	return VK_SUCCESS;
}
static VKAPI_ATTR void VKAPI_CALL DestroyVideoSessionKHR_(VkDevice d, VkVideoSessionKHR s, const VkAllocationCallbacks *a) {
	if (!((struct session *)s)->live--) wrong("a session destroyed twice");
}

static VKAPI_ATTR VkResult VKAPI_CALL GetVideoSessionMemoryRequirementsKHR_(VkDevice d, VkVideoSessionKHR s, uint32_t *n, VkVideoSessionMemoryRequirementsKHR *r) {
	if (r) for (uint32_t i = 0; i < 2 && i < *n; i++) {
		r[i].memoryBindIndex = 3 * i + 1;
		r[i].memoryRequirements = (VkMemoryRequirements){65536, 256, 1};
	}
	*n = 2;
	return VK_SUCCESS;
}
static VKAPI_ATTR VkResult VKAPI_CALL BindVideoSessionMemoryKHR_(VkDevice d, VkVideoSessionKHR s, uint32_t n, const VkBindVideoSessionMemoryInfoKHR *b) {
	if (n != 2 || b[0].memoryBindIndex != 1 || b[1].memoryBindIndex != 4 || !b[1].memory) wrong("wrong session memory");
	return VK_SUCCESS;
}

static VKAPI_ATTR VkResult VKAPI_CALL CreateVideoSessionParametersKHR_(VkDevice d, const VkVideoSessionParametersCreateInfoKHR *c, const VkAllocationCallbacks *a, VkVideoSessionParametersKHR *p) {
	struct params *x = calloc(1, sizeof *x);
	x->s = (struct session *)c->videoSession;
	x->live = 1;
	if (!x->s->live) wrong("parameters for a dead session");
	*p = (VkVideoSessionParametersKHR)x;
	return VK_SUCCESS;
}
static VKAPI_ATTR void VKAPI_CALL DestroyVideoSessionParametersKHR_(VkDevice d, VkVideoSessionParametersKHR p, const VkAllocationCallbacks *a) {
	if (!((struct params *)p)->live--) wrong("parameters destroyed twice");
}

static VKAPI_ATTR void VKAPI_CALL CmdBeginVideoCodingKHR_(VkCommandBuffer c, const VkVideoBeginCodingInfoKHR *b) {
	struct session *s = (struct session *)b->videoSession;
	struct params *p = (struct params *)b->videoSessionParameters;
	if (now.s) wrong("a scope in a scope");
	if (!s->live || (s->op == 8 ? !!p : !p || !p->live || p->s != s)) wrong("a dead session or parameters of another");
	now.s = s, now.n = 0, now.decoded = 0, now.query = -1;
	for (uint32_t i = 0; i < b->referenceSlotCount; i++) {
		const VkVideoReferenceSlotInfoKHR *r = &b->pReferenceSlots[i];
		uint64_t view = (uint64_t)r->pPictureResource->imageViewBinding;
		uint32_t layer = r->pPictureResource->baseArrayLayer;
		if (r->slotIndex >= 0) {
			struct slot *t = &s->slot[r->slotIndex];
			if (r->slotIndex >= (int)s->slots || !t->active) wrong("slot %d is bound and not active", r->slotIndex);
			else if (t->view != view || t->layer != layer) wrong("slot %d is bound with another image", r->slotIndex);
		}
		for (int k = 0; k < now.n; k++)
			if (now.bound[k].view == view && now.bound[k].layer == layer) wrong("a picture is bound twice");
		now.bound[now.n].slot = r->slotIndex, now.bound[now.n].view = view, now.bound[now.n++].layer = layer;
	}
}

static VKAPI_ATTR void VKAPI_CALL CmdControlVideoCodingKHR_(VkCommandBuffer c, const VkVideoCodingControlInfoKHR *i) {
	if (!now.s || i->flags != VK_VIDEO_CODING_CONTROL_RESET_BIT_KHR || now.query >= 0) { wrong("a bad control"); return; }
	memset(now.s->slot, 0, sizeof now.s->slot);
	now.s->reset = 1;
}

static VKAPI_ATTR void VKAPI_CALL CmdEndVideoCodingKHR_(VkCommandBuffer c, const VkVideoEndCodingInfoKHR *i) {
	if (!now.s || now.query >= 0 || now.decoded != 1) wrong("a scope that can't end");
	now.s = 0;
}

// numbers returns the order numbers that the app gives for a slot, and which
// fields it is: 0 for a frame.
static int numbers(struct session *s, const VkVideoReferenceSlotInfoKHR *r, int32_t poc[2], int *known) {
	*known = 1;
	switch ((int)s->op) {
	case 1: {
		const VkVideoDecodeH264DpbSlotInfoKHR *i = find(r->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H264_DPB_SLOT_INFO_KHR);
		if (!i) break;
		memcpy(poc, i->pStdReferenceInfo->PicOrderCnt, 8);
		if (i->pStdReferenceInfo->flags.is_non_existing) *known = 0;
		return i->pStdReferenceInfo->flags.top_field_flag | i->pStdReferenceInfo->flags.bottom_field_flag << 1;
	}
	case 2: {
		const VkVideoDecodeH265DpbSlotInfoKHR *i = find(r->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H265_DPB_SLOT_INFO_KHR);
		if (!i) break;
		poc[0] = poc[1] = i->pStdReferenceInfo->PicOrderCntVal;
		return 0;
	}
	case 4: {
		const VkVideoDecodeAV1DpbSlotInfoKHR *i = find(r->pNext, 1000512005);
		if (!i) break;
		poc[0] = poc[1] = ((const uint8_t *)i->pStdReferenceInfo)[6]; // OrderHint
		return 0;
	}
	case 8:
		*known = 0;
		return 0;
	}
	wrong("a slot without the codec's info");
	*known = 0;
	return 0;
}

static struct object *imageOf(const VkVideoPictureResourceInfoKHR *r) { return object(object((uint64_t)r->imageViewBinding)->image); }

static void draw(VkCommandBuffer c, const VkVideoPictureResourceInfoKHR *to, const struct entry *e, int field) {
	struct object *o = imageOf(to);
	int bytes = e->bits > 8 ? 2 : 1;
	static VkBufferImageCopy r[2 * 4096];
	int n = 0;
	for (int plane = 0; plane < 2; plane++) {
		uint32_t w = plane ? (e->w + 1) / 2 : e->w, h = plane ? (e->h + 1) / 2 : e->h, x = e->x >> plane, y = e->y >> plane;
		int texel = plane ? 2 * bytes : bytes;
		uint64_t at = e->offset + (plane ? (uint64_t)e->w * e->h * bytes : 0);
		uint32_t step = field ? 2 : 1, high = field ? 1 : h;
		for (uint32_t l = field == 2; l < h; l += field ? step : h) {
			uint64_t from = at + (uint64_t)l * w * texel;
			r[n++] = (VkBufferImageCopy){
				.bufferOffset = from, .imageSubresource = {plane ? VK_IMAGE_ASPECT_PLANE_1_BIT : VK_IMAGE_ASPECT_PLANE_0_BIT, 0, to->baseArrayLayer, 1},
				.imageOffset = {x, y + l, 0}, .imageExtent = {w, high, 1},
			};
		}
	}
	DOWN(CmdCopyBufferToImage)(c, pictures, (VkImage)o->handle, VK_IMAGE_LAYOUT_GENERAL, n, r);
}

static int bound(const VkVideoPictureResourceInfoKHR *r, int slot) {
	for (int i = 0; i < now.n; i++)
		if (now.bound[i].view == (uint64_t)r->imageViewBinding && now.bound[i].layer == r->baseArrayLayer && (slot < -1 || now.bound[i].slot == slot)) return 1;
	return 0;
}

static VKAPI_ATTR void VKAPI_CALL CmdDecodeVideoKHR_(VkCommandBuffer c, const VkVideoDecodeInfoKHR *i) {
	static int count;
	struct session *s = now.s;
	const VkVideoReferenceSlotInfoKHR *setup = i->pSetupReferenceSlot;
	if (!s || !s->reset || !setup) { wrong("a decode outside of a scope, before a reset or without a slot"); return; }
	now.decoded++;
	VkExtent2D e = i->dstPictureResource.codedExtent;
	if (e.width > s->max.width || e.height > s->max.height) wrong("a picture of %u x %u", e.width, e.height);
	if (i->srcBufferOffset % 256 || i->srcBufferRange % 128 || !i->srcBufferRange) wrong("bitstream at %lu, %lu bytes", i->srcBufferOffset, i->srcBufferRange);

	// Layouts, and where the picture goes.
	int same = setup->pPictureResource->imageViewBinding == i->dstPictureResource.imageViewBinding && setup->pPictureResource->baseArrayLayer == i->dstPictureResource.baseArrayLayer;
	int caps = option("VK_FAKE_CAPS", 1);
	struct object *dst = imageOf(&i->dstPictureResource), *rec = imageOf(setup->pPictureResource);
	if (same ? !(caps & 1) : !(caps & 2) && s->op != 4) wrong("the picture goes to the wrong image for the driver");
	if (!(dst->usage & VK_IMAGE_USAGE_VIDEO_DECODE_DST_BIT_KHR) || !(rec->usage & VK_IMAGE_USAGE_VIDEO_DECODE_DPB_BIT_KHR)) wrong("an image without the usage");
	if (dst->layout[i->dstPictureResource.baseArrayLayer] != (same ? VK_IMAGE_LAYOUT_VIDEO_DECODE_DPB_KHR : VK_IMAGE_LAYOUT_VIDEO_DECODE_DST_KHR)) wrong("the picture is in layout %d", dst->layout[i->dstPictureResource.baseArrayLayer]);
	if (rec->layout[setup->pPictureResource->baseArrayLayer] != VK_IMAGE_LAYOUT_VIDEO_DECODE_DPB_KHR) wrong("the slot's picture is in the wrong layout");
	if (!bound(setup->pPictureResource, -2)) wrong("the slot's picture isn't bound");

	uses(c, dst->handle, i->dstPictureResource.baseArrayLayer, 1);
	uses(c, rec->handle, setup->pPictureResource->baseArrayLayer, 1);

	// The references are what was decoded into their slots.
	uint32_t refs = 0;
	for (uint32_t k = 0; k < i->referenceSlotCount; k++) {
		const VkVideoReferenceSlotInfoKHR *r = &i->pReferenceSlots[k];
		int32_t poc[2] = {0};
		int known, field = numbers(s, r, poc, &known);
		refs += field == 3 ? 2 : 1;
		if (r->slotIndex < 0 || r->slotIndex >= (int)s->slots || !bound(r->pPictureResource, r->slotIndex)) { wrong("reference %u isn't bound", k); continue; }
		struct slot *t = &s->slot[r->slotIndex];
		uses(c, imageOf(r->pPictureResource)->handle, r->pPictureResource->baseArrayLayer, 0);
		if (imageOf(r->pPictureResource)->layout[r->pPictureResource->baseArrayLayer] != VK_IMAGE_LAYOUT_VIDEO_DECODE_DPB_KHR) wrong("reference %u is in the wrong layout", k);
		if (!known) continue;
		int f = field ? field : 3;
		if ((f & 1 && t->poc[0] != poc[0]) || (f & 2 && t->poc[1] != poc[1])) wrong("slot %d has order %d,%d and not %d,%d", r->slotIndex, t->poc[0], t->poc[1], poc[0], poc[1]);
		if (!field && t->field || field == 3 && !t->field) wrong("slot %d is taken for a frame or for fields, and isn't", r->slotIndex);
		if (field & ~(t->field ? t->field : 3)) wrong("slot %d doesn't have the field", r->slotIndex);
	}
	if (refs > s->refs) wrong("%u references of %u", refs, s->refs);

	// The codec's info, as far as it says where things are.
	int field = 0, keeps = 1;
	uint32_t offsets[1024], pieces = 0, codes = 0, header = 0;
	switch ((int)s->op) {
	case 1: {
		const VkVideoDecodeH264PictureInfoKHR *p = find(i->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H264_PICTURE_INFO_KHR);
		if (!p) { wrong("no picture info"); return; }
		StdVideoDecodeH264PictureInfoFlags f = p->pStdPictureInfo->flags;
		keeps = f.is_reference, codes = 1;
		if (f.field_pic_flag) field = 1 + f.bottom_field_flag;
		for (; pieces < p->sliceCount && pieces < 1024; pieces++) offsets[pieces] = p->pSliceOffsets[pieces];
		break;
	}
	case 2: {
		const VkVideoDecodeH265PictureInfoKHR *p = find(i->pNext, VK_STRUCTURE_TYPE_VIDEO_DECODE_H265_PICTURE_INFO_KHR);
		if (!p) { wrong("no picture info"); return; }
		keeps = p->pStdPictureInfo->flags.IsReference, codes = 1;
		for (; pieces < p->sliceSegmentCount && pieces < 1024; pieces++) offsets[pieces] = p->pSliceSegmentOffsets[pieces];
		const uint8_t *lists[] = {p->pStdPictureInfo->RefPicSetStCurrBefore, p->pStdPictureInfo->RefPicSetStCurrAfter, p->pStdPictureInfo->RefPicSetLtCurr};
		for (int l = 0; l < 3; l++) for (int k = 0; k < 8; k++) {
			int found = lists[l][k] == 0xff;
			for (uint32_t r = 0; r < i->referenceSlotCount; r++) found |= i->pReferenceSlots[r].slotIndex == lists[l][k];
			if (!found) wrong("list %d names slot %d", l, lists[l][k]);
		}
		break;
	}
	case 4: case 8: {
		const VkVideoDecodeAV1PictureInfoKHR *p = find(i->pNext, 1000512001);
		const VkVideoDecodeVP9PictureInfoKHR *q = find(i->pNext, 1000514002);
		if (s->op == 4 ? !p : !q) { wrong("no picture info"); return; }
		const int32_t *names = p ? p->referenceNameSlotIndices : q->referenceNameSlotIndices;
		int n = p ? 7 : 3;
		// Each name is a reference slot, and each slot has a name.
		for (int k = 0; k < n; k++) {
			int found = names[k] < 0;
			for (uint32_t r = 0; r < i->referenceSlotCount; r++) found |= i->pReferenceSlots[r].slotIndex == names[k];
			if (!found) wrong("a reference name has slot %d", names[k]);
		}
		for (uint32_t r = 0; r < i->referenceSlotCount; r++) {
			int found = 0;
			for (int k = 0; k < n; k++) found |= i->pReferenceSlots[r].slotIndex == names[k];
			if (!found) wrong("slot %d has no name", i->pReferenceSlots[r].slotIndex);
		}
		if (p) keeps = ((const uint8_t *)p->pStdPictureInfo)[14] != 0; // refresh_frame_flags
		if (q) keeps = ((const uint8_t *)q->pStdPictureInfo)[14] != 0;
		if (p) {
			header = p->frameHeaderOffset;
			if (header >= i->srcBufferRange) { wrong("AV1 header outside bitstream"); return; }
		}
		if (p) for (uint32_t k = 0; k < p->tileCount; k++)
			if (p->pTileOffsets[k] < header || p->pTileOffsets[k] + (uint64_t)p->pTileSizes[k] > i->srcBufferRange) wrong("tile %u is outside", k);
		if (q && (q->compressedHeaderOffset <= q->uncompressedHeaderOffset || q->tilesOffset <= q->compressedHeaderOffset || q->tilesOffset >= i->srcBufferRange)) wrong("VP9 offsets");
		break;
	}
	}

	// What is in the bitstream, without the zeros at its end.
	const uint8_t *bits = object(object((uint64_t)i->srcBuffer)->memory)->mapped;
	bits += i->srcBufferOffset;
	size_t size = i->srcBufferRange;
	while (size && !bits[size - 1]) size--;
	for (uint32_t k = 0; k < pieces; k++)
		if (offsets[k] + 4 > size || (codes && (bits[offsets[k]] || bits[offsets[k] + 1] || bits[offsets[k] + 2] != 1))) wrong("slice %u isn't at %u", k, offsets[k]);
	// AV1 can have leading padding before the frame header.
	if (header > size) { wrong("missing frame header"); return; }
	uint64_t h = hash(bits + header, size - header);
	const struct entry *p = 0;
	// Two clips can have a picture with the same bits, so the search goes on
	// from the last one.
	static uint64_t last;
	for (uint64_t k = 0; k < data.n && !p; k++) if (data.e[(last + k) % data.n].hash == h) p = &data.e[last = (last + k) % data.n];
	int fail = option("VK_FAKE_FAIL", 0);
	int ok = p && !(fail && ++count % fail == 0);
	if (p && (p->x + p->w > e.width || p->y + p->h > e.height)) { wrong("the size is %u x %u", e.width, e.height); ok = 0; }
	if (ok && !p->missing) {
		draw(c, &i->dstPictureResource, p, field);
		if (!same) draw(c, setup->pPictureResource, p, field);
	}
	if (now.query >= 0) status[now.query] = ok ? VK_QUERY_RESULT_STATUS_COMPLETE_KHR : VK_QUERY_RESULT_STATUS_ERROR_KHR;

	// The slot.
	int32_t poc[2] = {0};
	int known, f = numbers(s, setup, poc, &known);
	if (setup->slotIndex < 0 || setup->slotIndex >= (int)s->slots) { wrong("slot %d", setup->slotIndex); return; }
	struct slot *t = &s->slot[setup->slotIndex];
	if (f != field) wrong("the slot's field is %d, the picture's %d", f, field);
	if (!keeps) { t->active = 0; return; }
	if (field && t->active && t->field && !(t->field & field)) t->field |= field; // the second one
	else memset(t, 0, sizeof *t), t->field = field;
	t->active = 1, t->view = (uint64_t)setup->pPictureResource->imageViewBinding, t->layer = setup->pPictureResource->baseArrayLayer;
	if (field != 2) t->poc[0] = poc[0];
	if (field != 1) t->poc[1] = poc[1];
}

// The layer's own business.

static VKAPI_ATTR VkResult VKAPI_CALL CreateInstance_(const VkInstanceCreateInfo *c, const VkAllocationCallbacks *a, VkInstance *i) {
	VkLayerInstanceCreateInfo *l = (void *)c->pNext;
	while (l && !(l->sType == VK_STRUCTURE_TYPE_LOADER_INSTANCE_CREATE_INFO && l->function == VK_LAYER_LINK_INFO)) l = (void *)l->pNext;
	if (!l) return VK_ERROR_INITIALIZATION_FAILED;
	nextInstance = l->u.pLayerInfo->pfnNextGetInstanceProcAddr;
	l->u.pLayerInfo = l->u.pLayerInfo->pNext;
	VkResult r = ((PFN_vkCreateInstance)nextInstance(0, "vkCreateInstance"))(c, a, i);
	instance = *i;
	return r;
}

static VKAPI_ATTR VkResult VKAPI_CALL CreateDevice_(VkPhysicalDevice d, const VkDeviceCreateInfo *c, const VkAllocationCallbacks *a, VkDevice *out) {
	VkLayerDeviceCreateInfo *link = 0;
	for (VkLayerDeviceCreateInfo *l = (void *)c->pNext; l; l = (void *)l->pNext) {
		if (l->sType != VK_STRUCTURE_TYPE_LOADER_DEVICE_CREATE_INFO) continue;
		if (l->function == VK_LAYER_LINK_INFO) link = l;
		if (l->function == VK_LOADER_DATA_CALLBACK) setLoaderData = l->u.pfnSetDeviceLoaderData;
	}
	if (!link) return VK_ERROR_INITIALIZATION_FAILED;
	PFN_vkGetInstanceProcAddr gi = link->u.pLayerInfo->pfnNextGetInstanceProcAddr;
	nextDevice = link->u.pLayerInfo->pfnNextGetDeviceProcAddr;
	link->u.pLayerInfo = link->u.pLayerInfo->pNext;

	VkDeviceCreateInfo x = *c;
	drop(&x.pNext, 1000514000); // VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VIDEO_DECODE_VP9_FEATURES_KHR
	const char *names[64];
	x.enabledExtensionCount = 0;
	x.ppEnabledExtensionNames = names;
	for (uint32_t i = 0; i < c->enabledExtensionCount; i++) {
		int mine = 0;
		for (int k = 0; k < numExtensions; k++) mine |= !strcmp(extensions[k], c->ppEnabledExtensionNames[i]);
		if (!mine) names[x.enabledExtensionCount++] = c->ppEnabledExtensionNames[i];
	}
	VkDeviceQueueCreateInfo q = c->pQueueCreateInfos[0];
	q.queueFamilyIndex = 0, q.queueCount = 1;
	x.queueCreateInfoCount = 1, x.pQueueCreateInfos = &q;
	VkResult r = ((PFN_vkCreateDevice)gi(instance, "vkCreateDevice"))(d, &x, a, out);
	if (r) return r;
	device = *out;
	loadPictures();
	return r;
}

#define F(name) {"vk" #name, (PFN_vkVoidFunction)name##_}
static const struct { const char *name; PFN_vkVoidFunction f; } instanceLevel[] = {
	F(CreateInstance), F(CreateDevice), F(EnumeratePhysicalDevices), F(EnumerateDeviceExtensionProperties),
	F(GetPhysicalDeviceQueueFamilyProperties), F(GetPhysicalDeviceQueueFamilyProperties2),
	F(GetPhysicalDeviceFormatProperties), F(GetPhysicalDeviceFormatProperties2),
	F(GetPhysicalDeviceVideoCapabilitiesKHR), F(GetPhysicalDeviceVideoFormatPropertiesKHR),
}, deviceLevel[] = {
	F(GetDeviceQueue), F(QueueSubmit2), F(WaitSemaphores), F(GetSemaphoreCounterValue), F(CreateCommandPool), F(CreateImage), F(DestroyImage), F(CreateImageView), F(DestroyImageView),
	F(CreateBuffer), F(DestroyBuffer), F(BindBufferMemory), F(MapMemory), F(FreeMemory), F(CmdPipelineBarrier2), F(CmdCopyImageToBuffer), F(CmdCopyImage),
	F(CreateQueryPool), F(DestroyQueryPool), F(GetQueryPoolResults), F(CmdResetQueryPool), F(CmdBeginQuery), F(CmdEndQuery),
	F(CreateVideoSessionKHR), F(DestroyVideoSessionKHR), F(GetVideoSessionMemoryRequirementsKHR), F(BindVideoSessionMemoryKHR),
	F(CreateVideoSessionParametersKHR), F(DestroyVideoSessionParametersKHR),
	F(CmdBeginVideoCodingKHR), F(CmdEndVideoCodingKHR), F(CmdControlVideoCodingKHR), F(CmdDecodeVideoKHR),
};

static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL deviceProc(VkDevice d, const char *name) {
	if (!strcmp(name, "vkGetDeviceProcAddr")) return (PFN_vkVoidFunction)deviceProc;
	for (size_t i = 0; i < sizeof deviceLevel / sizeof *deviceLevel; i++)
		if (!strcmp(name, deviceLevel[i].name)) return deviceLevel[i].f;
	return nextDevice(d, name);
}

static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL instanceProc(VkInstance i, const char *name) {
	if (!strcmp(name, "vkGetInstanceProcAddr")) return (PFN_vkVoidFunction)instanceProc;
	if (!strcmp(name, "vkGetDeviceProcAddr")) return (PFN_vkVoidFunction)deviceProc;
	for (size_t k = 0; k < sizeof instanceLevel / sizeof *instanceLevel; k++)
		if (!strcmp(name, instanceLevel[k].name)) return instanceLevel[k].f;
	for (size_t k = 0; k < sizeof deviceLevel / sizeof *deviceLevel; k++)
		if (!strcmp(name, deviceLevel[k].name)) return deviceLevel[k].f;
	return nextInstance ? nextInstance(i, name) : 0;
}

static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL physicalProc(VkInstance i, const char *name) {
	if (strncmp(name, "vkGetPhysicalDevice", 19)) return 0;
	for (size_t k = 0; k < sizeof instanceLevel / sizeof *instanceLevel; k++)
		if (!strcmp(name, instanceLevel[k].name)) return instanceLevel[k].f;
	return 0;
}

EXPORT VKAPI_ATTR VkResult VKAPI_CALL vkNegotiateLoaderLayerInterfaceVersion(VkNegotiateLayerInterface *v) {
	v->loaderLayerInterfaceVersion = 2;
	v->pfnGetInstanceProcAddr = instanceProc;
	v->pfnGetDeviceProcAddr = deviceProc;
	v->pfnGetPhysicalDeviceProcAddr = physicalProc;
	return VK_SUCCESS;
}
