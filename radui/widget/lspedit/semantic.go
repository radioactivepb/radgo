package lspedit

import (
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/viewhook"
)

const (
	semDelay       = 250 * time.Millisecond // from the last edit to the ask
	semScrollDelay = 100 * time.Millisecond // from a scroll to the ask
	semRetryDelay  = time.Second            // from a failed answer to the next ask
	semRetries     = 3                      // asks after failures in a row, before giving up
	semBigFile     = 1000                   // lines from which the lines in view are asked for first
	semMinLines    = 200                    // the fewest lines a range ask covers
	maxRuns        = 32                     // the most requests one ask of the lines in view makes
	semMaxKinds    = 4096                   // kinds kept; tokens of others get no look
	// semMaxWork bounds the tokens times the changes since the ask that
	// an answer is moved through on the UI goroutine (about 50 ms). A
	// later answer has less to do.
	semMaxWork = 2_000_000
	// semMaxTokens is how many tokens a CodeEditor keeps.
	semMaxTokens = 100_000
	// semPatience is how long a request may take once the text has
	// changed since; then it is cancelled, so that one lost answer does
	// not stop the colours for good. It doubles with each one lost in a
	// row, up to semPatience << semPatienceMax.
	semPatience    = 30 * time.Second
	semPatienceMax = 4
)

// semMode is what a Binding asks for.
type semMode uint8

const (
	semOff    semMode = iota
	semWhole          // the whole document
	semView           // the lines in view
	semTooBig         // nothing until the text is smaller: the whole is too much, and the server has no ranges
)

// semantic is the state of a Binding's semantic tokens for one server.
// One request at a time asks for them, a moment after the last edit; until
// its answer the editor moves the tokens it has along with the text.
type semantic struct {
	mode semMode

	prev    *lsp.SemanticTokens // the last whole answer, for a delta
	busy    bool                // a request waits for its answer
	again   bool                // ask again once it has come
	changes int                 // buffer changes so far
	retries int                 // failures in a row
	timer   func()              // stops the timer that asks, nil for none
	timerOn *widget.Root        // whose timer it is
	unwatch func()

	cancel   func() // cancels the request that waits
	patience func() // stops the timer for it (semPatience)
	slow     bool   // that timer has run out
	gaveUp   bool   // it was cancelled for that
	lost     int    // requests given up in a row
	// The request for the lines in view of a large file that goes with
	// the first one for the whole; early cancels it, nil for none.
	early   func()
	earlyOn bool // it was made

	// When the whole failed for good: the text's length then (askLen is
	// that of the last ask), 0 for never. A refresh is worth another try
	// (retry) unless the whole was too much.
	askLen  int
	failLen int
	tooMuch bool
	retry   bool

	// For semView: the last runs of lines that were asked for, in the
	// text of coverVer, and whether the text changed since.
	cover    []lsp.Span
	coverVer int32
	stale    bool

	// kinds are the token types with modifiers seen, by the editor's
	// CodeToken.Kind, with their looks in the theme lookFor. modBit
	// gives each modifier of the server's legend a bit.
	kinds   []semKind
	kindOf  map[semKey]int
	modBit  map[string]uint32
	lookFor *highlight.Theme
}

// semKey is a token type with modifiers.
type semKey struct {
	typ  string
	mods uint32
}

type semKind struct {
	typ  string
	mods []string
	look widget.TextStyle
	done bool // look is set
}

// semOpen starts asking for the tokens of the document that open opened.
func (b *Binding) semOpen() {
	caps := b.c.Capabilities()
	b.sem = semantic{stale: true, kindOf: map[semKey]int{}, modBit: map[string]uint32{}}
	switch {
	case b.opt.NoSemanticTokens:
		return
	case caps.SemanticTokens:
		b.sem.mode = semWhole
	case caps.SemanticTokensRange:
		b.sem.mode = semView
	default:
		return
	}
	for i, m := range caps.SemanticTokenModifiers {
		b.sem.modBit[m] = 1 << i
	}
	b.sem.unwatch = b.ed.Buffer().WatchEdits(func(cs []buffer.Change) {
		b.sem.changes += len(cs)
		b.sem.stale = true
		b.semLater(semDelay, true)
	})
	b.semAsk()
}

