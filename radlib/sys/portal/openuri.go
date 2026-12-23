//go:build unix

package portal

import (
	"context"
	"os"
	"strings"
)

// OpenURI opens uri (http, https, mailto and other schemes; not file)
// in the user's preferred application. parent identifies the window, as
// FileOptions.Parent does. With ask, the user picks the application.
func (p *Portal) OpenURI(ctx context.Context, parent, uri string, ask bool) error {
	opts := map[string]any{}
	if ask {
		opts["ask"] = true
	}
	if strings.HasPrefix(strings.ToLower(uri), "file:") {
		return &Error{Name: "radlib.portal.FileURI", Message: "OpenURI does not open file: URIs"}
	}
	_, err := p.request(ctx, "org.freedesktop.portal.OpenURI", "OpenURI", "ssa{sv}", opts, parent, uri)
	return err
}

// OpenLocalFile opens a local file in the user's preferred application
// for its type, passing the open file rather than its path so it works
// from inside a sandbox. With ask, the user picks the application.
func (p *Portal) OpenLocalFile(ctx context.Context, parent string, f *os.File, ask bool) error {
	opts := map[string]any{}
	if ask {
		opts["ask"] = true
	}
	_, err := p.request(ctx, "org.freedesktop.portal.OpenURI", "OpenFile", "sha{sv}", opts, parent, f)
	return err
}

// OpenDirectory shows the folder holding the open file f in the file
// manager, with f selected where the file manager supports it (as a
// "Show in folder" command does); f may also be a folder, which is then
// shown in its parent. Like OpenLocalFile it passes the open file, so it
// works from inside a sandbox. It needs version 3 of the OpenURI portal.
func (p *Portal) OpenDirectory(ctx context.Context, parent string, f *os.File) error {
	_, err := p.request(ctx, "org.freedesktop.portal.OpenURI", "OpenDirectory", "sha{sv}", map[string]any{}, parent, f)
	return err
}
