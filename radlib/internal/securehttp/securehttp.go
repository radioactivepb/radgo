// Package securehttp keeps requests that must have TLS from going out in
// plain http.
package securehttp

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// ErrDowngrade is the error for a redirect from https to plain http.
var ErrDowngrade = errors.New("redirect to plain http refused")

// URL reports whether u is https, or http to "localhost" or a loopback IP
// address: the hosts net/http never sends through a proxy.
func URL(u *url.URL) bool {
	h := u.Hostname()
	ip := net.ParseIP(h)
	return u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(h, "localhost") || ip != nil && ip.IsLoopback())
}

// Client returns a copy of c that refuses a redirect to plain http from a
// request that had TLS. A request that began in plain http is the caller's
// choice and is followed as c does.
func Client(c *http.Client) *http.Client {
	d := *c
	d.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme != "https" && via[len(via)-1].URL.Scheme == "https" {
			return ErrDowngrade
		}
		if c.CheckRedirect != nil {
			return c.CheckRedirect(next, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &d
}