// semClose stops asking and takes the tokens off the editor.
func (b *Binding) semClose() {
	if b.sem.unwatch == nil {
		return
	}
	b.sem.unwatch()
	for _, stop := range []func(){b.sem.timer, b.sem.patience, b.sem.cancel, b.sem.early} {
		if stop != nil {
			stop()
		}
	}
	// Before the kinds go: SetTokens compares the looks.
	b.ed.SetTokens(nil, nil)
	b.sem = semantic{}
}

// semLater asks after d. A timer that runs already stays, unless restart
// is set or its window is not the editor's any more (later).
func (b *Binding) semLater(d time.Duration, restart bool) {
	s, r := &b.sem, b.ui()
	if s.mode == semOff || s.timer != nil && s.timerOn == r && !restart {
		return
	}
	if s.timer != nil {
		s.timer()
	}
	s.timerOn = r
	s.timer = r.After(d, func() {
		s.timer = nil
		b.semAsk()
	})
}

// semRefreshed is the document's OnSemanticTokensRefresh, on the client's
// dispatch goroutine.
func (b *Binding) semRefreshed() {
	if !b.refresh.CompareAndSwap(false, true) {
		return // one is on its way to the UI goroutine
	}
	b.r.Post(func() {
		b.refresh.Store(false)
		b.sem.stale = true
		b.sem.retry = !b.sem.tooMuch // the server may know more now
		b.semLater(semDelay, false)
	})
}

// scrolled is the editor's OnScroll.
func (b *Binding) scrolled(p gfx.Point) {
	if b.saved.onScroll != nil {
		b.saved.onScroll(p)
	}
	b.follow()
}

// viewChanged is called when other lines have come into view, by a scroll
// or anything else, such as a taller editor. It can be called during
// layout.
func (b *Binding) viewChanged() {
	if b.onView != nil {
		b.onView()
	}
	b.follow()
}

// follow asks, a moment later, about the lines that have come into view.
func (b *Binding) follow() {
	if b.sem.mode == semView {
		b.semLater(semScrollDelay, false)
	}
	b.viewScrolled()
}

// semAsk asks for tokens, or notes to do so when the last answer has come.
func (b *Binding) semAsk() {
	s := &b.sem
	if b.doc == nil || s.mode == semOff {
		return
	}
	if s.busy {
		s.again = true
		if s.slow {
			b.semGiveUp()
		}
		return
	}
	caps := b.c.Capabilities()
	if s.mode != semWhole && caps.SemanticTokens {
		// Asking for the lines in view works too, so there only a text
		// that is clearly smaller is worth the time.
		least := s.failLen
		if s.mode == semView {
			least -= least / 10
		}
		if s.retry || b.ed.Buffer().Len() < least {
			s.mode, s.prev = semWhole, nil
		}
	}
	s.retry = false
	switch s.mode {
	case semTooBig:
		return
	case semView:
		if !s.stale && b.semCovered() {
			return
		}
		s.stale = false
		s.cover, s.coverVer = b.askRuns(), b.doc.Version()
		b.semWait(b.semAskRuns(s.cover, b.semDone))
		return
	}
	if !s.earlyOn && caps.SemanticTokensRange && b.ed.Buffer().LineCount() >= semBigFile {
		// The whole of a large file may take the server a while: show
		// the lines in view first.
		s.early = b.semAskRuns(b.askRuns(), nil)
	}
	s.earlyOn, s.askLen = true, b.ed.Buffer().Len()
	p, changes := b.doc.SemanticTokensDelta(s.prev), s.changes
	b.semWait(p.Cancel)
	wait(b, p, func(r *lsp.SemanticTokens, err error) {
		if err == nil {
			b.semDropEarly()
			s.prev, s.failLen = r, 0
			if toks, ok := b.semTokens(r, p.Version(), s.changes-changes); ok {
				b.ed.SetTokens(toks, b.semLook)
			}
		}
		b.semDone(err)
	})
}

// semDropEarly cancels the early request for the lines in view.
func (b *Binding) semDropEarly() {
	if b.sem.early != nil {
		b.sem.early()
		b.sem.early = nil
	}
}

// semGiveUp cancels the request that waits; semDone goes on from there.
func (b *Binding) semGiveUp() {
	b.sem.gaveUp = true
	b.sem.cancel()
}

