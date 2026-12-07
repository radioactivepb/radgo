//go:build linux && amd64

package memfd

// The syscall package's amd64 table predates memfd_create.
const sysMemfdCreate = 319
