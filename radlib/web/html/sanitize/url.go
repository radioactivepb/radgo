package sanitize

import (
	"slices"
	"strings"

	weburl "git.radon.win/radon/radgo/radlib/net/url"
	"git.radon.win/radon/radgo/radlib/web/css"
)

// cleanURL checks one URL attribute value (entities already decoded by
// the parser) and returns the value to keep. It strips what the URL
// Standard's parser strips (leading and trailing C0 controls and spaces,
// every tab and newline) before finding the scheme, so "java\tscript:"
// and "&#x20;javascript:" are seen as the javascript: URLs browsers see.
func (c *cleaner) cleanURL(v string, dataImage bool) (string, bool) {
	s := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, v)
	s = strings.TrimFunc(s, func(r rune) bool { return r <= 0x20 })
	scheme, hasScheme, ok := splitScheme(s)
	if !ok {
		return "", false
	}
	if hasScheme && specialScheme[scheme] {
		rest := s[len(scheme)+1:]
		if len(rest) >= 2 && (rest[0] == '/' || rest[0] == '\\') && (rest[1] == '/' || rest[1] == '\\') {
			// Browsers read a backslash as a slash here; spell it so
			// every URL parser finds the same host.
			s = s[:len(scheme)+1] + "//" + rest[2:]
		} else {
			// "https:/x" and "http:x" are relative to a page with the
			// same scheme, and name a host on any other page. They are
			// kept only resolved against a BaseURL of that scheme.
			if c.BaseURL == nil || !strings.EqualFold(c.BaseURL.Scheme, scheme) {
				return "", false
			}
			// A second scheme or a backslash further on is not worth
			// guessing at.
			rest = strings.TrimPrefix(rest, "\\")
			if _, has, ok := splitScheme(rest); has || !ok || strings.Contains(rest, "\\") {
				return "", false
			}
			return c.resolve(s)
		}
	}
	if hasScheme {
		if scheme == "data" {
			return s, dataImage && c.AllowDataImages && isDataImage(s[len("data:"):])
		}
		return s, c.allowedScheme(scheme)
	}
	if c.BaseURL != nil {
		return c.resolve(s)
	}
	return s, c.AllowRelativeURLs
}

// maxResolveBytes bounds the work of one pass over relative URLs: each
// costs a copy of BaseURL, which may come from untrusted input (a feed
// item's address), so a very long one with many links would otherwise
// take quadratic time. Past it, relative URLs are dropped.
const maxResolveBytes = 64 << 20

// A cleaner is one pass of a Policy over a tree.
type cleaner struct {
	*Policy
	base           *weburl.URL // BaseURL parsed, on first use
	baseLen, spent int
}

// resolve makes ref absolute against BaseURL as a browser does (the URL
// Standard, not RFC 3986: "\\\\host" and "///host" name a host), and
// checks the result's scheme.
func (c *cleaner) resolve(ref string) (string, bool) {
	if c.baseLen == 0 {
		s := c.BaseURL.String()
		c.baseLen = max(len(s), 1)
		c.base, _ = weburl.Parse(s)
	}
	if c.base == nil || c.spent > maxResolveBytes-c.baseLen {
		return "", false
	}
	c.spent += c.baseLen
	u, err := c.base.Resolve(ref)
	if err != nil || u.Scheme == "data" || !c.allowedScheme(u.Scheme) {
		return "", false
	}
	return u.Href(), true
}

// allowedScheme reports whether a URL of the scheme (lowercase) is
// kept: it is in URLSchemes and does not run script.
func (p *Policy) allowedScheme(scheme string) bool {
	return scheme != "javascript" && scheme != "vbscript" && slices.Contains(p.URLSchemes, scheme)
}

// specialScheme are the URL Standard's special schemes, whose URLs a
// browser reads as relative when "//" does not follow the colon.
var specialScheme = map[string]bool{
	"http": true, "https": true, "ws": true, "wss": true, "ftp": true, "file": true,
}

