package ttyin

import "syscall"

func doSelect(n int, r *syscall.FdSet) error {
	_, err := syscall.Select(n, r, nil, nil, nil)
	return err
}
