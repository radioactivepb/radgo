package cascade

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"git.radon.win/radon/radlib-go/v2/web/css"
	"git.radon.win/radon/radlib-go/v2/web/css/media"
	"git.radon.win/radon/radlib-go/v2/web/css/selector"
	"git.radon.win/radon/radlib-go/v2/web/html"
)

// DocumentSheets returns the author style sheets of an HTML document,
// in document order: the contents of its <style> elements and, when
// load is not nil, the sheets its <link rel=stylesheet> elements name
// (resolved against base, or the document's <base href>). Sheets of
// other types, alternate style sheets and disabled links are skipped;
// media attributes become the sheets' Media.
func DocumentSheets(doc *html.Node, base string, load Loader) []*Sheet {
	var cl LoaderContext
	if load != nil {
		cl = func(_ context.Context, u string) (*Sheet, error) { return load(u) }
	}
	out, _ := DocumentSheetsContext(context.Background(), doc, base, cl)
	return out
}

// DocumentSheetsContext is [DocumentSheets] with a loader that can be
// cancelled: load is passed ctx. If ctx is done before every linked
// sheet is loaded, it returns the sheets found so far and an error
// wrapping ctx.Err(); the walk stops at that point, and a sheet whose
// load succeeded is kept even if ctx became done during that call.
// Errors from load itself are not returned: as in
// DocumentSheets, a link that fails to load is skipped.
func DocumentSheetsContext(ctx context.Context, doc *html.Node, base string, load LoaderContext) ([]*Sheet, error) {
	var out []*Sheet
	baseSet := false
	var cerr error
	doc.Find(func(n *html.Node) bool {
		if n.Type != html.ElementNode || n.Namespace != html.HTMLNS {
			return false
		}
		switch n.Data {
		case "base":
			if href, ok := n.Attrib("href"); ok && !baseSet {
				baseSet = true
				base = resolve(base, strings.TrimSpace(href))
			}
		case "style":
			if t, ok := n.Attrib("type"); ok && t != "" && !asciiEqualFold(strings.TrimSpace(t), "text/css") {
				return false
			}
			s := NewSheet(textContent(n), Author)
			s.URL = base
			if m, ok := n.Attrib("media"); ok {
				s.Media = media.Parse(m)
			}
			out = append(out, s)
		case "link":
			rel, _ := n.Attrib("rel")
			href, ok := n.Attrib("href")
			if load == nil || !ok || !hasToken(rel, "stylesheet") || hasToken(rel, "alternate") {
				return false
			}
			if _, disabled := n.Attrib("disabled"); disabled {
				return false
			}
			if t, ok := n.Attrib("type"); ok && t != "" && !asciiEqualFold(strings.TrimSpace(t), "text/css") {
				return false
			}
			u := resolve(base, strings.TrimSpace(href))
			if err := ctx.Err(); err != nil {
				cerr = err
				return true
			}
			s, err := load(ctx, u)
			if err != nil || s == nil {
				// A failed link is skipped, unless ctx is why: then stop.
				if cerr = ctx.Err(); cerr != nil {
					return true
				}
				return false
			}
			s.Origin = Author
			if s.URL == "" {
				s.URL = u
			}
			if m, ok := n.Attrib("media"); ok {
				s.Media = media.Parse(m)
			}
			out = append(out, s)
			// A sheet that loaded is kept even if ctx became done
			// during the call; the walk stops here.
			if cerr = ctx.Err(); cerr != nil {
				return true
			}
		}
		return false
	})
	if cerr != nil {
		return out, fmt.Errorf("cascade: document sheets: %w", cerr)
	}
	return out, nil
}

// StyleDocument computes the style of every element of an HTML
// document, using each element's style attribute and HTML matching
// rules (with quirks mode taken from the document). Pseudo-elements
// are not included: compute them with [Cascade.Style], passing the
// element's style as the parent.
func (c *Cascade) StyleDocument(doc *html.Node) map[*html.Node]*Style {
	ctx := c.Context
	hc := selector.HTMLContext(doc)
	ctx.HTML, ctx.Quirks = hc.HTML, hc.Quirks
	out := map[*html.Node]*Style{}
	var visit func(n *html.Node, parent *Style)
	visit = func(n *html.Node, parent *Style) {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode {
				continue
			}
			o := Options{Parent: parent, Context: &ctx}
			if st, ok := ch.Attrib("style"); ok {
				o.Inline = css.ParseDeclarations(st)
			}
			s := c.Style(selector.HTML(ch), o)
			out[ch] = s
			visit(ch, s)
		}
	}
	visit(doc, nil)
	return out
}

// textContent concatenates an element's text children.
func textContent(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

// hasToken reports whether a space-separated list holds tok, ASCII
// case-insensitively.
func hasToken(list, tok string) bool {
	for _, f := range strings.Fields(list) {
		if asciiEqualFold(f, tok) {
			return true
		}
	}
	return false
}

// resolve resolves ref against base, returning ref when either does
// not parse.
func resolve(base, ref string) string {
	if base == "" {
		return ref
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	u, err := b.Parse(ref)
	if err != nil {
		return ref
	}
	return u.String()
}

// asciiEqualFold reports whether a and b are equal under ASCII case
// folding only (strings.EqualFold also folds U+017F to s and U+212A to k).
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
