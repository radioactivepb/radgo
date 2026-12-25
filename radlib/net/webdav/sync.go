package webdav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// SyncOptions are the optional parts of Sync.
type SyncOptions struct {
	// Props are the properties to return for changed members. Nil means
	// DAV:getetag only.
	Props []xml.Name
	// Limit asks the server for at most this many changes (DAV:limit);
	// the server may return fewer and set Truncated. Zero means no limit.
	Limit int
}

// SyncResult is one sync-collection answer.
type SyncResult struct {
	// Token is the new sync token: keep it and pass it to the next Sync.
	Token string
	// Changed are the members created or changed since the old token,
	// with the asked properties. A member the server reported with a
	// status other than 2xx or 404 (403, say) is here too, with that
	// StatusCode and without properties: the token is past it, so it is
	// not reported again unless it changes again.
	Changed []*Resource
	// Removed are the Paths of members removed since the old token.
	Removed []string
	// Truncated reports that the server returned only part of the
	// changes (507 on the collection itself): call Sync again with Token.
	Truncated bool
}

// Sync asks for the changes to the members of collection p since token
// (RFC 6578 sync-collection, sync level 1). An empty token asks for all
// members. Members on origins the Client does not trust are left out.
//
// It returns an error matching ErrSyncTokenInvalid when the server no
// longer accepts token (403 or 409 with DAV:valid-sync-token, or 410):
// throw the token away and sync again from "". A server without
// sync-collection returns ErrNotDAV; then compare CS:getctag and list
// ETags with PropFind instead.
func (c *Client) Sync(ctx context.Context, p, token string, opt *SyncOptions) (*SyncResult, error) {
	var o SyncOptions
	if opt != nil {
		o = *opt
	}
	props := o.Props
	if props == nil {
		props = []xml.Name{davxml.DAV("getetag")}
	}
	var w davxml.Writer
	w.Start(davxml.DAV("sync-collection"))
	if token == "" {
		w.Empty(davxml.DAV("sync-token"))
	} else {
		w.Elem(davxml.DAV("sync-token"), token)
	}
	w.Elem(davxml.DAV("sync-level"), "1")
	if o.Limit > 0 {
		w.Start(davxml.DAV("limit"))
		w.Elem(davxml.DAV("nresults"), strconv.Itoa(o.Limit))
		w.End()
	}
	w.Start(davxml.DAV("prop"))
	for _, n := range props {
		w.Empty(n)
	}
	w.End()
	w.End()
	ms, base, err := c.multi(ctx, "REPORT", p, "0", w.Bytes(), nil)
	if err != nil {
		var se *StatusError
		if errors.As(err, &se) {
			se.syncReport = true
		}
		return nil, err
	}
	if ms.syncToken == "" {
		return nil, fmt.Errorf("webdav: REPORT %s: %w: sync-collection answer without a sync-token", p, ErrBadResponse)
	}
	res := &SyncResult{Token: ms.syncToken}
	if len(ms.responses) == 0 {
		return res, nil
	}
	rs, err := c.resources(ms, base)
	if err != nil {
		return nil, err
	}
	self := trimSlash(c.refOf(base))
	for _, r := range rs {
		switch {
		case trimSlash(r.Path) == self:
			if r.StatusCode == 507 {
				res.Truncated = true
			}
		case r.StatusCode == 404:
			res.Removed = append(res.Removed, r.Path)
		default:
			res.Changed = append(res.Changed, r)
		}
	}
	return res, nil
}
