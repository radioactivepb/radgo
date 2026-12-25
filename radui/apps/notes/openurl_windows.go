//go:build windows

package main

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// openURL shows a link in the default browser. Callers pass only http,
// https and mailto links (see webLink) and the program's own file: URLs;
// assoc.Open escapes what a handler's command line would misread.
func openURL(u string) {
	go func() {
		if err := assoc.Open(context.Background(), u); err != nil {
			log.Print(err)
		}
	}()
}
