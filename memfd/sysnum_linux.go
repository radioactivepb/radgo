//go:build linux

package memfd

import "runtime"

// sysMemfdCreate is the memfd_create system call number, or 0 on an
// architecture this package does not know. The syscall package's tables
// predate memfd_create on most architectures, so the numbers are listed
// here.
var sysMemfdCreate = func() uintptr {
	switch runtime.GOARCH {
	case "amd64":
		return 319
	case "386":
		return 356
	case "arm":
		return 385
	case "arm64", "riscv64", "loong64":
		return 279
	case "ppc64", "ppc64le":
		return 360
	case "s390x":
		return 350
	case "mips", "mipsle":
		return 4354
	case "mips64", "mips64le":
		return 5314
	}
	return 0
}()
