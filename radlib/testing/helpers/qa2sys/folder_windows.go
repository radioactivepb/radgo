//go:build windows

package main

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

func init() {
	extra["folder"] = func([]string) {
		p, err := win32.BrowseForFolder(0, "qa2sys: pick a folder")
		fmt.Printf("folder: %q err: %v\n", p, err)
	}
}
