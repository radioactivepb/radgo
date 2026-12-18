// Package linkify finds the URLs, e-mail addresses and domain names in
// plain text, so that a chat view, terminal, log viewer or notes app can
// make them clickable. It returns byte ranges into the text and the URL
// each range links to; it does not change the text.
//
// # Quick start
//
//	text := "Docs at https://example.com/a_(b). Mail ann@example.org!"
//	for _, l := range linkify.Find(text, nil) {
//		fmt.Println(text[l.Start:l.End], "->", l.URL)
//	}
//	// https://example.com/a_(b) -> https://example.com/a_(b)
//	// ann@example.org -> mailto:ann@example.org
//
// # What is found
//
//   - URLs with a scheme from Options.Schemes (default http, https and
//     ftp), written "scheme://host...". The host is a domain name or, for
//     IPv6, a "[" address.
//   - Domains starting "www.", such as "www.example.com/docs", linked
//     with "https://" (GFM mode: "http://").
//   - With Options.BareDomains, other domain names such as "example.com"
//     and "münchen.de/karte", when their top-level domain is in the
//     Public Suffix List (net/psl) and the name is more than a public
//     suffix. This is off by default because file names such as
//     "README.md" (.md is Moldova) look the same.
//   - E-mail addresses, linked with "mailto:", and "mailto:" and "xmpp:"
//     URIs written in front of an address ("xmpp:" may carry a
//     "/resource").
//
// A link ends at white space, '<' or '>' (GFM mode: at ASCII white space
// or '<'). Then trailing punctuation is removed: ? ! . , : ; * _ ~ ' "
// and, outside GFM mode, any non-ASCII punctuation such as "。" or "」".
// A trailing ')' is removed while the link has more ')' than '('; outside
// GFM mode the same holds for ']' and '}'. So "(see https://x.org/a_(b))"
// links "https://x.org/a_(b)". A domain or URL starts only after white
// space, the start of the text or punctuation that is not part of URLs,
// so "xhttp://a.b" and "foo.www.a.b" link nothing. As in GFM, the host
// of a "scheme://" or "www." link needs no further period: "http://a"
// and "www.a" are linked.
//
// # GFM mode
//
// Options.GFM follows the extended autolink rules of GitHub Flavored
// Markdown (spec 0.29-gfm, section 6.9) exactly: http, https and ftp only,
// links start after ASCII white space, '*', '_', '~' or '(', an
// entity-like suffix "&amp;" is removed rather than the ';' alone, and
// "www." links get "http://". doc/markdown uses this mode, and its
// GFM spec tests check it.
//
// # Hostile input
//
// Find runs in time linear in the length of the text, whatever the text,
// and the result holds at most one Link per four bytes of text. The
// package fuzz test checks that links are in order, do not overlap and
// stay inside the text.
//
// # Not supported
//
// Schemes written without "//" (tel:, magnet:?, sms:), URLs inside
// quotes that contain spaces, IP version 4 hosts without a scheme, and
// Markdown or HTML syntax (use doc/markdown).
//
// # Status
//
// Experimental: new in 2.1.0 and not yet reviewed; it graduates to Stable
// after a review pass (API.md, "Stability and experimental packages"). GFM
// mode is checked by the GFM spec tests of doc/markdown; the default mode
// is checked only by this package's tests.
package linkify
