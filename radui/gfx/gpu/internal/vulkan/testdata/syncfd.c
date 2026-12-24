// Fakes of the calls that give a semaphore to the app as a sync_file, for
// drivers that can't. The descriptor is ready a little after the fence, and
// every 11th is -1: done already.
#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <sys/eventfd.h>
#include <unistd.h>
#include <vulkan/vulkan_core.h>

static PFN_vkQueueSubmit submit;
static PFN_vkWaitForFences wait;
static VkDevice device;
static int last;

int fakeInit(VkDevice d) {
	void *l = dlopen("libvulkan.so.1", RTLD_NOW);
	submit = (PFN_vkQueueSubmit)dlsym(l, "vkQueueSubmit");
	wait = (PFN_vkWaitForFences)dlsym(l, "vkWaitForFences");
	device = d;
	return submit && wait ? 0 : -1;
}

VkResult fakeCreateSemaphore(VkDevice d, const void *info, const void *alloc, VkSemaphore *s) {
	*s = (VkSemaphore)(uintptr_t)1;
	return VK_SUCCESS;
}

struct job {
	VkFence fence;
	int fd;
};

static void *signal_(void *p) {
	struct job *j = p;
	wait(device, 1, &j->fence, VK_TRUE, 60000000000ull);
	usleep(3000);
	uint64_t one = 1;
	if (write(j->fd, &one, 8) != 8) abort();
	close(j->fd);
	free(j);
	return 0;
}

VkResult fakeQueueSubmit(VkQueue q, uint32_t n, const VkSubmitInfo *info, VkFence fence) {
	VkSubmitInfo s = *info;
	s.signalSemaphoreCount = 0;
	VkResult r = submit(q, n, &s, fence);
	if (r) return r;
	static int count;
	if (++count % 11 == 0) {
		last = -1;
		return wait(device, 1, &fence, VK_TRUE, 60000000000ull);
	}
	struct job *j = malloc(sizeof *j);
	j->fence = fence;
	last = eventfd(0, EFD_CLOEXEC);
	j->fd = dup(last);
	pthread_t t;
	if (pthread_create(&t, 0, signal_, j)) return VK_ERROR_UNKNOWN;
	pthread_detach(t);
	return VK_SUCCESS;
}

VkResult fakeGetSemaphoreFd(VkDevice d, const VkSemaphoreGetFdInfoKHR *info, int *fd) {
	*fd = last;
	return VK_SUCCESS;
}

VkResult fakeTimeout(void) { return VK_TIMEOUT; }

VkResult fakeDeviceLost(void) { return VK_ERROR_DEVICE_LOST; }

VkResult fakeNoMemory(void) { return VK_ERROR_OUT_OF_DEVICE_MEMORY; }

VkResult fakeHang(void) {
	sleep(60);
	return VK_SUCCESS;
}
