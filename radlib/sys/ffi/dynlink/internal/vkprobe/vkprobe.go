//go:build linux && amd64

// Package vkprobe is the Vulkan smoke test shared by dynlink's tests and
// the vkdemo program that rc-check.sh runs under a candidate Go release:
// load libvulkan.so.1, list instance extensions, create an instance and a
// device on the first physical device.
//
// EXPERIMENTAL, WORK IN PROGRESS: internal test helper for sys/ffi/dynlink.
//
// Experimental: part of the sys/ffi/dynlink experiment.
package vkprobe

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

// ErrNoVulkan means the loader or a usable driver is missing.
var ErrNoVulkan = errors.New("vkprobe: no Vulkan loader or driver")

type extensionProperties struct {
	Name        [256]byte
	SpecVersion uint32
}

type applicationInfo struct {
	SType      uint32
	PNext      uintptr
	AppName    uintptr
	AppVersion uint32
	EngineName uintptr
	EngineVer  uint32
	APIVersion uint32
}

type instanceCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	AppInfo    *applicationInfo
	LayerCount uint32
	Layers     uintptr
	ExtCount   uint32
	Exts       uintptr
}

type deviceQueueCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	Family     uint32
	Count      uint32
	Priorities *float32
}

type deviceCreateInfo struct {
	SType      uint32
	PNext      uintptr
	Flags      uint32
	QueueCount uint32
	Queues     *deviceQueueCreateInfo
	LayerCount uint32
	Layers     uintptr
	ExtCount   uint32
	Exts       uintptr
	Features   uintptr
}

// Result is what Run found.
type Result struct {
	LoaderVersion   string
	InstanceExts    []string
	Device          string
	DeviceAPI       string
	DeviceExts      []string
	ThreadsBefore   int
	ThreadsAfter    int // after vkCreateDevice: the driver's own threads
	DestroyDevice   func()
	DestroyInstance func()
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

func ver(v uint32) string { return fmt.Sprintf("%d.%d.%d", v>>22, v>>12&0x3ff, v&0xfff) }

// Run creates an instance and a device and leaves both alive; call
// DestroyDevice and DestroyInstance when done.
func Run() (*Result, error) {
	vk, err := ffi.Open("libvulkan.so.1", ffi.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoVulkan, err)
	}
	gipa := vk.MustSym("vkGetInstanceProcAddr")
	proc := func(inst uintptr, name string) uintptr {
		n := ffi.CString(name)
		var f ffi.Frame
		f.Int(inst).Ptr(unsafe.Pointer(&n[0])).Call(gipa)
		return f.R0
	}
	r := &Result{}
	var v uint32
	ffi.Call(proc(0, "vkEnumerateInstanceVersion"), uintptr(unsafe.Pointer(&v)))
	r.LoaderVersion = ver(v)

	enum := proc(0, "vkEnumerateInstanceExtensionProperties")
	var n uint32
	if rc := int32(ffi.Call(enum, 0, uintptr(unsafe.Pointer(&n)), 0)); rc != 0 {
		return nil, fmt.Errorf("vkEnumerateInstanceExtensionProperties = %d", rc)
	}
	props := make([]extensionProperties, n+1)
	ffi.Call(enum, 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&props[0])))
	for _, p := range props[:n] {
		r.InstanceExts = append(r.InstanceExts, cName(p.Name[:]))
	}

	ci := &instanceCreateInfo{SType: 1, AppInfo: &applicationInfo{APIVersion: 1<<22 | 3<<12}} // 1.3
	var inst uintptr
	if rc := int32(ffi.Call(proc(0, "vkCreateInstance"), uintptr(unsafe.Pointer(ci)), 0, uintptr(unsafe.Pointer(&inst)))); rc != 0 {
		return r, fmt.Errorf("%w: vkCreateInstance = %d", ErrNoVulkan, rc)
	}
	r.DestroyInstance = func() { ffi.Call(proc(inst, "vkDestroyInstance"), inst, 0) }

	var nd uint32
	enumDev := proc(inst, "vkEnumeratePhysicalDevices")
	ffi.Call(enumDev, inst, uintptr(unsafe.Pointer(&nd)), 0)
	if nd == 0 {
		return r, fmt.Errorf("%w: no physical devices", ErrNoVulkan)
	}
	devs := make([]uintptr, nd)
	ffi.Call(enumDev, inst, uintptr(unsafe.Pointer(&nd)), uintptr(unsafe.Pointer(&devs[0])))
	pbuf := make([]byte, 1024) // VkPhysicalDeviceProperties is 824 bytes
	ffi.Call(proc(inst, "vkGetPhysicalDeviceProperties"), devs[0], uintptr(unsafe.Pointer(&pbuf[0])))
	r.Device = cName(pbuf[20:276])
	r.DeviceAPI = ver(*(*uint32)(unsafe.Pointer(&pbuf[0])))

	enumDevExt := proc(inst, "vkEnumerateDeviceExtensionProperties")
	var ne uint32
	ffi.Call(enumDevExt, devs[0], 0, uintptr(unsafe.Pointer(&ne)), 0)
	dprops := make([]extensionProperties, ne+1)
	ffi.Call(enumDevExt, devs[0], 0, uintptr(unsafe.Pointer(&ne)), uintptr(unsafe.Pointer(&dprops[0])))
	for _, p := range dprops[:ne] {
		r.DeviceExts = append(r.DeviceExts, cName(p.Name[:]))
	}

	r.ThreadsBefore = threads()
	prio := float32(1)
	dci := &deviceCreateInfo{SType: 3, QueueCount: 1, Queues: &deviceQueueCreateInfo{SType: 2, Count: 1, Priorities: &prio}}
	var dev uintptr
	if rc := int32(ffi.Call(proc(inst, "vkCreateDevice"), devs[0], uintptr(unsafe.Pointer(dci)), 0, uintptr(unsafe.Pointer(&dev)))); rc != 0 {
		return r, fmt.Errorf("vkCreateDevice = %d", rc)
	}
	r.ThreadsAfter = threads()
	r.DestroyDevice = func() { ffi.Call(proc(inst, "vkDestroyDevice"), dev, 0) }
	return r, nil
}
