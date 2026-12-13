//go:build linux && amd64

// Command vkdemo runs the Vulkan smoke test (rc-check.sh runs it under a
// candidate Go release). It exits 0 on success, 2 when no driver is
// installed, 1 on failure.
//
// EXPERIMENTAL, WORK IN PROGRESS: internal test helper for sys/ffi/dynlink.
//
// Experimental: part of the sys/ffi/dynlink experiment.
package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	_ "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink"
	"git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink/internal/vkprobe"
)

func main() {
	r, err := vkprobe.Run()
	if errors.Is(err, vkprobe.ErrNoVulkan) {
		fmt.Println("vkdemo: skipped:", err)
		os.Exit(2)
	}
	if err != nil {
		fmt.Println("vkdemo: FAIL:", err)
		os.Exit(1)
	}
	runtime.GC()
	fmt.Printf("vkdemo: %s, loader %s, %d instance extensions; device %q API %s, %d device extensions, %d driver threads\n",
		runtime.Version(), r.LoaderVersion, len(r.InstanceExts), r.Device, r.DeviceAPI, len(r.DeviceExts), r.ThreadsAfter-r.ThreadsBefore)
	r.DestroyDevice()
	r.DestroyInstance()
	fmt.Println("vkdemo: ok")
}
