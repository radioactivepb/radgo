//go:build !unix

package lsp

// planted is for Unix, where the mode and the owner tell it.
func planted(dir, name string) bool { return false }
