package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// Lock is an exclusive write lock held on a resource.
type Lock struct {
	// Path is the locked resource, in the form of Resource.Path.
	Path string
	// Token is the lock token, such as "opaquelocktoken:..." or
	// "urn:uuid:...", without angle brackets. Put it in
	// Conditions.LockToken to write the locked resource.
	Token string
	// Timeout is how long the server keeps the lock without a refresh;
	// -1 means infinite and 0 that the server did not say.
	Timeout time.Duration
	// Depth is Depth0, or DepthInfinity for a collection and all its
	// members.
	Depth Depth
}

// LockOptions are the optional parts of Lock.
type LockOptions struct {
	// Owner describes who holds the lock, as text (DAV:owner), shown to
	// other users. Empty means none.
	Owner string
	// Timeout is the timeout to ask for. Zero means the server's default.
	Timeout time.Duration
	// Depth is Depth0 (the zero value) or DepthInfinity.
	Depth Depth
	// Cond are preconditions on the resource.
	Cond Conditions
}

func timeoutHeader(d time.Duration) string {
	if d < 0 {
		return "Infinite"
	}
	return "Second-" + strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

// Lock takes an exclusive write lock on p (RFC 4918 section 9.10). A p
// that does not exist yet is created empty by most servers. Other
// clients then get ErrLocked when they write p without the token. Refresh
// the lock with RefreshLock before Timeout runs out, and release it with
// Unlock. When the answer has a Lock-Token header but a body that cannot
// be read, the Lock is still returned, with Timeout 0, so the token is not
// lost. opt may be nil.
func (c *Client) Lock(ctx context.Context, p string, opt *LockOptions) (*Lock, error) {
	var o LockOptions
	if opt != nil {
		o = *opt
	}
	var w davxml.Writer
	w.Start(davxml.DAV("lockinfo"))
	w.Start(davxml.DAV("lockscope"))
	w.Empty(davxml.DAV("exclusive"))
	w.End()
	w.Start(davxml.DAV("locktype"))
	w.Empty(davxml.DAV("write"))
	w.End()
	if o.Owner != "" {
		w.Elem(davxml.DAV("owner"), o.Owner)
	}
	w.End()
	req, err := c.request(ctx, "LOCK", p, w.Bytes())
	if err != nil {
		return nil, err
	}
	if o.Depth == DepthInfinity {
		req.Header.Set("Depth", "infinity")
	} else {
		req.Header.Set("Depth", "0")
	}
	if o.Timeout != 0 {
		req.Header.Set("Timeout", timeoutHeader(o.Timeout))
	}
	if err := c.setConditions(req.Header, &o.Cond); err != nil {
		return nil, err
	}
	l, err := c.lockRequest(ctx, req, p, "")
	if err != nil {
		return nil, err
	}
	if l.Depth != DepthInfinity {
		l.Depth = o.Depth
	}
	return l, nil
}

// lockRequest sends a LOCK and reads the lock from its answer. want is
// the token expected on a refresh ("" for a new lock).
func (c *Client) lockRequest(ctx context.Context, req *http.Request, p, want string) (*Lock, error) {
	resp, err := c.send(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, c.failure(resp, "LOCK", p)
	}
	defer resp.Body.Close()
	tok := want
	if want == "" {
		tok = strings.Trim(strings.TrimSpace(resp.Header.Get("Lock-Token")), "<>")
	}
	l := &Lock{Path: c.refOf(resp.Request.URL), Token: tok}
	b, err := io.ReadAll(&countReader{r: resp.Body, n: c.lim.body})
	var locks []activeLock
	if err == nil {
		locks, err = parseLockDiscovery(b, &c.lim)
	}
	if err != nil {
		if tok != "" {
			// The server holds the lock: keep its token so the caller can
			// use and release it, with the timeout unknown.
			return l, nil
		}
		return nil, fmt.Errorf("webdav: LOCK %s: %w", p, err)
	}
	for _, a := range locks {
		if tok == "" && len(locks) == 1 {
			l.Token = a.token
		}
		if a.token == l.Token {
			l.Timeout, l.Depth = a.timeout, a.depth
		}
	}
	if l.Token == "" {
		return nil, fmt.Errorf("webdav: LOCK %s: %w: no lock token", p, ErrBadResponse)
	}
	return l, nil
}

// RefreshLock renews l before its timeout runs out, asking for the same
// timeout, and updates l.Timeout from the answer.
func (c *Client) RefreshLock(ctx context.Context, l *Lock) error {
	req, err := c.request(ctx, "LOCK", l.Path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("If", "(<"+l.Token+">)")
	if l.Timeout != 0 {
		req.Header.Set("Timeout", timeoutHeader(l.Timeout))
	}
	n, err := c.lockRequest(ctx, req, l.Path, l.Token)
	if err != nil {
		return err
	}
	if n.Timeout != 0 {
		l.Timeout = n.Timeout
	}
	return nil
}

// Unlock releases l.
func (c *Client) Unlock(ctx context.Context, l *Lock) error {
	req, err := c.request(ctx, "UNLOCK", l.Path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Lock-Token", "<"+l.Token+">")
	resp, err := c.send(ctx, req)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return statusError(resp, "UNLOCK", l.Path)
	}
	drain(resp)
	return nil
}

type activeLock struct {
	token   string
	timeout time.Duration
	depth   Depth
}

// parseLockDiscovery reads the DAV:activelock elements of a LOCK answer
// (a DAV:prop holding DAV:lockdiscovery). An empty body gives none.
func parseLockDiscovery(b []byte, lim *limits) ([]activeLock, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	t := newTokens(bytes.NewReader(b), lim)
	root, err := t.root()
	if err != nil {
		return nil, err
	}
	if !isDAV(root.Name, "prop") {
		return nil, fmt.Errorf("%w: LOCK answer root is %s, not DAV:prop", ErrBadResponse, condString(root.Name))
	}
	var out []activeLock
	var cur *activeLock
	for depth := 1; depth > 0; {
		tok, err := t.next()
		if err != nil {
			return nil, err
		}
		switch v := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case isDAV(v.Name, "activelock"):
				out = append(out, activeLock{depth: Depth0})
				cur = &out[len(out)-1]
			case cur != nil && isDAV(v.Name, "timeout"):
				s, err := t.text(lim.prop)
				if err != nil {
					return nil, err
				}
				depth--
				cur.timeout = parseTimeout(s)
			case cur != nil && isDAV(v.Name, "depth"):
				s, err := t.text(lim.prop)
				if err != nil {
					return nil, err
				}
				depth--
				if strings.EqualFold(strings.TrimSpace(s), "infinity") {
					cur.depth = DepthInfinity
				}
			case cur != nil && isDAV(v.Name, "locktoken"):
				hs, err := t.inner(lim.prop)
				if err != nil {
					return nil, err
				}
				depth--
				if h := hrefsIn(hs); len(h) > 0 {
					cur.token = h[0]
				}
			case isDAV(v.Name, "owner"), isDAV(v.Name, "lockroot"):
				if err := t.skip(); err != nil {
					return nil, err
				}
				depth--
			}
		case xml.EndElement:
			depth--
			if isDAV(v.Name, "activelock") {
				cur = nil
			}
		}
	}
	return out, nil
}

// parseTimeout reads "Second-N" or "Infinite"; 0 when neither.
func parseTimeout(s string) time.Duration {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "Infinite") {
		return -1
	}
	if n, ok := strings.CutPrefix(s, "Second-"); ok {
		v, err := strconv.ParseInt(n, 10, 64)
		if err == nil && v > 0 {
			if v > int64((1<<63-1)/time.Second) {
				return -1
			}
			return time.Duration(v) * time.Second
		}
	}
	return 0
}
