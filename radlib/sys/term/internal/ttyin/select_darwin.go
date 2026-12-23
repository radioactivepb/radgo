package ttyin

import "syscall"

func doSelect(n int, r *syscall.FdSet) error {
	return syscall.Select(n, r, nil, nil, nil)
}
