//go:build unix

package portal_test

import (
	"context"
	"fmt"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// Ask the desktop for the user's colour scheme and let them pick a file,
// through the XDG desktop portal (works inside Flatpak).
func Example() {
	p, err := portal.Open()
	if err != nil {
		fmt.Println("no session bus:", err)
		return
	}
	defer p.Close()
	ctx := context.Background()

	scheme, err := p.ColorScheme(ctx)
	fmt.Println(scheme, err)
	stop := p.WatchColorScheme(func(s portal.ColorScheme) { fmt.Println("now", s) })
	defer stop()

	res, err := p.OpenFile(ctx, portal.FileOptions{Title: "Open a note"}, false)
	if err == portal.ErrCancelled {
		return
	}
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Paths)
}