// semWait notes that a request, which cancel cancels, waits for its answer.
func (b *Binding) semWait(cancel func()) {
	s := &b.sem
	s.busy, s.slow, s.gaveUp, s.cancel = true, false, false, cancel
	s.patience = b.ui().After(semPatience<<min(s.lost, semPatienceMax), func() {
		s.patience, s.slow = nil, true
		if s.again {
			b.semGiveUp()
		}
	})
}

// semCovered reports whether the lines in view are among those last asked
// for.
func (b *Binding) semCovered() bool {
	cover := make([]lsp.Span, len(b.sem.cover))
	for i, sp := range b.sem.cover {
		from, to, ok := b.span(b.sem.coverVer, sp)
		if !ok {
			return false
		}
		cover[i] = lsp.Span{Start: from, End: to}
	}
	return covered(cover, b.shownRuns(0))
}

// semAskRuns asks for the tokens of each of runs and puts them in place of
// those shown there, and returns what cancels that. done runs once all
// have been answered, with the first error; nil means the requests go with
// one for the whole, which ends them.
func (b *Binding) semAskRuns(runs []lsp.Span, done func(error)) (cancel func()) {
	early, left := done == nil, len(runs)
	var failed error
	cancels := make([]func(), 0, len(runs))
	for _, sp := range runs {
		p, v, changes := b.doc.SemanticTokensRange(sp.Start, sp.End), b.doc.Version(), b.sem.changes
		cancels = append(cancels, p.Cancel)
		wait(b, p, func(r *lsp.SemanticTokens, err error) {
			if early && b.sem.early == nil {
				return // the whole came first
			}
			if from, to, ok := b.span(v, sp); err == nil && ok {
				if toks, ok := b.semTokens(r, p.Version(), b.sem.changes-changes); ok {
					old := b.ed.Tokens()
					if len(old)+len(toks) > semMaxTokens {
						old = b.tokensIn(old, v, runs)
					}
					b.ed.SetTokens(joinTokens(old, toks, from, to), b.semLook)
				}
			}
			if failed == nil {
				failed = err
			}
			switch left--; {
			case left > 0:
			case early:
				b.sem.early = nil
			default:
				done(failed)
			}
		})
	}
	return func() {
		for _, cancel := range cancels {
			cancel()
		}
	}
}

// semDone follows an answer: it asks again when the text changed since or
// the answer was an error that may pass.
func (b *Binding) semDone(err error) {
	s := &b.sem
	s.busy = false
	if s.patience != nil {
		s.patience()
		s.patience = nil
	}
	again := s.again
	s.again = false
	tooMany := errors.Is(err, lsp.ErrTooLarge)
	passes := errors.Is(err, lsp.ErrContentModified) || errors.Is(err, lsp.ErrCancelled)
	ranges := b.c.Capabilities().SemanticTokensRange
	lost := s.gaveUp && err != nil
	if lost {
		s.lost++
	} else {
		s.lost = 0
	}
	// The server refuses the whole, as gopls does for files over 100,000
	// bytes. It is asked a few times before that is taken as its last
	// word, as it may only be starting.
	refused := err != nil && !passes && s.prev == nil && (s.failLen > 0 || s.retries >= semRetries)
	switch {
	case err == nil:
		s.retries = 0
	case errors.Is(err, lsp.ErrClosed):
		return
	case s.mode == semWhole && (tooMany || ranges && (lost || refused)):
		// The lines in view may do.
		b.semDropEarly()
		s.failLen, s.tooMuch = s.askLen, tooMany || lost
		s.prev, s.stale, s.retries = nil, true, 0
		if ranges {
			s.mode, again = semView, true
		} else {
			s.mode = semTooBig
			b.ed.SetTokens(nil, nil)
		}
	case tooMany:
		// So are these lines: wait for an edit or a scroll.
	default:
		if !passes {
			s.prev = nil // ask for the whole next
		}
		s.stale = true
		if s.retries < semRetries {
			s.retries++
			if !again {
				b.semLater(semRetryDelay, false)
			}
		}
	}
	if again {
		b.semAsk()
	}
}

