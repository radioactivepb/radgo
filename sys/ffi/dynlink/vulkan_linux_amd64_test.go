//go:build linux && amd64

package dynlink_test

import (
	"errors"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink/internal/vkprobe"
)

// TestVulkan is the de-risking proof: dlopen libvulkan.so.1, enumerate
// instance extensions, then with a driver installed (lavapipe in CI)
// create an instance and a device, and signal the process while the
// driver's own threads exist. It skips without a Vulkan driver, or fails
// with RADLIB_FFI_LIVE=require.
func TestVulkan(t *testing.T) {
	r, err := vkprobe.Run()
	if errors.Is(err, vkprobe.ErrNoVulkan) {
		if r != nil {
			t.Logf("loader %s, %d instance extensions", r.LoaderVersion, len(r.InstanceExts))
		}
		skip, _ := liveSkip(t)
		skip(err) // a failure with RADLIB_FFI_LIVE=require
	}
	if err != nil {
		t.Fatal(err)
	}
	defer r.DestroyInstance()
	defer r.DestroyDevice()
	t.Logf("loader %s, %d instance extensions, wayland surface %v", r.LoaderVersion, len(r.InstanceExts), slices.Contains(r.InstanceExts, "VK_KHR_wayland_surface"))
	var want []string
	for _, e := range []string{"VK_KHR_swapchain", "VK_KHR_external_memory_fd", "VK_EXT_external_memory_dma_buf",
		"VK_EXT_external_memory_host", "VK_EXT_image_drm_format_modifier", "VK_KHR_external_semaphore_fd"} {
		if slices.Contains(r.DeviceExts, e) {
			want = append(want, e)
		}
	}
	t.Logf("device %q API %s; %d device extensions; of note: %v", r.Device, r.DeviceAPI, len(r.DeviceExts), want)
	t.Logf("threads: %d before vkCreateDevice, %d after", r.ThreadsBefore, r.ThreadsAfter)

	ch := make(chan os.Signal, 64)
	signal.Notify(ch, syscall.SIGUSR1)
	defer signal.Stop(ch)
	for i := 0; i < 200; i++ {
		syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	}
	select {
	case <-ch:
	case <-time.After(testutil.Scale(2 * time.Second)):
		t.Fatal("no signal delivered")
	}
	runtime.GC()
}
