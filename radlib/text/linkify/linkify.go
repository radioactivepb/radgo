package linkify

import (
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/autolink"
	"git.radon.win/radon/radgo/radlib/net/psl"
)

// Kind says what a Link was found as.
type Kind uint8

const (
	// URL is a URL written with its scheme, such as "https://example.com".
	URL Kind = iota + 1
	// Domain is a domain name written without a scheme: "www.example.com"
	// or, with Options.BareDomains, "example.com". Link.URL adds the scheme.
	Domain
	// Email is an e-mail address, perhaps written after "mailto:" or
	// "xmpp:". Link.URL is a mailto: or xmpp: URI.
	Email
)

// The finder in internal/autolink uses the same Kind values.
var _ = [1]int{}[URL-Kind(autolink.URL)+Domain-Kind(autolink.Domain)+Email-Kind(autolink.Email)]

// String returns "url", "domain" or "email".
func (k Kind) String() string {
	switch k {
	case URL:
		return "url"
	case Domain:
		return "domain"
	case Email:
		return "email"
	}
	return "linkify.Kind(" + itoa(int(k)) + ")"
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			return string(b[i:])
		}
	}
}

// Link is a link found in a text.
type Link struct {
	// Start and End are byte offsets: the link's text is text[Start:End].
	Start, End int
	Kind       Kind
	// URL is where the link goes: the text itself for a URL, the text
	// after "https://" (GFM mode: "http://") for a Domain, and the text
	// after "mailto:" for an Email written without a scheme.
	URL string
}

// Options says what to find. A nil *Options means the zero Options.
type Options struct {
	// GFM follows GitHub Flavored Markdown's extended autolink rules
	// exactly (see the package doc). It ignores Schemes and BareDomains.
	GFM bool

	// Schemes lists the URL schemes linked when written "scheme://",
	// compared without case. Empty means DefaultSchemes().
	Schemes []string

	// BareDomains also links domain names without "www." whose top-level
	// domain is in the Public Suffix List, such as "example.com".
	BareDomains bool
}

// DefaultSchemes returns the schemes linked when Options.Schemes is
// empty: http, https and ftp. The slice is a new one at each call.
func DefaultSchemes() []string { return []string{"http", "https", "ftp"} }

// Find returns the links in s, in order and not overlapping. It runs in
// time linear in len(s).
func Find(s string, o *Options) []Link {
	var ao autolink.Options
	if o != nil {
		ao = autolink.Options{GFM: o.GFM, Schemes: o.Schemes, BareDomains: o.BareDomains, PublicDomain: publicDomain}
	}
	if ao.GFM || len(ao.Schemes) == 0 {
		ao.Schemes = DefaultSchemes()
	}
	found := autolink.Find(s, ao)
	if len(found) == 0 {
		return nil
	}
	links := make([]Link, len(found))
	for i, l := range found {
		links[i] = Link{Start: l.Start, End: l.End, Kind: Kind(l.Kind), URL: l.URL}
	}
	return links
}

// publicDomain reports whether host ends in a top-level domain of the
// ICANN section of the Public Suffix List and is more than a public
// suffix.
func publicDomain(host string) bool {
	tld := host[strings.LastIndexByte(host, '.')+1:]
	if _, icann, err := psl.PublicSuffix("x." + tld); err != nil || !icann {
		return false
	}
	reg, err := psl.RegistrableDomain(host)
	return err == nil && reg != ""
}
