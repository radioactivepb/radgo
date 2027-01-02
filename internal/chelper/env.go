//go:build linux && (amd64 || arm64)

package chelper

import (
	"slices"
	"strings"
)

// The variables that ld.so, the Vulkan loader and the drivers read. The
// helper gets no others: not the app's secrets, no LD_PRELOAD, and none of
// the switches of overlays such as MangoHud's, which are for programs with
// a window. VK_INSTANCE_LAYERS still works, for the validation layer. Nor
// does the helper learn of a display, since it never opens a window.
var (
	envNames = []string{
		"HOME", "TMPDIR", "LD_LIBRARY_PATH", "DRI_PRIME", "DRIRC_CONFIGDIR", "NODEVICE_SELECT",
		"XDG_RUNTIME_DIR", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_CONFIG_DIRS",
		"XDG_DATA_HOME", "XDG_DATA_DIRS",
	}
	envPrefixes = []string{
		"VK_", "DISABLE_", // the loader; layers that are on unless switched off
		"MESA_", "LIBGL_", "GALLIUM_", "GALLIVM_", "NIR_", "LP_", // Mesa
		"RADV_", "ACO_", "AMD_", "INTEL_", "ANV_", "NVK_", "NOUVEAU_", "V3DV_", "V3D_", "PAN_", "PANVK_", "TU_", "VN_",
		"__GL_", "__VK_", "__NV_", // NVIDIA
		"LIBVA_", "NVD_", // VA-API and its driver for NVIDIA
	}
)

func environment(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(s string) bool {
		name, _, _ := strings.Cut(s, "=")
		return !slices.Contains(envNames, name) &&
			!slices.ContainsFunc(envPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
	})
}
