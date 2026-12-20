//go:build tools

// This file keeps the fzf binary's dependencies in go.mod and go.sum, so
// that "go build github.com/junegunn/fzf" works from this module.
package main

import (
	_ "github.com/junegunn/fzf/src"
	_ "github.com/junegunn/fzf/src/protector"
)
