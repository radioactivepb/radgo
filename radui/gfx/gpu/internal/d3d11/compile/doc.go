// Command compile compiles the HLSL of package shaders with D3DCompile of
// the system's d3dcompiler_47.dll, so it needs Windows. From the top of the
// module:
//
//	go run ./radui/gfx/gpu/internal/d3d11/compile
//
// An argument names another directory of sources. The command writes
// <name>.dxbc beside them, and sources.sum, which a test compares with the
// sources.
package main
