package lspedit

import (
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
)

// What a Binding asks for besides semantic tokens: diagnostics (pulled),
// folding ranges, inlay hints and code lenses. Each is asked when the
// document opens, a moment after the last edit and when the server wants
// it, one request at a time. An answer about a text that has changed since
// is dropped: the edit has set the timer for another ask.

// askDelay is the time from the last edit to an ask.
const askDelay = semDelay

// puller asks for one of those things.
type puller struct {
	ask    func()       // sends the request; nil when the feature is off
	timer  func()       // stops the timer that asks, nil for none
	on     *widget.Root // whose timer it is
	cancel func()       // cancels the request that waits
	seq    int          // of that request
	busy   bool         // a request waits for its answer
	again  bool         // ask again once it has come
	tries  int          // failures in a row
}

// extras is the state of those pullers for one server.
type extras struct {
	diag, fold, hint, lens puller
	unwatch                func()

	// The runs of lines that were last asked for inlay hints, in the
	// text of hintVer.
	hintCover []lsp.Span
	hintVer   int32
	// hintWhole is set when the server gives hints far outside the range
	// it is asked for, so that several asks would each bring the whole
	// file's; hintSplit when the whole was too much all the same.
	hintWhole, hintSplit bool
	// scrollTimer stops the timer that follows a scroll, nil for none.
	scrollTimer func()
	scrollOn    *widget.Root // whose timer it is

	lensState
}

// pullers returns all of them.
func (b *Binding) pullers() [4]*puller {
	x := &b.ext
	return [4]*puller{&x.diag, &x.fold, &x.hint, &x.lens}
}

// extrasOpen starts asking the server of the document that open opened.
func (b *Binding) extrasOpen() {
	caps := b.c.Capabilities()
	b.ext = extras{}
	x := &b.ext
	if b.c.PullsDiagnostics() {
		x.diag.ask = b.askDiagnostics
	}
	if caps.FoldingRanges && !b.opt.NoFolding {
		x.fold.ask = b.askFolds
	} else {
		b.clearFolds() // those of an earlier server
	}
	if caps.InlayHints && b.opt.InlayHints {
		x.hint.ask = b.askHints
	}
	if caps.CodeLens && b.opt.CodeLenses {
		x.lens.ask = b.askLenses
	}
	if x.diag.ask == nil && x.fold.ask == nil && x.hint.ask == nil && x.lens.ask == nil {
		return
	}
	x.unwatch = b.ed.Buffer().WatchEdits(func([]buffer.Change) { b.extrasEdited() })
	for _, p := range b.pullers() {
		if p.ask != nil {
			p.ask()
		}
	}
}

// extrasClose stops asking, and takes the inlay hints and code lenses off
// the editor. The fold ranges stay: they move with the text, and a server
// that starts again sends new ones.
func (b *Binding) extrasClose() {
	for _, p := range b.pullers() {
		p.stop()
	}
	b.dropResolves()
	if b.ext.scrollTimer != nil {
		b.ext.scrollTimer()
	}
	if b.ext.unwatch != nil {
		b.ext.unwatch()
	}
	b.ext = extras{}
	if b.hintsSet {
		b.hintsSet = false
		b.ed.SetInlayHints(nil)
	}
	if b.lensesSet {
		b.lensesSet = false
		b.ed.SetCodeLenses(nil)
	}
}

// extrasEdited follows an edit: what was asked about the old text is
// cancelled, and asked again when the typing pauses.
func (b *Binding) extrasEdited() {
	for _, p := range b.pullers() {
		p.drop()
		p.tries = 0
		b.later(p, askDelay, true)
	}
	b.dropResolves()
	// A change in one file may change what is wrong in the others.
	if b.ws == nil || b.c == nil || !b.c.Capabilities().InterFileDiagnostics {
		return
	}
	for _, o := range b.ws.bindings {
		if o != b && o.c == b.c {
			o.later(&o.ext.diag, askDelay, true)
		}
	}
}

// later has p ask after d. A timer that runs already stays, unless restart
// is set or its window is not the editor's any more: it may have closed,
// and drops its timers then.
func (b *Binding) later(p *puller, d time.Duration, restart bool) {
	r := b.ui()
	if p.ask == nil || p.timer != nil && p.on == r && !restart {
		return
	}
	if p.timer != nil {
		p.timer()
	}
	p.on = r
	p.timer = r.After(d, func() {
		p.timer = nil
		switch {
		case b.doc == nil || p.ask == nil:
		case p.busy:
			p.again = true
		default:
			p.ask()
		}
	})
}

// drop cancels the request that waits.
func (p *puller) drop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.seq++
	p.busy, p.again = false, false
}

// stop cancels the request and the timer.
func (p *puller) stop() {
	p.drop()
	if p.timer != nil {
		p.timer()
		p.timer = nil
	}
	p.ask = nil
}

// pull waits for r, the request p made, and gives its answer to apply when
// it is about the text as it is now.
func pull[T any](b *Binding, p *puller, r *lsp.Pending[T], apply func(T)) {
	pullAll(b, p, []*lsp.Pending[T]{r}, func(res []T) { apply(res[0]) }, nil)
}

// pullAll is pull for the requests that one ask of p made, whose answers
// apply takes together, in their order. A part with too much in it is left
// out; when all are, tooLarge, if not nil, reports whether to ask again.
func pullAll[T any](b *Binding, p *puller, rs []*lsp.Pending[T], apply func([]T), tooLarge func() bool) {
	p.seq++
	seq := p.seq
	p.busy, p.cancel = true, func() {
		for _, r := range rs {
			r.Cancel()
		}
	}
	res := make([]T, len(rs))
	left, large := len(rs), 0
	var failed error
	for i, r := range rs {
		wait(b, r, func(x T, err error) {
			if seq != p.seq {
				return // cancelled, or replaced by a later ask
			}
			res[i] = x
			switch {
			case errors.Is(err, lsp.ErrTooLarge):
				large++
			case err != nil && failed == nil:
				failed = err
			}
			if left--; left > 0 {
				return
			}
			p.busy, p.cancel = false, nil
			again := p.again
			p.again = false
			switch {
			case failed == nil:
				p.tries = 0
				older := func(r *lsp.Pending[T]) bool { return r.Version() != b.doc.Version() }
				switch {
				case large == len(rs):
					again = tooLarge != nil && tooLarge() || again
				case !slices.ContainsFunc(rs, older):
					apply(res)
				}
			case errors.Is(failed, lsp.ErrClosed):
				// The server is gone.
			case p.tries < semRetries:
				// Such as "content modified" while the server starts.
				p.tries++
				b.later(p, semRetryDelay, false)
			}
			if again && p.ask != nil {
				p.ask()
			}
		})
	}
}

// refreshed notes, on the client's dispatch goroutine, that the server
// wants to be asked again, and posts what does that. flag joins refreshes
// that come close together.
func (b *Binding) refreshed(flag *atomic.Bool, p func() *puller) func() {
	return func() {
		if !flag.CompareAndSwap(false, true) {
			return // one is on its way to the UI goroutine
		}
		b.r.Post(func() {
			flag.Store(false)
			if !b.closed && b.doc != nil {
				b.later(p(), askDelay, false)
			}
		})
	}
}

// askDiagnostics pulls the diagnostics. They arrive at the document's
// OnDiagnostics with the pushed ones.
func (b *Binding) askDiagnostics() {
	pull(b, &b.ext.diag, b.doc.PullDiagnostics(), func(*lsp.DiagnosticReport) {})
}