// viewLines returns the first and last of the lines in view and as many as
// more views above and below, at least semMinLines lines when more is not
// 0.
func (b *Binding) viewLines(more int) (first, last int) {
	snap := b.ed.Buffer().Snapshot()
	h := b.ed.Bounds().H
	first = snap.LineOf(b.ed.OffsetAt(gfx.Point{Y: -h * float64(more)}))
	last = snap.LineOf(b.ed.OffsetAt(gfx.Point{Y: h * float64(1+more)}))
	if more > 0 {
		last = max(last, min(first+semMinLines, snap.LineCount())-1)
	}
	return first, last
}

// shownRuns returns the lines of viewLines(more) that no closed fold
// hides, as runs in order.
func (b *Binding) shownRuns(more int) []lsp.Span {
	first, last := b.viewLines(more)
	return b.lineSpans(viewhook.Shown(b.ed, first, last))
}

// askRuns returns what to ask about for the view: the shown lines in it and
// a view above and below, in at most maxRuns runs.
func (b *Binding) askRuns() []lsp.Span {
	first, last := b.viewLines(1)
	runs := viewhook.Shown(b.ed, first, last)
	if len(runs) > maxRuns {
		first, last = b.viewLines(0)
		runs = fewerRuns(runs, first, last)
	}
	return b.lineSpans(runs)
}

// lineSpans is the text of runs of lines.
func (b *Binding) lineSpans(runs [][2]int) []lsp.Span {
	snap := b.ed.Buffer().Snapshot()
	out := make([]lsp.Span, len(runs))
	for i, r := range runs {
		out[i] = lsp.Span{Start: snap.LineStart(r[0]), End: snap.LineEnd(r[1])}
	}
	return out
}

// fewerRuns brings runs of shown lines, in order, down to maxRuns: those
// farthest from the view, lines first to last, are left out, and then those
// with the fewest hidden lines between them are joined.
func fewerRuns(runs [][2]int, first, last int) [][2]int {
	before, after := 0, 0 // the runs outside the view
	for _, r := range runs {
		switch {
		case r[1] < first:
			before++
		case r[0] > last:
			after++
		}
	}
	for len(runs) > maxRuns && before+after > 0 {
		if before >= after {
			runs, before = runs[1:], before-1
		} else {
			runs, after = runs[:len(runs)-1], after-1
		}
	}
	join := len(runs) - maxRuns
	if join <= 0 {
		return runs
	}
	gaps := make([]int, len(runs)-1) // the run after each gap, smallest first
	for i := range gaps {
		gaps[i] = i + 1
	}
	slices.SortStableFunc(gaps, func(i, j int) int {
		return (runs[i][0] - runs[i-1][1]) - (runs[j][0] - runs[j-1][1])
	})
	joined := make([]bool, len(runs))
	for _, i := range gaps[:join] {
		joined[i] = true
	}
	out := make([][2]int, 0, maxRuns)
	for i, r := range runs {
		if joined[i] {
			out[len(out)-1][1] = r[1]
		} else {
			out = append(out, r)
		}
	}
	return out
}

// covered reports whether each run of view lies in one of cover; both are
// in order.
func covered(cover, view []lsp.Span) bool {
	i := 0
	for _, v := range view {
		for i < len(cover) && cover[i].End < v.End {
			i++
		}
		if i == len(cover) || cover[i].Start > v.Start {
			return false
		}
	}
	return true
}

// tokensIn returns those of toks, which are in order, that are in one of
// runs, spans in the text of version v.
func (b *Binding) tokensIn(toks []widget.CodeToken, v int32, runs []lsp.Span) []widget.CodeToken {
	var out []widget.CodeToken
	i := 0
	for _, r := range runs {
		from, to, ok := b.span(v, r)
		if !ok {
			return nil
		}
		for ; i < len(toks) && toks[i].Start < to; i++ {
			if toks[i].End > from {
				out = append(out, toks[i])
			}
		}
	}
	return out
}

// joinTokens puts toks, the tokens of [from, to) and some near it, in
// place of the old ones there.
func joinTokens(old, toks []widget.CodeToken, from, to int) []widget.CodeToken {
	if len(toks) > 0 {
		from, to = min(from, toks[0].Start), max(to, toks[len(toks)-1].End)
	}
	i := 0
	for i < len(old) && old[i].End <= from {
		i++
	}
	j := i
	for j < len(old) && old[j].Start < to {
		j++
	}
	if i+len(toks)+len(old)-j > semMaxTokens {
		return toks
	}
	return slices.Concat(old[:i], toks, old[j:])
}

