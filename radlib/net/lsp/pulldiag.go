package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// DiagnosticReport is the answer to Document.PullDiagnostics.
//
// Experimental: new in 0.6.
type DiagnosticReport struct {
	// Unchanged says the server answered that nothing has changed since
	// the document's last pull. Diagnostics then holds that pull's
	// diagnostics, so a caller need not keep them.
	Unchanged bool
	// Diagnostics is the whole set for the document, cut at
	// Options.MaxItems, with Spans in the text of the Pending's Version.
	Diagnostics []Diagnostic
	// Related holds diagnostics of other documents that the server sent
	// along, such as of a header file. Their Spans are zero. Documents
	// about which it said "unchanged" are not listed.
	Related map[URI][]Diagnostic
}

// diagState is what a document keeps about its diagnostics. It is guarded
// by Document.diagMu.
type diagState struct {
	pushed, pulled diagSet
	resultID       string // of pulled, for previousResultId
	pulledSeq      uint64 // the Client.pullSeq of the pull that pulled is from
}

// diagSet is the diagnostics of one source, pushed or pulled.
type diagSet struct {
	has     bool
	kept    bool // the Spans are set
	version int32
	diags   []Diagnostic
}

// PullsDiagnostics reports whether pulled diagnostics reach
// DocumentOptions.OnDiagnostics: Options.PullDiagnostics is set and the
// server answers Document.PullDiagnostics. Code that was handed a Client,
// and did not make its Options, asks here whether it should pull.
//
// Experimental: new in 0.6.
func (c *Client) PullsDiagnostics() bool {
	return c.opt.PullDiagnostics && c.caps != nil && c.caps.PullDiagnostics
}

// PullDiagnostics asks for the document's diagnostics
// (textDocument/diagnostic). The client remembers the server's result ID
// and sends it with the next pull, so that the server can answer that
// nothing changed (DiagnosticReport.Unchanged); the report holds the
// diagnostics either way. More than Options.MaxItems diagnostics are cut.
// A nil report with a nil error means the server sent nothing.
//
// Ask after opening, after changes (when typing pauses), and when
// DocumentOptions.OnDiagnosticsRefresh runs. With Options.PullDiagnostics
// set, the diagnostics also arrive at DocumentOptions.OnDiagnostics, so a
// program that has that callback can ignore the answer.
//
// A server that has too much to do may refuse with an error that matches
// ErrCancelled; ask again later.
//
// Experimental: new in 0.6.
func (d *Document) PullDiagnostics() *Pending[*DiagnosticReport] {
	if !d.c.caps.PullDiagnostics {
		return unsupported[*DiagnosticReport](d, "pull diagnostics")
	}
	d.diagMu.Lock()
	seq := d.c.pullSeq.Add(1)
	prevID, prev := d.diag.resultID, d.diag.pulled.diags
	d.diagMu.Unlock()
	p := map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	if id := d.c.caps.DiagnosticIdentifier; id != "" {
		p["identifier"] = id
	}
	if prevID != "" {
		p["previousResultId"] = prevID
	}
	// The versions the server has of the open documents when it gets the
	// request: a related report does not say which text it is about.
	sent := map[*Document]int32{}
	params := func(func(int) Position) any {
		for _, o := range d.c.Documents() {
			sent[o] = o.sync.Sent()
		}
		return p
	}
	return request(d, "textDocument/diagnostic", params, func(raw json.RawMessage, t *docsync.Text, v int32) (*DiagnosticReport, error) {
		var w struct {
			fullReport
			Related map[URI]json.RawMessage `json:"relatedDocuments"`
		}
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		r := &DiagnosticReport{}
		id := w.ResultID
		if w.Kind == "unchanged" {
			if prevID == "" {
				return nil, errors.New("an unchanged report without a previous result")
			}
			r.Unchanged = true
			r.Diagnostics = slices.Clone(prev)
		} else {
			var err error
			if r.Diagnostics, _, err = w.diagnostics(d.c.opt.MaxItems); err != nil {
				return nil, err
			}
		}
		jobs := make([]spanJob, len(r.Diagnostics))
		for i := range r.Diagnostics {
			jobs[i] = spanJob{r.Diagnostics[i].Range, &r.Diagnostics[i].Span}
		}
		fillSpans(t, jobs)
		d.storePulled(seq, id, v, slices.Clone(r.Diagnostics))
		d.relatedReports(r, w.Related, seq, sent)
		return r, nil
	})
}

