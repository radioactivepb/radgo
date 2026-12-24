package lsp

import (
	"encoding/json"
	"errors"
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
	// Diagnostics is the whole set for the document, with Spans in the
	// text of the Pending's Version.
	Diagnostics []Diagnostic
	// Related holds diagnostics of other documents that the server sent
	// along, such as of a header file. Their Spans are zero. Documents
	// about which it said "unchanged" are not listed.
	Related map[URI][]Diagnostic
}

// diagState is what a document keeps about its diagnostics. It is guarded
// by Document.diagMu.
type diagState struct {
	pushed, pulled   diagSet
	resultID         string // of pulled, for previousResultId
	asked, pulledSeq uint64 // pulls made, and the one pulled is from
}

// diagSet is the diagnostics of one source, pushed or pulled.
type diagSet struct {
	has     bool
	kept    bool // the Spans are set
	version int32
	diags   []Diagnostic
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
	d.diag.asked++
	seq := d.diag.asked
	prevID, prev := d.diag.resultID, d.diag.pulled.diags
	d.diagMu.Unlock()
	p := map[string]any{"textDocument": map[string]any{"uri": d.uri}}
	if id := d.c.caps.DiagnosticIdentifier; id != "" {
		p["identifier"] = id
	}
	if prevID != "" {
		p["previousResultId"] = prevID
	}
	return request(d, "textDocument/diagnostic", func(func(int) Position) any { return p }, func(raw json.RawMessage, t *docsync.Text, v int32) (*DiagnosticReport, error) {
		var w struct {
			fullReport
			Related map[URI]json.RawMessage `json:"relatedDocuments"`
		}
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		r := &DiagnosticReport{}
		id := w.ResultID
		// Anything but "unchanged" is a full report: gopls sends an
		// empty kind.
		if w.Kind == "unchanged" {
			if prevID == "" {
				return nil, errors.New("an unchanged report without a previous result")
			}
			r.Unchanged = true
			r.Diagnostics = slices.Clone(prev)
		} else {
			r.Diagnostics = w.diagnostics(d.c.opt.MaxItems)
		}
		jobs := make([]spanJob, len(r.Diagnostics))
		for i := range r.Diagnostics {
			jobs[i] = spanJob{r.Diagnostics[i].Range, &r.Diagnostics[i].Span}
		}
		fillSpans(t, jobs)
		d.storePulled(seq, id, v, slices.Clone(r.Diagnostics))
		d.relatedReports(r, w.Related, v)
		return r, nil
	})
}

// fullReport is one document's part of a diagnostic report.
type fullReport struct {
	Kind     string            `json:"kind"`
	ResultID string            `json:"resultId"`
	Items    []json.RawMessage `json:"items"`
}

// diagnostics decodes at most most items; a bad one is left out.
func (r *fullReport) diagnostics(most int) []Diagnostic {
	items := r.Items[:min(len(r.Items), most)]
	out := make([]Diagnostic, 0, len(items))
	for _, x := range items {
		var g Diagnostic
		if json.Unmarshal(x, &g) == nil {
			out = append(out, g)
		}
	}
	return out
}

// storePulled keeps the result of pull number seq and, with
// Options.PullDiagnostics, hands it to OnDiagnostics.
func (d *Document) storePulled(seq uint64, id string, v int32, diags []Diagnostic) {
	d.diagMu.Lock()
	newer := seq > d.diag.pulledSeq
	if newer {
		d.diag.pulledSeq, d.diag.resultID = seq, id
		d.diag.pulled = diagSet{has: true, kept: true, version: v, diags: diags}
	}
	d.diagMu.Unlock()
	if newer && d.c.opt.PullDiagnostics {
		// Not on this goroutine: a callback that waits for the answer
		// must get it.
		go func() {
			d.c.cbMu.Lock()
			defer d.c.cbMu.Unlock()
			if !d.c.ended && !d.closed.Load() {
				d.deliverDiagnostics()
			}
		}()
	}
}

// relatedReports adds the related documents of a report to r, and keeps
// those of open documents as their own pulls would be. All documents
// together have at most Options.MaxItems diagnostics and as many
// documents are read.
func (d *Document) relatedReports(r *DiagnosticReport, related map[URI]json.RawMessage, v int32) {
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
		cut := len(f.Items) > max(left, 0)
		diags := f.diagnostics(max(left, 0))
		left -= len(diags)
		if r.Related == nil {
			r.Related = map[URI][]Diagnostic{}
		}
		r.Related[u] = diags
		if o := d.c.doc(u); o != nil {
			if cut {
				continue // half a set must not pass for the whole later
			}
			// Its text is the one last sent, as far as anyone knows.
			sent := o.sync.Sent()
			t, ok := o.textAt(sent)
			if !ok {
				continue
			}
			own := slices.Clone(diags)
			jobs := make([]spanJob, len(own))
			for i := range own {
				jobs[i] = spanJob{own[i].Range, &own[i].Span}
			}
			fillSpans(t, jobs)
			o.diagMu.Lock()
			o.diag.asked++
			seq := o.diag.asked
			o.diagMu.Unlock()
			o.storePulled(seq, f.ResultID, sent, own)
			continue
		}
		if c := d.c; c.opt.PullDiagnostics && c.opt.OnDiagnostics != nil {
			diags := slices.Clone(diags)
			go func() {
				c.cbMu.Lock()
				defer c.cbMu.Unlock()
				if !c.ended && c.doc(u) == nil {
					c.opt.OnDiagnostics(u, 0, false, diags)
				}
			}()
		}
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
	if pulled.has && (!pushed.has || pulled.version >= pushed.version) {
		version, kept = pulled.version, pulled.kept
	}
	t, have := d.textAt(version)
	seen := map[string]bool{}
	out := []Diagnostic{}
	for i, set := range []diagSet{pulled, pushed} {
		if !set.has {
			continue
		}
		for _, g := range set.diags {
			if set.version != version {
				// Move it to the newer text; one that cannot be moved
				// is left out.
				if !set.kept || !kept || !have {
					continue
				}
				a, ok1 := d.sync.MapOffsetTo(set.version, version, g.Span.Start, buffer.After)
				b, ok2 := d.sync.MapOffsetTo(set.version, version, g.Span.End, buffer.Before)
				if !ok1 || !ok2 {
					continue
				}
				g.Span = Span{a, max(a, b)}
				r := t.Range(g.Span.Start, g.Span.End)
				g.Range = Range{Position(r.Start), Position(r.End)}
			}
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
