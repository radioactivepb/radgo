//go:build amd64 || arm64

package paint

import (
	"bytes"
	"os"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

// validate turns on the validation layers, if they are installed, for this
// and all later devices: once, so that tests can run in parallel.
var validate = sync.OnceFunc(func() {
	b, err := os.ReadFile("/usr/share/vulkan/explicit_layer.d/VkLayer_khronos_validation.json")
	if err != nil {
		return
	}
	os.Setenv("VK_INSTANCE_LAYERS", "VK_LAYER_KHRONOS_validation")
	if bytes.Contains(b, []byte(`"api_version": "1.3`)) {
		os.Setenv("VK_LAYER_ENABLES", "VK_VALIDATION_FEATURE_ENABLE_SYNCHRONIZATION_VALIDATION_EXT")
	} else {
		os.Setenv("VK_LAYER_VALIDATE_SYNC", "1") // newer ones complain about the other name
	}
})

func openDevice(name string, checked bool, log func(string)) (device.Device, error) {
	if checked {
		validate()
	}
	d, err := vulkan.Open(vulkan.Options{Software: true, Name: name, Log: func(s string) {
		if strings.Contains(s, "VUID") || strings.Contains(s, "Validation") {
			log(s)
		}
	}})
	if err != nil {
		return nil, err // not a nil *vulkan.Device
	}
	return d, nil
}
