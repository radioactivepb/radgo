package cascade

import (
	"embed"
	"sync"

	"git.radon.win/radon/radgo/radlib/web/css"
)

//go:embed ua/*.css
var uaFiles embed.FS

var (
	uaOnce                    sync.Once
	uaHTML, uaHints, uaQuirks []*css.Rule
)

// UserAgentSheets returns the default styles that the HTML Standard
// expects of browsers (its Rendering section): the user agent style
// sheet, a [Sheet.Hints] sheet with the presentational hints that CSS
// selectors can express (align, type, clear, table rules and the
// like), and, when quirks is true, the quirks mode sheet. Add them
// before the document's own sheets:
//
//	c.Add(cascade.UserAgentSheets(doc.Mode == html.Quirks)...)
//	c.Add(cascade.DocumentSheets(doc, base, load)...)
//
// Hints that need attribute values to be parsed (width, bgcolor,
// <font size>) are left to the caller, through [Options.Hints]. The
// rules for customizable <select> (appearance: base-select) and for
// ISO-8859-8 documents are not included.
//
// Each call returns new Sheet values over shared, read-only rules.
func UserAgentSheets(quirks bool) []*Sheet {
	uaOnce.Do(func() {
		load := func(name string) []*css.Rule {
			b, err := uaFiles.ReadFile("ua/" + name)
			if err != nil {
				panic(err)
			}
			return css.ParseStylesheet(string(b))
		}
		uaHTML, uaHints, uaQuirks = load("html.css"), load("hints.css"), load("quirks.css")
	})
	out := []*Sheet{
		{Origin: UserAgent, Rules: uaHTML, URL: "about:html-ua"},
		{Origin: Author, Rules: uaHints, URL: "about:html-hints", Hints: true},
	}
	if quirks {
		out = append(out, &Sheet{Origin: UserAgent, Rules: uaQuirks, URL: "about:html-quirks"})
	}
	return out
}
