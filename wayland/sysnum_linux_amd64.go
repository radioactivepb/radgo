//go:build linux

package wayland

// The syscall package's amd64 table predates memfd_create.
const sysMemfdCreate = 319