// semTokens turns an answer about the text of version v into the editor's
// tokens in the current text. ok is false when that is too much work or v
// is no longer known; an edit has then set the timer for another ask.
// changes is how many changes the text has had since the ask.
func (b *Binding) semTokens(r *lsp.SemanticTokens, v int32, changes int) (toks []widget.CodeToken, ok bool) {
	if r == nil {
		return nil, true
	}
	moved := v != b.doc.Version()
	if moved && changes > semMaxWork/max(1, len(r.Tokens)) {
		return nil, false
	}
	snap := b.ed.Buffer().Snapshot()
	toks = make([]widget.CodeToken, 0, len(r.Tokens))
	at := 0
	for i := range r.Tokens {
		t := &r.Tokens[i]
		kind := b.semKind(t.Type, t.Modifiers)
		sp := t.Span
		if moved {
			if sp, ok = b.moveToken(snap, v, sp); !ok {
				return nil, false
			}
			sp.Start = max(sp.Start, at)
			if sp.End <= sp.Start {
				continue
			}
			at = sp.End
		}
		toks = append(toks, widget.CodeToken{Start: sp.Start, End: sp.End, Kind: kind})
	}
	return toks, true
}

// moveToken moves a token's span from version v to the current text snap,
// as CodeEditor.SetTokens says tokens follow edits: a word typed on at
// either end stays one token, and a line break ends it.
func (b *Binding) moveToken(snap buffer.Snapshot, v int32, sp lsp.Span) (lsp.Span, bool) {
	start, ok1 := b.doc.MapOffset(v, sp.Start, buffer.After)
	end, ok2 := b.doc.MapOffset(v, sp.End, buffer.Before)
	if !ok1 || !ok2 || end <= start {
		return lsp.Span{}, ok1 && ok2
	}
	if end-start != sp.End-sp.Start {
		end = min(end, snap.LineEnd(snap.LineOf(start)))
	}
	// What was inserted exactly at an end lies between where the two
	// biases put it.
	if lo, _ := b.doc.MapOffset(v, sp.Start, buffer.Before); lo < start && wordByte(snap.ByteAt(start)) {
		for start > lo && wordByte(snap.ByteAt(start-1)) {
			start--
		}
	}
	if hi, _ := b.doc.MapOffset(v, sp.End, buffer.After); end < hi && end > start && wordByte(snap.ByteAt(end-1)) {
		for end < hi && wordByte(snap.ByteAt(end)) {
			end++
		}
	}
	return lsp.Span{Start: start, End: end}, true
}

// wordByte reports whether x is part of a word, as wordText does.
func wordByte(x byte) bool {
	return x == '_' || x >= utf8.RuneSelf || '0' <= x && x <= '9' || 'a' <= x|0x20 && x|0x20 <= 'z'
}

// semKind returns the kind number of a token type with modifiers, or -1
// when there are too many.
func (b *Binding) semKind(typ string, mods []string) int {
	s := &b.sem
	key := semKey{typ: typ}
	for _, m := range mods {
		key.mods |= s.modBit[m]
	}
	k, ok := s.kindOf[key]
	if !ok {
		if k = len(s.kinds); k == semMaxKinds {
			return -1
		}
		s.kinds = append(s.kinds, semKind{typ: typ, mods: mods})
		s.kindOf[key] = k
	}
	return k
}

// semLook returns the look of a kind, for CodeEditor.SetTokens.
func (b *Binding) semLook(kind int) widget.TextStyle {
	s := &b.sem
	if kind < 0 || kind >= len(s.kinds) {
		return widget.TextStyle{}
	}
	k := &s.kinds[kind]
	if b.opt.SemanticStyle != nil {
		return b.opt.SemanticStyle(k.typ, k.mods)
	}
	if b.ed.Styler() != nil && slices.Contains(lexicalTypes, k.typ) {
		return widget.TextStyle{}
	}
	if th := b.semTheme(); th != s.lookFor {
		s.lookFor = th
		for i := range s.kinds {
			s.kinds[i].done = false
		}
	}
	if !k.done {
		k.look, k.done = ThemeStyle(s.lookFor)(k.typ, k.mods), true
	}
	return k.look
}

