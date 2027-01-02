// Package vaapi decodes video with VA-API, the interface that the drivers of
// Intel's and AMD's graphics cards had before Vulkan Video and that most still
// have. It is for cards without the latter. See DESIGN.md. The package is empty
// on other systems than Linux on amd64 and arm64.
package vaapi
