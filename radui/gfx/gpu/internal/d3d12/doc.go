// Package d3d12 draws with Direct3D 12, on 64-bit Windows from version 10 on.
// It implements package device as package d3d11 does, with the same compiled
// shaders, and calls the system's libraries through package syscall.
//
// Direct3D 12 never touches a window, since after one of its frames GDI, and
// so the CPU renderer, could not draw there again. A [device.WindowChain] hands its
// pictures to Direct3D 11 on the same card, which shows them.
package d3d12
