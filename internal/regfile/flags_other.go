//go:build !unix

package regfile

import "os"

const flags = os.O_RDONLY
