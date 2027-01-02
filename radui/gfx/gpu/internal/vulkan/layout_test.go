//go:build linux && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

// compiler returns the C compiler and the folder with Vulkan's headers.
// VULKAN_HEADERS names another one than the system's.
func compiler(t *testing.T) (cc, include string) {
	t.Helper()
	dir := os.Getenv("VULKAN_HEADERS")
	if dir == "" {
		dir = "/usr/include"
	}
	if _, err := os.Stat(filepath.Join(dir, "vulkan/vulkan_core.h")); err != nil {
		missing(t, "no Vulkan headers")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		missing(t, "no C compiler")
	}
	return cc, dir
}

// TestLayout compares the structs in types.go with vulkan_core.h.
func TestLayout(t *testing.T) {
	cc, dir := compiler(t)
	var c, want strings.Builder
	c.WriteString("#include <stddef.h>\n#include <stdio.h>\n#include <vulkan/vulkan_core.h>\nint main(void) {\n")
	for _, v := range []any{
		applicationInfo{}, instanceCreateInfo{}, extensionProperties{}, physicalDeviceProperties{}, physicalDeviceLimits{},
		physicalDeviceProperties2{}, physicalDeviceDrmPropertiesEXT{}, physicalDeviceFeatures{}, physicalDeviceFeatures2{},
		physicalDeviceVulkan13Features{}, queueFamilyProperties{}, memoryType{}, memoryHeap{},
		physicalDeviceMemoryProperties{}, physicalDeviceExternalSemaphoreInfo{}, externalSemaphoreProperties{},
		deviceQueueCreateInfo{}, deviceCreateInfo{}, imageCreateInfo{}, memoryRequirements{}, memoryAllocateInfo{},
		memoryDedicatedAllocateInfo{}, imageSubresourceRange{}, imageViewCreateInfo{}, bufferCreateInfo{},
		shaderModuleCreateInfo{}, samplerCreateInfo{}, queryPoolCreateInfo{}, pipelineCacheCreateInfo{}, descriptorSetLayoutBinding{}, descriptorSetLayoutCreateInfo{}, pushConstantRange{},
		pipelineLayoutCreateInfo{}, pipelineShaderStageCreateInfo{}, pipelineVertexInputStateCreateInfo{},
		pipelineInputAssemblyStateCreateInfo{}, pipelineViewportStateCreateInfo{}, pipelineRasterizationStateCreateInfo{},
		pipelineMultisampleStateCreateInfo{}, pipelineColorBlendAttachmentState{}, pipelineColorBlendStateCreateInfo{},
		pipelineDynamicStateCreateInfo{}, pipelineRenderingCreateInfo{}, graphicsPipelineCreateInfo{},
		commandPoolCreateInfo{}, commandBufferAllocateInfo{}, commandBufferBeginInfo{}, fenceCreateInfo{},
		semaphoreCreateInfo{}, exportSemaphoreCreateInfo{}, semaphoreGetFdInfoKHR{}, imageMemoryBarrier{}, memoryBarrier{},
		imageSubresourceLayers{}, bufferImageCopy{}, imageCopy{}, renderingAttachmentInfo{}, renderingInfo{},
		descriptorImageInfo{}, descriptorBufferInfo{}, writeDescriptorSet{}, submitInfo{},
		externalMemoryImageCreateInfo{}, exportMemoryAllocateInfo{}, memoryGetFdInfoKHR{}, importMemoryFdInfoKHR{}, physicalDeviceIDProperties{},
		imageDrmFormatModifierListCreateInfoEXT{}, drmFormatModifierPropertiesListEXT{}, drmFormatModifierPropertiesEXT{},
		formatProperties2{}, physicalDeviceImageFormatInfo2{}, physicalDeviceExternalImageFormatInfo{},
		physicalDeviceImageDrmFormatModifierInfoEXT{}, imageFormatProperties{}, imageFormatProperties2{},
		externalMemoryProperties{}, externalImageFormatProperties{}, imageDrmFormatModifierPropertiesEXT{},
		imageDrmFormatModifierExplicitCreateInfoEXT{}, memoryFdPropertiesKHR{},
		imageSubresource{}, subresourceLayout{}, physicalDeviceDriverProperties{},
	} {
		typ := reflect.TypeOf(v)
		name := "Vk" + strings.ToUpper(typ.Name()[:1]) + typ.Name()[1:]
		fmt.Fprintf(&c, "printf(\"%s %%zu\\n\", sizeof(%s));\n", name, name)
		fmt.Fprintf(&want, "%s %d\n", name, typ.Size())
		for i := range typ.NumField() {
			f := typ.Field(i)
			if f.Name == "_" {
				continue
			}
			r := []rune(f.Name)
			r[0] = unicode.ToLower(r[0])
			fmt.Fprintf(&c, "printf(\"%s.%s %%zu\\n\", offsetof(%s, %s));\n", name, string(r), name, string(r))
			fmt.Fprintf(&want, "%s.%s %d\n", name, string(r), f.Offset)
		}
	}
	c.WriteString("}\n")
	src, exe := filepath.Join(t.TempDir(), "layout.c"), filepath.Join(t.TempDir(), "layout")
	if err := os.WriteFile(src, []byte(c.String()), 0o666); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-I", dir, "-o", exe, src).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(string(out), "\n")
	for i, w := range strings.Split(want.String(), "\n") {
		if i >= len(got) || got[i] != w {
			t.Errorf("Go has %q, C has %q", w, got[min(i, len(got)-1)])
		}
	}
}