// fullReport is one document's part of a diagnostic report.
type fullReport struct {
	Kind     string          `json:"kind"`
	ResultID string          `json:"resultId"`
	Items    json.RawMessage `json:"items"`
}

// diagnostics decodes at most most items, and says whether there were
// more. A bad item is left out. A report that is not a full one, which
// gopls may give an empty kind, is an error: taken as a full one it
// would clear the diagnostics.
func (r *fullReport) diagnostics(most int) (out []Diagnostic, cut bool, err error) {
	if r.Kind != "full" && (r.Kind != "" || r.Items == nil) {
		return nil, false, fmt.Errorf("unknown kind of report %.40q", r.Kind)
	}
	items, err := elements(r.Items, most)
	if cut = errors.Is(err, ErrTooLarge); err != nil && !cut {
		return nil, false, err
	}
	out = make([]Diagnostic, 0, len(items))
	for _, x := range items {
		var g Diagnostic
		if json.Unmarshal(x, &g) == nil {
			out = append(out, g)
		}
	}
	return out, cut, nil
}

// storePulled keeps the result of pull number seq, unless that of a later
// pull is there, and with Options.PullDiagnostics has it handed to
// OnDiagnostics.
func (d *Document) storePulled(seq uint64, id string, v int32, diags []Diagnostic) {
	d.diagMu.Lock()
	newer := seq > d.diag.pulledSeq
	if newer {
		d.diag.pulledSeq, d.diag.resultID = seq, id
		d.diag.pulled = diagSet{has: true, kept: true, version: v, diags: diags}
	}
	d.diagMu.Unlock()
	if newer && d.c.opt.PullDiagnostics {
		d.c.deliverLater(d, nil)
	}
}

// deliverLater has the callbacks run for d (if not nil), whose state has
// new pulled diagnostics, and for other, those of documents not open. It
// is not done on the caller's goroutine: a callback that waits for the
// pull's answer must get it. While a callback holds the others up, only
// the last set of each document waits.
func (c *Client) deliverLater(d *Document, other map[URI][]Diagnostic) {
	c.pullMu.Lock()
	defer c.pullMu.Unlock()
	if d != nil {
		if c.pulledDocs == nil {
			c.pulledDocs = map[*Document]bool{}
		}
		c.pulledDocs[d] = true
	}
	if len(other) > 0 && c.pulledOther == nil {
		c.pulledOther = map[URI][]Diagnostic{}
	}
	for u, diags := range other {
		c.pulledOther[u] = diags
	}
	if !c.delivering && (len(c.pulledDocs) > 0 || len(c.pulledOther) > 0) {
		c.delivering = true
		go c.deliverPulled()
	}
}

// deliverPulled runs the callbacks deliverLater was asked for, until none
// are left.
func (c *Client) deliverPulled() {
	call := func(f func()) {
		c.cbMu.Lock()
		defer c.cbMu.Unlock()
		if !c.ended {
			f()
		}
	}
	for {
		c.pullMu.Lock()
		docs, other := c.pulledDocs, c.pulledOther
		c.pulledDocs, c.pulledOther = nil, nil
		if len(docs) == 0 && len(other) == 0 {
			c.delivering = false
			c.pullMu.Unlock()
			return
		}
		c.pullMu.Unlock()
		for d := range docs {
			call(func() {
				if !d.closed.Load() {
					d.deliverDiagnostics()
				}
			})
		}
		for u, diags := range other {
			call(func() {
				if c.doc(u) == nil {
					c.opt.OnDiagnostics(u, 0, false, diags)
				}
			})
		}
	}
}

