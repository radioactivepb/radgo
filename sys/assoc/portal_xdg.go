//go:build unix && !darwin

package assoc

import (
	"context"
	"os"
	"strings"

	"git.radon.win/radon/radlib-go/sys/portal"
)

func openPortal(ctx context.Context, target string) error {
	p, err := portal.Open()
	if err != nil {
		return err
	}
	defer p.Close()
	if strings.HasPrefix(target, "/") || strings.HasPrefix(target, "file:") {
		path := strings.TrimPrefix(target, "file://")
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		return p.OpenLocalFile(ctx, "", f, false)
	}
	return p.OpenURI(ctx, "", target, false)
}
