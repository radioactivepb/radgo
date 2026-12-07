//go:build unix

package portal

import (
	"context"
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
