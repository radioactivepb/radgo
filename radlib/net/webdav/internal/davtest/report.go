package davtest

import (
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/encoding/vcard"
)

func (s *Server) report(w http.ResponseWriter, r *http.Request, p string, body []byte) {
	n := s.find(p)
	if n == nil {
		http.Error(w, "not found", 404)
		return
	}
	p = s.key(p)
	e, err := parse(body)
	if err != nil {
		http.Error(w, "bad report", 400)
		return
	}
	switch e.XMLName {
	case dav("sync-collection"):
		s.syncCollection(w, p, n, e)
	case cal("calendar-multiget"), card("addressbook-multiget"):
		s.multiget(w, e)
	case cal("calendar-query"):
		s.query(w, p, e, func(n *node) bool { return calQuery(n.data, e.child(cal("").Space, "filter")) })
	case card("addressbook-query"):
		s.query(w, p, e, func(n *node) bool { return cardQuery(n.data, e.child(card("").Space, "filter")) })
	default:
		davError(w, http.StatusForbidden, dav("supported-report"))
	}
}

func limitOf(e *elem) int {
	for _, ns := range []string{"DAV:", card("").Space} {
		if l := e.child(ns, "limit"); l != nil {
			if nr := l.child(ns, "nresults"); nr != nil {
				if v, err := strconv.Atoi(strings.TrimSpace(nr.Text)); err == nil && v > 0 {
					return v
				}
			}
		}
	}
	return 0
}

func (s *Server) syncCollection(w http.ResponseWriter, p string, n *node, e *elem) {
	if s.Faults.NoSync || !n.coll {
		davError(w, http.StatusForbidden, dav("supported-report"))
		return
	}
	var since int64
	tok := ""
	if t := e.child("DAV:", "sync-token"); t != nil {
		tok = strings.TrimSpace(t.Text)
	}
	if tok != "" {
		if s.Faults.Gone410 {
			w.WriteHeader(http.StatusGone)
			return
		}
		v, ok := strings.CutPrefix(tok, "urn:davtest:sync:")
		var err error
		since, err = strconv.ParseInt(v, 10, 64)
		if s.Faults.ExpireTokens || !ok || err != nil || since > s.seq {
			davError(w, http.StatusForbidden, dav("valid-sync-token"))
			return
		}
	}
	// Latest change per direct member, in order of change.
	last := map[string]change{}
	var order []string
	for _, c := range s.changes {
		if c.seq <= since || parentOf(c.path) != p || c.path == p {
			continue
		}
		if _, ok := last[c.path]; ok {
			for i, o := range order {
				if o == c.path {
					order = append(order[:i], order[i+1:]...)
					break
				}
			}
		}
		last[c.path] = c
		order = append(order, c.path)
	}
	if tok == "" {
		kept := order[:0]
		for _, k := range order {
			if !last[k].deleted && s.nodes[k] != nil {
				kept = append(kept, k)
			}
		}
		order = kept
	}
	limit := s.Faults.SyncLimit
	if l := limitOf(e); l > 0 && (limit == 0 || l < limit) {
		limit = l
	}
	newTok := s.token()
	truncated := false
	if limit > 0 && len(order) > limit {
		order = order[:limit]
		newTok = "urn:davtest:sync:" + strconv.FormatInt(last[order[len(order)-1]].seq, 10)
		truncated = true
	}
	names := propNames(e)
	if names == nil {
		names = []xml.Name{dav("getetag")}
	}
	var b strings.Builder
	for _, k := range order {
		if nn := s.nodes[k]; nn != nil && !last[k].deleted {
			b.WriteString(s.response(k, nn, names))
		} else {
			b.WriteString("<D:response><D:href>" + xmlEsc(s.href(k)) + "</D:href><D:status>" + statusLine(404) + "</D:status></D:response>")
		}
	}
	if truncated {
		b.WriteString("<D:response><D:href>" + xmlEsc(s.href(p)) + "</D:href><D:status>" + statusLine(507) + "</D:status><D:error><D:number-of-matches-within-limits/></D:error></D:response>")
	}
	b.WriteString("<D:sync-token>" + xmlEsc(newTok) + "</D:sync-token>")
	s.multistatus(w, b.String())
}

func (s *Server) multiget(w http.ResponseWriter, e *elem) {
	names := propNames(e)
	var b strings.Builder
	for _, c := range e.Children {
		if c.XMLName != dav("href") {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(c.Text))
		if err != nil {
			continue
		}
		n := s.find(u.Path)
		if n == nil || n.coll {
			b.WriteString("<D:response><D:href>" + xmlEsc(strings.TrimSpace(c.Text)) + "</D:href><D:status>" + statusLine(404) + "</D:status></D:response>")
			continue
		}
		b.WriteString(s.response(s.key(u.Path), n, names))
	}
	s.multistatus(w, b.String())
}

func (s *Server) query(w http.ResponseWriter, p string, e *elem, match func(*node) bool) {
	names := propNames(e)
	limit := limitOf(e)
	var b strings.Builder
	count := 0
	truncated := false
	for _, k := range s.children(p) {
		n := s.nodes[k]
		if n.coll || !match(n) {
			continue
		}
		if limit > 0 && count == limit {
			truncated = true
			break
		}
		count++
		b.WriteString(s.response(k, n, names))
	}
	if truncated {
		b.WriteString("<D:response><D:href>" + xmlEsc(s.href(p)) + "</D:href><D:status>" + statusLine(507) + "</D:status><D:error><D:number-of-matches-within-limits/></D:error></D:response>")
	}
	s.multistatus(w, b.String())
}

// --- CalDAV filters (RFC 4791 section 9.7) ---

