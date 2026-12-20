package chart

import (
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
)

// speaker sends text to screen readers through a widget's Root. Tests
// replace say to record what would be said.
type speaker struct {
	say func(s string)
}

// announce asks screen readers to say s politely (widget.Root.Announce),
// after the step that showed the same text.
func (sp *speaker) announce(w widget.Widget, s string) {
	if sp.say != nil {
		sp.say(s)
		return
	}
	if r := w.WidgetBase().Root(); r != nil {
		r.Announce(s, a11y.Polite)
	}
}

// joinRows makes one line of speech from tooltip rows.
func joinRows(rows []tipRow) string {
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(r.text)
	}
	return b.String()
}

// sentence joins parts with ". " and ends with ".", as the generated
// descriptions read.
func sentence(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(p)
		if !strings.HasSuffix(p, ".") {
			b.WriteString(".")
		}
	}
	return b.String()
}
