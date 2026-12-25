//go:build unix && !darwin

package assoc

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

func openPortal(ctx context.Context, target string) error {
	path, isFile, err := portalTarget(target)
	if err != nil {
		return err
	}
	// A bus that accepts and never answers is given 2 seconds, as before.
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	p, err := portal.Open(cctx)
	cancel()
	if err != nil {
		return err
	}
	defer p.Close()
	if isFile {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		return p.OpenLocalFile(ctx, "", f, false)
	}
	return p.OpenURI(ctx, "", target, false)
}

// portalTarget tells a local file (an absolute or relative path, or a
// file: URL, decoded) from a URI for the portal, which takes the two
// through different calls.
func portalTarget(target string) (path string, isFile bool, err error) {
	if strings.HasPrefix(strings.ToLower(target), "file:") {
		u, err := url.Parse(target)
		if err != nil {
			return "", false, fmt.Errorf("assoc: open: %w", err)
		}
		if u.Host != "" && u.Host != "localhost" {
			return "", false, fmt.Errorf("assoc: open: %s is on another host", target)
		}
		return u.Path, true, nil
	}
	if u, err := url.Parse(target); err == nil && u.Scheme != "" {
		return "", false, nil
	}
	path, err = filepath.Abs(target)
	return path, err == nil, err
}
