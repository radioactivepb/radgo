//go:build windows

package assoc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Open opens a URL or file with its default handler, through the shell's
// "open" verb (ShellExecute), as Explorer does on a double click. It
// returns once the shell has started the handler. Registering file types
// is not supported on Windows yet (Register returns ErrUnsupported).
func Open(ctx context.Context, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if target == "" || strings.ContainsRune(target, 0) {
		return errors.New("assoc: open: invalid target")
	}
	if err := win32.ShellExecute(0, "open", target, "", "", win32.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("assoc: open %s: %w", target, err)
	}
	return nil
}
