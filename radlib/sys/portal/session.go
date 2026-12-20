//go:build unix

package portal

import (
	"context"
	"errors"
	"sync"
)

// Session is a portal session: the long-lived state of a global
// shortcut binding, a screen cast or an input capture. Close ends it.
type Session struct {
	p      *Portal
	Handle string // the session's object path
	once   sync.Once
	stops  []func()
}

// createSession calls iface.CreateSession and returns the session.
func (p *Portal) createSession(ctx context.Context, iface string, opts map[string]any) (*Session, error) {
	if opts == nil {
		opts = map[string]any{}
	}
	opts["session_handle_token"] = p.newToken()
	res, err := p.request(ctx, iface, "CreateSession", "a{sv}", opts)
	if err != nil {
		return nil, err
	}
	h, _ := res["session_handle"].(string)
	if h == "" {
		return nil, errors.New("portal: no session handle")
	}
	return &Session{p: p, Handle: h}, nil
}

// Close ends the session.
func (s *Session) Close() error {
	var err error
	s.once.Do(func() {
		for _, stop := range s.stops {
			stop()
		}
		_, err = s.p.call(context.Background(), busName, s.Handle, "org.freedesktop.portal.Session", "Close", "")
	})
	return err
}