func calQuery(data []byte, filter *elem) bool {
	cals, err := ics.Parse(data, nil)
	if err != nil || len(cals) == 0 {
		return false
	}
	if filter == nil {
		return true
	}
	root := cals[0]
	for _, f := range filter.Children {
		if f.XMLName != cal("comp-filter") {
			continue
		}
		if !strings.EqualFold(f.attr("name"), root.Name) {
			return f.child(cal("").Space, "is-not-defined") != nil
		}
		if !compMatch(root, &f, root) {
			return false
		}
	}
	return true
}

func parseRange(tr *elem) (time.Time, time.Time) {
	var start, end time.Time
	if v := tr.attr("start"); v != "" {
		start, _ = ics.ParseDateTime(v, time.UTC)
	}
	if v := tr.attr("end"); v != "" {
		end, _ = ics.ParseDateTime(v, time.UTC)
	}
	return start, end
}

func compMatch(c *ics.Component, f *elem, root *ics.Component) bool {
	ns := cal("").Space
	if tr := f.child(ns, "time-range"); tr != nil {
		switch c.Name {
		case "VEVENT", "VTODO", "VJOURNAL":
			start, end := parseRange(tr)
			if start.IsZero() {
				start = time.Unix(0, 0)
			}
			ok := false
			for occ, err := range ics.Occurrences(c, start, end, &ics.ExpandOptions{Resolve: ics.ZoneResolver(root)}) {
				if err == nil {
					_ = occ
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
	}
	for _, sub := range f.Children {
		switch sub.XMLName {
		case cal("prop-filter"):
			if !calPropMatch(c, &sub) {
				return false
			}
		case cal("comp-filter"):
			subs := c.Subs(sub.attr("name"))
			if sub.child(ns, "is-not-defined") != nil {
				if len(subs) > 0 {
					return false
				}
				continue
			}
			any := false
			for _, sc := range subs {
				if compMatch(sc, &sub, root) {
					any = true
					break
				}
			}
			if !any {
				return false
			}
		}
	}
	return true
}

func calPropMatch(c *ics.Component, f *elem) bool {
	ns := cal("").Space
	props := c.All(f.attr("name"))
	if f.child(ns, "is-not-defined") != nil {
		return len(props) == 0
	}
	for _, p := range props {
		ok := true
		if tm := f.child(ns, "text-match"); tm != nil && !textMatch(p.Text(), tm, "contains") {
			ok = false
		}
		for _, pf := range f.Children {
			if pf.XMLName != cal("param-filter") {
				continue
			}
			vals, has := p.Params[strings.ToUpper(pf.attr("name"))]
			if pf.child(ns, "is-not-defined") != nil {
				if has {
					ok = false
				}
				continue
			}
			if !has {
				ok = false
				continue
			}
			if tm := pf.child(ns, "text-match"); tm != nil {
				m := false
				for _, v := range vals {
					if textMatch(v, tm, "contains") {
						m = true
					}
				}
				if !m {
					ok = false
				}
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// textMatch applies a CalDAV or CardDAV text-match. Collations other
// than i;octet compare ASCII case-insensitively (good enough here).
func textMatch(v string, tm *elem, defType string) bool {
	want := tm.Text
	if tm.attr("collation") != "i;octet" {
		v, want = strings.ToLower(v), strings.ToLower(want)
	}
	mt := tm.attr("match-type")
	if mt == "" {
		mt = defType
	}
	var ok bool
	switch mt {
	case "equals":
		ok = v == want
	case "starts-with":
		ok = strings.HasPrefix(v, want)
	case "ends-with":
		ok = strings.HasSuffix(v, want)
	default:
		ok = strings.Contains(v, want)
	}
	neg := tm.attr("negate-condition")
	if neg == "yes" || neg == "true" {
		return !ok
	}
	return ok
}

// --- CardDAV filters (RFC 6352 section 10.5) ---

func cardQuery(data []byte, filter *elem) bool {
	cards, err := vcard.Parse(data, nil)
	if err != nil || len(cards) == 0 {
		return false
	}
	if filter == nil {
		return true
	}
	c := cards[0]
	all := filter.attr("test") == "allof"
	var pfs []elem
	for _, f := range filter.Children {
		if f.XMLName == card("prop-filter") {
			pfs = append(pfs, f)
		}
	}
	if len(pfs) == 0 {
		return true
	}
	for i := range pfs {
		m := cardPropMatch(c, &pfs[i])
		if all && !m {
			return false
		}
		if !all && m {
			return true
		}
	}
	return all
}

func cardPropMatch(c *vcard.Card, f *elem) bool {
	ns := card("").Space
	props := c.All(f.attr("name"))
	if f.child(ns, "is-not-defined") != nil {
		return len(props) == 0
	}
	var tests []elem
	for _, x := range f.Children {
		if x.XMLName == card("text-match") || x.XMLName == card("param-filter") {
			tests = append(tests, x)
		}
	}
	if len(tests) == 0 {
		return len(props) > 0
	}
	all := f.attr("test") == "allof"
	for _, p := range props {
		res := all
		for i := range tests {
			t := &tests[i]
			var m bool
			if t.XMLName == card("text-match") {
				m = textMatch(p.Text(), t, "contains")
			} else {
				vals, has := p.Params[strings.ToUpper(t.attr("name"))]
				switch {
				case t.child(ns, "is-not-defined") != nil:
					m = !has
				case t.child(ns, "text-match") != nil:
					for _, v := range vals {
						if textMatch(v, t.child(ns, "text-match"), "contains") {
							m = true
						}
					}
				default:
					m = has
				}
			}
			if all && !m {
				res = false
				break
			}
			if !all && m {
				res = true
				break
			}
		}
		if res {
			return true
		}
	}
	return false
}
