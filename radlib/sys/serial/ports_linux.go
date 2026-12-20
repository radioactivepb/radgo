//go:build linux

package serial

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func ports() ([]string, error) {
	const class = "/sys/class/tty"
	ents, err := os.ReadDir(class)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range ents {
		dir := filepath.Join(class, e.Name())
		drv, err := os.Readlink(filepath.Join(dir, "device", "driver"))
		if err != nil {
			continue // virtual terminals and ptys have no device driver
		}
		if filepath.Base(drv) == "serial8250" {
			// Legacy UART slots exist whether or not hardware is fitted;
			// type 0 means no UART was detected (as setserial reports).
			t, err := os.ReadFile(filepath.Join(dir, "type"))
			if err != nil || strings.TrimSpace(string(t)) == "0" {
				continue
			}
		}
		out = append(out, "/dev/"+e.Name())
	}
	sort.Strings(out)
	return out, nil
}
