// Package vulkan draws frames of package device with Vulkan 1.3. The
// driver runs in the process of package chelper, so nothing here is cgo.
//
// It needs dynamic rendering (part of Vulkan 1.3) and the extension
// VK_KHR_push_descriptor, which Mesa's drivers and NVIDIA's have. It is
// for Linux on amd64 and arm64, and empty elsewhere.
//
// The shaders are in the folder shaders, in GLSL, with the compiled
// SPIR-V beside them. After a change run go generate; that needs
// glslangValidator. A test compares the two if it is installed.
package vulkan

//go:generate go test -run TestShaders -update
