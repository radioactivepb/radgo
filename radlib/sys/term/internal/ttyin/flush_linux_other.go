//go:build linux && !(386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x)

package ttyin

// flushInput does nothing on Linux architectures with another TCFLSH.
func flushInput(fd int) {}
