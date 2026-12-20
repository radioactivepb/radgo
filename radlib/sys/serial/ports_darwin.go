//go:build darwin

package serial

import (
	"path/filepath"
	"sort"
)

// ports lists the call-out devices (/dev/cu.*), which open without waiting
// for carrier detect. The matching /dev/tty.* devices are left out.
func ports() ([]string, error) {
	m, err := filepath.Glob("/dev/cu.*")
	if err != nil {
		return nil, err
	}
	sort.Strings(m)
	return m, nil
}
