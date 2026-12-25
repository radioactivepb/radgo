package webdav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/psl"
	"git.radon.win/radon/radgo/radlib/net/webdav/internal/davxml"
)

// resolver is the part of net.Resolver discovery uses; tests replace it
// through Options.resolver.
type resolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// DiscoverService finds the CalDAV or CardDAV server for input (RFC
// 6764) and returns a Client whose endpoint is the server's context path,
// such as "https://cloud.example.com/remote.php/dav/". service is
// "caldav" or "carddav". input is a URL (used as it is), an email
// address or a domain.
//
// For an email address or domain it looks up the _caldavs._tcp (or
// _carddavs._tcp) SRV record and its TXT "path=" record, then tries
// https://<domain>/.well-known/caldav. Each candidate is checked with a
// PROPFIND for DAV:current-user-principal; the first that answers with
// 207 wins, and its URL after redirects becomes the endpoint. opt
// configures the probing Client and the returned one.
//
// Only TLS is used: the plain _caldav._tcp record is not. An SRV target
// whose registrable domain differs from the input's is skipped, because
// DNS answers are not authenticated and the credentials would go there
// (RFC 6764 section 8); pass the server's URL directly for a provider
// that hosts a custom domain. A well-known redirect to another site is
// refused for the same reason. With Options.LimitAuthToEndpoint any
// redirect out of the start URL's path is refused, which most well-known
// URLs need: pass the server's URL instead of an address or domain. Every
// start URL tried, the SRV target included, gets the credentials.
//
// Experimental: its DNS lookups have been tried only with a fake resolver,
// and how it treats a server on another domain may change.
func DiscoverService(ctx context.Context, service, input string, opt *Options) (*Client, error) {
	if service != "caldav" && service != "carddav" {
		return nil, fmt.Errorf("webdav: DiscoverService: unknown service %q", service)
	}
	var starts []string
	input = strings.TrimSpace(input)
	if isFullURL(input) {
		starts = []string{input}
	} else {
		domain := input
		if i := strings.LastIndexByte(domain, '@'); i >= 0 {
			domain = domain[i+1:]
		}
		domain = strings.TrimSuffix(strings.ToLower(domain), ".")
		if domain == "" || strings.ContainsAny(domain, "/:?#[]@ ") {
			return nil, fmt.Errorf("webdav: DiscoverService: %q is not a URL, email address or domain", redactRef(input))
		}
		domain, err := asciiHost(domain)
		if err != nil {
			return nil, fmt.Errorf("webdav: DiscoverService: %q: %w", redactRef(input), err)
		}
		var r resolver = net.DefaultResolver
		if opt != nil && opt.resolver != nil {
			r = opt.resolver
		}
		if s, ok := srvStart(ctx, r, service, domain); ok {
			starts = append(starts, s)
		}
		starts = append(starts, "https://"+domain+"/.well-known/"+service)
	}
	var errs []error
	for _, s := range starts {
		c, err := discoverAt(ctx, s, opt)
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("webdav: no %s service found for %q: %w", service, redactRef(input), errors.Join(errs...))
}

// srvStart returns the start URL from SRV and TXT records, if there is a
// usable one.
func srvStart(ctx context.Context, r resolver, service, domain string) (string, bool) {
	_, recs, err := r.LookupSRV(ctx, service+"s", "tcp", domain)
	if err != nil || len(recs) == 0 {
		return "", false
	}
	target := strings.TrimSuffix(strings.ToLower(recs[0].Target), ".")
	if target == "" { // "." means the service is not offered
		return "", false
	}
	if !sameSite(target, domain) {
		return "", false
	}
	path := "/.well-known/" + service
	if txts, err := r.LookupTXT(ctx, "_"+service+"s._tcp."+domain); err == nil {
		for _, t := range txts {
			if v, ok := strings.CutPrefix(t, "path="); ok && strings.HasPrefix(v, "/") {
				path = v
				break
			}
		}
	}
	host := target
	if recs[0].Port != 443 {
		host = net.JoinHostPort(target, strconv.Itoa(int(recs[0].Port)))
	}
	return "https://" + host + path, true
}

func sameSite(a, b string) bool {
	if a == b {
		return true
	}
	ra, err1 := psl.RegistrableDomain(a)
	rb, err2 := psl.RegistrableDomain(b)
	return err1 == nil && err2 == nil && ra != "" && ra == rb
}

// discoverAt probes one start URL.
func discoverAt(ctx context.Context, start string, opt *Options) (*Client, error) {
	c, err := New(start, opt)
	if err != nil {
		return nil, err
	}
	// The well-known URL has no final "/"; New added one, so probe the
	// URL as given.
	u, err := parseURL(start)
	if err != nil {
		return nil, err
	}
	u.Host = c.endpoint.Host // in its ASCII form
	ms, base, err := c.multi(ctx, "PROPFIND", u.String(), "0", propfindBody([]xml.Name{davxml.DAV("current-user-principal")}), nil)
	_ = ms
	if base != nil && !c.getsAuth(base) {
		// Also after an error: the 401 of a server that got no password
		// must not look like a wrong password.
		return nil, fmt.Errorf("webdav: %s redirected to %s, which does not get the credentials", redactRef(start), redactRef(base.String()))
	}
	if err != nil {
		return nil, err
	}
	return New(base.String(), opt)
}
