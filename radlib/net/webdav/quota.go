package webdav

import (
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// Quota returns the bytes used by and still available to collection p
// (RFC 4331), each -1 when the server does not report it.
func (c *Client) Quota(ctx context.Context, p string) (used, available int64, err error) {
	rs, err := c.PropFind(ctx, p, Depth0, []xml.Name{davxml.DAV("quota-used-bytes"), davxml.DAV("quota-available-bytes")})
	if err != nil {
		return -1, -1, err
	}
	used, available = -1, -1
	for _, r := range rs {
		if trimSlash(r.Path) != trimSlash(rs[0].Path) {
			continue
		}
		if v, ok := numProp(r, "quota-used-bytes"); ok {
			used = v
		}
		if v, ok := numProp(r, "quota-available-bytes"); ok {
			available = v
		}
	}
	return used, available, nil
}

func numProp(r *Resource, local string) (int64, bool) {
	p := r.Prop(davxml.DAV(local))
	if p == nil || (p.StatusCode != 0 && p.StatusCode/100 != 2) { // 0: the server sent no status
		return 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(p.Text()), 10, 64)
	return v, err == nil && v >= 0
}

// CurrentUserPrincipal returns the principal URL of the signed-in user
// (RFC 5397), in the form of Resource.Path, from a PROPFIND on the
// endpoint. It returns an error matching ErrNotFound when the server
// does not report one.
func (c *Client) CurrentUserPrincipal(ctx context.Context) (string, error) {
	name := davxml.DAV("current-user-principal")
	rs, err := c.PropFind(ctx, "", Depth0, []xml.Name{name})
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		if h := r.Hrefs(name); len(h) > 0 {
			return h[0], nil
		}
	}
	return "", fmt.Errorf("webdav: no current-user-principal: %w", ErrNotFound)
}
