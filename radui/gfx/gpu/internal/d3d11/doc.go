// Package d3d11 draws with Direct3D 11, which is a part of every Windows
// that Go runs on. It calls the system's libraries through package syscall,
// inside the app. It implements package device.
//
// The shaders are in the directory shaders, with what Microsoft's compiler
// made of them beside them.
package d3d11