// splitScheme finds the URL's scheme, lowercased. A colon before the
// first '/', '?' or '#' that does not end a valid scheme (an ASCII
// letter, then letters, digits, '+', '-' or '.') makes the URL
// ambiguous, so ok is false: other URL parsers might still read a scheme
// there.
func splitScheme(s string) (scheme string, has, ok bool) {
	end := strings.IndexAny(s, "/?#")
	if end < 0 {
		end = len(s)
	}
	colon := strings.IndexByte(s[:end], ':')
	if colon < 0 {
		return "", false, true
	}
	if colon == 0 {
		return "", false, false
	}
	b := []byte(s[:colon])
	for i, c := range b {
		switch {
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return "", false, false
		}
	}
	return string(b), true, true
}

// isDataImage reports whether rest, a data: URL after "data:", has a
// raster image media type.
func isDataImage(rest string) bool {
	end := strings.IndexAny(rest, ";,")
	if end < 0 {
		return false
	}
	switch asciiLower(strings.TrimSpace(rest[:end])) {
	case "image/png", "image/gif", "image/jpeg", "image/webp", "image/avif":
		return true
	}
	return false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// cleanSrcset parses a srcset value as the HTML Standard does ("parse a
// srcset attribute"), checks each candidate's URL and keeps candidates
// with good URLs and well-formed descriptors.
func (c *cleaner) cleanSrcset(v string, dataImage bool) (string, bool) {
	var out []string
	i := 0
	for i < len(v) {
		for i < len(v) && (isSpace(v[i]) || v[i] == ',') {
			i++
		}
		if i >= len(v) {
			break
		}
		j := i
		for j < len(v) && !isSpace(v[j]) {
			j++
		}
		u := v[i:j]
		i = j
		var desc string
		if strings.HasSuffix(u, ",") {
			u = strings.TrimRight(u, ",")
		} else {
			k, depth := i, 0
			for k < len(v) {
				c := v[k]
				if c == '(' {
					depth++
				} else if c == ')' && depth > 0 {
					depth--
				} else if c == ',' && depth == 0 {
					break
				}
				k++
			}
			desc = strings.TrimSpace(v[i:k])
			i = k
		}
		cu, ok := c.cleanURL(u, dataImage)
		if !ok || cu == "" || strings.ContainsAny(cu, " \t\n\r\f") || strings.HasSuffix(cu, ",") {
			continue
		}
		if desc != "" {
			if !validDescriptor(desc) {
				continue
			}
			cu += " " + desc
		}
		out = append(out, cu)
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, ", "), true
}

// validDescriptor accepts one width ("100w") or density ("1.5x")
// descriptor.
func validDescriptor(d string) bool {
	if len(d) < 2 {
		return false
	}
	switch d[len(d)-1] {
	case 'w', 'x':
	default:
		return false
	}
	dot := false
	for i := 0; i < len(d)-1; i++ {
		c := d[i]
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return true
}

// styleFunctions are the CSS functions allowed in style values: color
// and math functions, which load nothing.
var styleFunctions = map[string]bool{
	"rgb": true, "rgba": true, "hsl": true, "hsla": true, "hwb": true,
	"lab": true, "lch": true, "oklab": true, "oklch": true, "color": true,
	"color-mix": true, "calc": true, "min": true, "max": true, "clamp": true,
}

// cleanStyle keeps the allowed declarations of a style attribute and
// serializes them again.
func (p *Policy) cleanStyle(v string) (string, bool) {
	if len(p.StyleProperties) == 0 || len(v) > p.maxStyleBytes() {
		return "", false
	}
	var parts []string
	for _, d := range css.ParseDeclarations(v) {
		name := asciiLower(d.Name)
		if d.IsCustomProperty() || !slices.Contains(p.StyleProperties, name) || !safeCSS(d.Value) {
			continue
		}
		s := name + ": " + css.Serialize(d.Value)
		if d.Important {
			s += " !important"
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "; "), true
}

// safeCSS reports whether a declaration value holds only plain tokens
// and allowed functions. The value is at most MaxStyleBytes long, which
// bounds the recursion.
func safeCSS(vs []css.Value) bool {
	for _, v := range vs {
		switch v.Type {
		case css.Ident, css.Hash, css.Number, css.Percentage, css.Dimension,
			css.Whitespace, css.Comma:
		case css.Delim:
			if v.Value == "\\" {
				return false
			}
		case css.Function:
			if !styleFunctions[asciiLower(v.Value)] || !safeCSS(v.Children) {
				return false
			}
		case css.LeftParen:
			if !safeCSS(v.Children) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
