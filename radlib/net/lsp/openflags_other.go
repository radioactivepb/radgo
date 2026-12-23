//go:build !unix

package lsp

import "os"

// openFlags opens a file for reading.
const openFlags = os.O_RDONLY