// semTheme returns the colour theme of the editor's syntax highlighter,
// or, without one, VS Code's for the editor's light or dark theme.
func (b *Binding) semTheme() *highlight.Theme {
	if h, ok := b.ed.Styler().(interface{ Theme() *highlight.Theme }); ok {
		if th := h.Theme(); th != nil {
			return th
		}
	}
	t := b.ed.Theme()
	if t == nil {
		t = b.ui().Theme()
	}
	i := 0
	if t.Scheme == widget.Dark {
		i = 1
	}
	if b.plain[i] == nil {
		b.plain[i] = themes.ForMode(i == 1)
	}
	return b.plain[i]
}

// lexicalTypes are the token types a syntax highlighter knows as well as
// the server does, and in more detail (the escapes in a string) and
// sooner.
var lexicalTypes = []string{"keyword", "string", "number", "regexp", "operator", "modifier", "bracket"}

// semScopes are the TextMate scopes whose colours token types get, as in
// VS Code: the first that the theme colours counts. A type with ".name"
// is for tokens with that modifier, and comes before the type alone.
var semScopes = map[string][]string{
	"comment":                 {"comment"},
	"string":                  {"string"},
	"keyword":                 {"keyword.control"},
	"modifier":                {"storage.modifier"},
	"number":                  {"constant.numeric"},
	"regexp":                  {"constant.regexp"},
	"operator":                {"keyword.operator"},
	"namespace":               {"entity.name.namespace"},
	"type":                    {"entity.name.type", "support.type"},
	"type.defaultLibrary":     {"support.type"},
	"struct":                  {"entity.name.type.struct"},
	"class":                   {"entity.name.type.class", "support.class"},
	"class.defaultLibrary":    {"support.class"},
	"interface":               {"entity.name.type.interface"},
	"concept":                 {"entity.name.type"},
	"enum":                    {"entity.name.type.enum"},
	"typeParameter":           {"entity.name.type.parameter"},
	"function":                {"entity.name.function", "support.function"},
	"function.defaultLibrary": {"support.function"},
	"method":                  {"entity.name.function.member", "support.function"},
	"member":                  {"entity.name.function.member", "support.function"},
	"macro":                   {"entity.name.function.preprocessor"},
	"decorator":               {"entity.name.decorator", "entity.name.function"},
	"variable":                {"variable.other.readwrite", "entity.name.variable"},
	"variable.readonly":       {"variable.other.constant"},
	"variable.defaultLibrary": {"support.variable"},
	"parameter":               {"variable.parameter"},
	"property":                {"variable.other.property"},
	"property.readonly":       {"variable.other.constant.property"},
	"property.defaultLibrary": {"support.variable.property"},
	"enumMember":              {"variable.other.enummember"},
	"event":                   {"variable.other.event"},
	"label":                   {"entity.name.label"},
}

// ThemeStyle returns a function for Options.SemanticStyle that gives a
// token the colour th has for the like in a grammar: a "function" that of
// the scope "entity.name.function", a "variable" with the modifier
// "readonly" that of "variable.other.constant", and so on, as VS Code
// does. A type it does not know, or that th gives only its default colour,
// gets the zero style, which leaves the syntax highlighter's. th must not
// be nil.
//
// A Binding without a SemanticStyle uses it with the theme of the editor's
// styler. Use it for a styler the Binding cannot ask, such as one from
// widget.CombineStylers.
//
// Experimental: new in 0.4.
func ThemeStyle(th *highlight.Theme) func(typ string, mods []string) widget.TextStyle {
	plain := th.Default().Foreground
	look := func(name string) (st widget.TextStyle, ok bool) {
		for _, scope := range semScopes[name] {
			if c := th.Style([]string{"source", scope}).Foreground; c != plain && c.A != 0 {
				return widget.TextStyle{Color: gfx.RGBA(c.R, c.G, c.B, c.A)}, true
			}
		}
		return st, false
	}
	return func(typ string, mods []string) widget.TextStyle {
		for _, m := range mods {
			if st, ok := look(typ + "." + m); ok {
				return st
			}
		}
		st, _ := look(typ)
		return st
	}
}
