//go:build unix && !linux

package elevate

import "os"

func isElevated() bool { return os.Geteuid() == 0 }
