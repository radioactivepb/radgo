//go:build linux && amd64 && !cgo

package linuxffi

import (
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

type vkExtensionProperties struct {
	Name        [256]byte
	SpecVersion uint32
}

type vkApplicationInfo struct {
	SType      uint32
	PNext      uintptr
	AppName    uintptr
	AppVersion uint32
	EngineName uintptr
	EngineVer  uint32
	APIVersion uint32
}

type vkInstanceCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	AppInfo    *vkApplicationInfo
	LayerCount uint32
	Layers     uintptr
	ExtCount   uint32
	Exts       uintptr
}

type vkDeviceQueueCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	Family     uint32
	Count      uint32
	Priorities *float32
}

type vkDeviceCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	QueueCount uint32
	Queues     *vkDeviceQueueCreateInfo
	LayerCount uint32
	Layers     uintptr
	ExtCount   uint32
	Exts       uintptr
	Features   uintptr
}

func cName(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func threads() int {
	d, _ := os.ReadDir("/proc/self/task")
	return len(d)
}

// TestVulkan is the de-risking proof: dlopen libvulkan.so.1, then
// vkEnumerateInstanceExtensionProperties through vkGetInstanceProcAddr.
// With an ICD installed (lavapipe here) it goes on to an instance, the
// physical devices and a device, then signals the process while the
// driver's own threads (made by C, not by Go) exist.
func TestVulkan(t *testing.T) {
	vk, err := Open("libvulkan.so.1", RTLD_NOW)
	if err != nil {
		t.Skip("no Vulkan loader:", err)
	}
	gipa := sym(t, vk, "vkGetInstanceProcAddr")
	proc := func(inst uintptr, name string) uintptr {
		n := cstr(name)
		a := Call(gipa, inst, uintptr(unsafe.Pointer(&n[0])))
		runtime.KeepAlive(n)
		if a == 0 {
			t.Fatalf("vkGetInstanceProcAddr(%s) = NULL", name)
		}
		return a
	}

	var ver uint32
	Call(proc(0, "vkEnumerateInstanceVersion"), uintptr(unsafe.Pointer(&ver)))
	t.Logf("loader instance version %d.%d.%d", ver>>22, ver>>12&0x3ff, ver&0xfff)

	enum := proc(0, "vkEnumerateInstanceExtensionProperties")
	var n uint32
	if r := int32(Call(enum, 0, uintptr(unsafe.Pointer(&n)), 0)); r != 0 {
		t.Fatalf("vkEnumerateInstanceExtensionProperties = %d", r)
	}
	props := make([]vkExtensionProperties, n)
	if n > 0 {
		if r := int32(Call(enum, 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&props[0])))); r != 0 && r != 5 /* VK_INCOMPLETE */ {
			t.Fatalf("vkEnumerateInstanceExtensionProperties = %d", r)
		}
	}
	names := map[string]bool{}
	for _, p := range props[:n] {
		names[cName(p.Name[:])] = true
		t.Logf("  %s v%d", cName(p.Name[:]), p.SpecVersion)
	}
	t.Logf("%d instance extensions; VK_KHR_wayland_surface %v, VK_KHR_surface %v",
		n, names["VK_KHR_wayland_surface"], names["VK_KHR_surface"])

	app := &vkApplicationInfo{APIVersion: 1<<22 | 1<<12} // 1.1
	ci := &vkInstanceCreateInfo{SType: 1, AppInfo: app}
	var inst uintptr
	if r := int32(Call(proc(0, "vkCreateInstance"), uintptr(unsafe.Pointer(ci)), 0, uintptr(unsafe.Pointer(&inst)))); r != 0 {
		t.Skipf("vkCreateInstance = %d (no usable ICD)", r)
	}
	runtime.KeepAlive(ci)
	defer Call(proc(inst, "vkDestroyInstance"), inst, 0)

	var nd uint32
	enumDev := proc(inst, "vkEnumeratePhysicalDevices")
	Call(enumDev, inst, uintptr(unsafe.Pointer(&nd)), 0)
	if nd == 0 {
		t.Skip("no physical devices")
	}
	devs := make([]uintptr, nd)
	Call(enumDev, inst, uintptr(unsafe.Pointer(&nd)), uintptr(unsafe.Pointer(&devs[0])))
	getProps := proc(inst, "vkGetPhysicalDeviceProperties")
	pbuf := make([]byte, 1024) // VkPhysicalDeviceProperties is 824 bytes
	for _, d := range devs[:nd] {
		Call(getProps, d, uintptr(unsafe.Pointer(&pbuf[0])))
		api := *(*uint32)(unsafe.Pointer(&pbuf[0]))
		t.Logf("physical device %q, type %d, API %d.%d", cName(pbuf[20:276]), *(*uint32)(unsafe.Pointer(&pbuf[16])), api>>22, api>>12&0x3ff)
	}

	enumDevExt := proc(inst, "vkEnumerateDeviceExtensionProperties")
	var ne uint32
	Call(enumDevExt, devs[0], 0, uintptr(unsafe.Pointer(&ne)), 0)
	dprops := make([]vkExtensionProperties, ne+1)
	Call(enumDevExt, devs[0], 0, uintptr(unsafe.Pointer(&ne)), uintptr(unsafe.Pointer(&dprops[0])))
	var want []string
	for _, p := range dprops[:ne] {
		switch nm := cName(p.Name[:]); nm {
		case "VK_KHR_swapchain", "VK_KHR_external_memory_fd", "VK_EXT_external_memory_dma_buf",
			"VK_EXT_image_drm_format_modifier", "VK_KHR_external_semaphore_fd", "VK_KHR_timeline_semaphore",
			"VK_KHR_dynamic_rendering", "VK_KHR_synchronization2", "VK_EXT_external_memory_host",
			"VK_KHR_external_fence_fd", "VK_EXT_descriptor_indexing", "VK_KHR_push_descriptor":
			want = append(want, nm)
		}
	}
	t.Logf("%d device extensions; presentation-relevant: %v", ne, want)

	before := threads()
	prio := float32(1)
	qci := &vkDeviceQueueCreateInfo{SType: 2, Count: 1, Priorities: &prio}
	dci := &vkDeviceCreateInfo{SType: 3, QueueCount: 1, Queues: qci}
	var dev uintptr
	if r := int32(Call(proc(inst, "vkCreateDevice"), devs[0], uintptr(unsafe.Pointer(dci)), 0, uintptr(unsafe.Pointer(&dev)))); r != 0 {
		t.Fatalf("vkCreateDevice = %d", r)
	}
	runtime.KeepAlive(dci)
	defer Call(proc(inst, "vkDestroyDevice"), dev, 0)
	after := threads()
	t.Logf("threads: %d before vkCreateDevice, %d after (C-created driver threads: %d)", before, after, after-before)

	// Process-directed signals can land on driver threads, which have no
	// g. With iscgo set the runtime handles them through an extra M.
	ch := make(chan os.Signal, 64)
	signal.Notify(ch, syscall.SIGUSR1)
	defer signal.Stop(ch)
	for i := 0; i < 200; i++ {
		syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	}
	got := 0
	timeout := time.After(2 * time.Second)
loop:
	for {
		select {
		case <-ch:
			got++
		case <-time.After(100 * time.Millisecond):
			break loop
		case <-timeout:
			break loop
		}
	}
	runtime.GC()
	t.Logf("SIGUSR1 sent 200 times, %d delivered (signals coalesce), process alive", got)
	if got == 0 {
		t.Fatal("no signal delivered")
	}
}