// relatedReports adds the related documents of a report to r, and keeps
// those of open documents as their own pulls would be. All documents
// together have at most Options.MaxItems diagnostics and as many
// documents are read. seq is the number of the pull, and sent the version
// the server had of each open document when it was asked.
func (d *Document) relatedReports(r *DiagnosticReport, related map[URI]json.RawMessage, seq uint64, sent map[*Document]int32) {
	other := map[URI][]Diagnostic{}
	left := d.c.opt.MaxItems - len(r.Diagnostics)
	uris := make([]URI, 0, len(related))
	for u := range related {
		uris = append(uris, u)
	}
	slices.Sort(uris)
	for _, u := range uris[:min(len(uris), d.c.opt.MaxItems)] {
		var f fullReport
		if u.Normalize() == d.key || json.Unmarshal(related[u], &f) != nil || f.Kind == "unchanged" {
			continue
		}
		diags, cut, err := f.diagnostics(max(left, 0))
		if err != nil {
			continue
		}
		left -= len(diags)
		if cut && len(diags) == 0 {
			continue // an empty list would say that it has none
		}
		if r.Related == nil {
			r.Related = map[URI][]Diagnostic{}
		}
		r.Related[u] = diags
		if o := d.c.doc(u); o != nil {
			if cut {
				continue // half a set must not pass for the whole later
			}
			v, ok := sent[o]
			if !ok {
				continue // opened since: the report is about another text
			}
			t, ok := o.textAt(v)
			if !ok {
				continue
			}
			own := slices.Clone(diags)
			jobs := make([]spanJob, len(own))
			for i := range own {
				jobs[i] = spanJob{own[i].Range, &own[i].Span}
			}
			fillSpans(t, jobs)
			o.storePulled(seq, f.ResultID, v, own)
			continue
		}
		if c := d.c; c.opt.PullDiagnostics && c.opt.OnDiagnostics != nil {
			other[u] = slices.Clone(diags)
		}
	}
	d.diagMu.Lock()
	defer d.diagMu.Unlock()
	if d.diag.pulledSeq == seq { // or a later pull has been answered
		d.c.deliverLater(nil, other)
	}
}

// deliverDiagnostics calls OnDiagnostics with the pushed and the pulled
// diagnostics together, for the newer of their two texts. The caller
// holds Client.cbMu.
func (d *Document) deliverDiagnostics() {
	if d.opt.OnDiagnostics == nil {
		return
	}
	d.diagMu.Lock()
	pushed, pulled := d.diag.pushed, d.diag.pulled
	d.diagMu.Unlock()
	version, kept := pushed.version, pushed.kept
	// Pushed ones for a text that is not kept, such as a late message
	// about the document before it was closed and opened again, have no
	// place and must not hide the pulled ones.
	if pulled.has && (!pushed.has || !pushed.kept || pulled.version >= pushed.version) {
		version, kept = pulled.version, pulled.kept
	}
	t, have := d.textAt(version)
	seen := map[string]bool{}
	out := []Diagnostic{}
	for i, set := range []diagSet{pulled, pushed} {
		if !set.has {
			continue
		}
		diags := set.diags
		if set.version != version {
			// Move them to the newer text; what cannot be moved is left
			// out.
			if !set.kept || !kept || !have {
				continue
			}
			var spans []Span
			diags = nil
			for _, g := range set.diags {
				a, ok1 := d.sync.MapOffsetTo(set.version, version, g.Span.Start, buffer.After)
				b, ok2 := d.sync.MapOffsetTo(set.version, version, g.Span.End, buffer.Before)
				if !ok1 || !ok2 {
					continue
				}
				g.Span = Span{a, max(a, b)}
				diags, spans = append(diags, g), append(spans, g.Span)
			}
			for i, r := range rangesOf(t, spans) {
				diags[i].Range = r
			}
		}
		for _, g := range diags {
			key := strconv.Quote(g.Message) + strconv.Quote(g.Source) + string(g.Code) + " " +
				strconv.Itoa(int(g.Severity)) + " " + rangeKey(g.Range)
			if i == 1 && seen[key] {
				continue // the server sent it both ways
			}
			if i == 0 {
				seen[key] = true
			}
			out = append(out, g)
		}
	}
	if len(out) > d.c.opt.MaxItems {
		out = out[:d.c.opt.MaxItems]
	}
	d.opt.OnDiagnostics(version, kept, out)
}

func rangeKey(r Range) string {
	u := func(n uint32) string { return strconv.FormatUint(uint64(n), 10) }
	return u(r.Start.Line) + ":" + u(r.Start.Character) + "-" + u(r.End.Line) + ":" + u(r.End.Character)
}
