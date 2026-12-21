//go:build unix

package privilege

import "os"

func elevated() bool { return os.Geteuid() == 0 }
