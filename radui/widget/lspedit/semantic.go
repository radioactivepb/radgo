package lspedit

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/highlight"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

const (
	semDelay       = 250 * time.Millisecond // from the last edit to the ask
	semScrollDelay = 100 * time.Millisecond // from a scroll to the ask
	semRetryDelay  = time.Second            // from a failed answer to the next ask
	semRetries     = 3                      // asks after failures in a row
	semBigFile     = 1000                   // lines from which the lines in view are asked for first
	semMinLines    = 200                    // the fewest lines a range ask covers
	semMaxKinds    = 4096                   // kinds kept; tokens of others get no look
	// semMaxWork bounds the tokens times the changes since the ask that
	// an answer is moved through on the UI goroutine (about 50 ms). A
	// later answer has less to do.
	semMaxWork = 2_000_000
	// semMaxTokens is how many tokens a CodeEditor keeps.
	semMaxTokens = 100_000
)

// semantic is the state of a Binding's semantic tokens for one server.
// One request at a time asks for them, a moment after the last edit; until
// its answer the editor moves the tokens it has along with the text.
type semantic struct {
	full   bool // ask for the whole document
	ranged bool // ask for the lines in view only

	prev    *lsp.SemanticTokens // the last whole answer, for a delta
	shown   bool                // a whole answer was shown
	busy    bool                // a request waits for its answer
	again   bool                // ask again once it has come
	changes int                 // buffer changes since the last ask
	retries int                 // failures in a row
	timer   func()              // stops the timer that asks, nil for none
	unwatch func()

	// For ranged: the last range that was asked for, in the text of
	// coverVer, and whether the text changed since.
	cover    lsp.Span
	coverVer int32
	stale    bool

	// kinds are the token types with modifiers seen, by the editor's
	// CodeToken.Kind, with their looks in the theme lookFor.
	kinds   []semKind
	kindOf  map[string]int
	lookFor *highlight.Theme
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
	b.sem = semantic{full: caps.SemanticTokens, ranged: !caps.SemanticTokens && caps.SemanticTokensRange, stale: true, kindOf: map[string]int{}}
	if b.opt.NoSemanticTokens || !b.sem.full && !b.sem.ranged {
		b.sem.full, b.sem.ranged = false, false
		return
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
	if b.sem.timer != nil {
		b.sem.timer()
	}
	b.sem = semantic{}
	b.ed.SetTokens(nil, nil)
}

// semLater asks after d. A timer that runs already stays, unless restart
// is set.
func (b *Binding) semLater(d time.Duration, restart bool) {
	s := &b.sem
	if !s.full && !s.ranged || s.timer != nil && !restart {
		return
	}
	if s.timer != nil {
		s.timer()
	}
	s.timer = b.r.After(d, func() {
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
		b.semLater(semDelay, false)
	})
}

// scrolled is the editor's OnScroll.
func (b *Binding) scrolled(p gfx.Point) {
	if b.saved.onScroll != nil {
		b.saved.onScroll(p)
	}
	if b.sem.ranged {
		b.semLater(semScrollDelay, false)
	}
}

// semAsk asks for tokens, or notes to do so when the last answer has come.
func (b *Binding) semAsk() {
	s := &b.sem
	switch {
	case b.doc == nil || !s.full && !s.ranged:
		return
	case s.busy:
		s.again = true
		return
	case s.ranged:
		if view := b.viewSpan(0); !s.stale {
			from, to, ok := b.span(s.coverVer, s.cover)
			if ok && from <= view.Start && view.End <= to {
				return
			}
		}
		s.stale = false
		s.cover, s.coverVer = b.viewSpan(1), b.doc.Version()
		s.busy, s.changes = true, 0
		b.semAskRange(s.cover, func(err error) { b.semDone(err) })
		return
	}
	s.busy, s.changes = true, 0
	if !s.shown && b.c.Capabilities().SemanticTokensRange && b.ed.Buffer().LineCount() >= semBigFile {
		// The whole of a large file may take the server a while: show
		// the lines in view first.
		b.semAskRange(b.viewSpan(1), nil)
	}
	p := b.doc.SemanticTokensDelta(s.prev)
	wait(b, p, func(r *lsp.SemanticTokens, err error) {
		if err == nil {
			s.prev = r
			if toks, ok := b.semTokens(r, p.Version()); ok {
				s.shown = true
				b.ed.SetTokens(toks, b.semLook)
			}
		}
		b.semDone(err)
	})
}

// semAskRange asks for the tokens of sp and puts them in place of those
// shown there. done, if not nil, runs after it; without it a whole answer
// is on its way too, and is not replaced.
func (b *Binding) semAskRange(sp lsp.Span, done func(error)) {
	p := b.doc.SemanticTokensRange(sp.Start, sp.End)
	v := b.doc.Version()
	wait(b, p, func(r *lsp.SemanticTokens, err error) {
		if from, to, ok := b.span(v, sp); err == nil && ok && (done != nil || !b.sem.shown) {
			if toks, ok := b.semTokens(r, p.Version()); ok {
				b.ed.SetTokens(joinTokens(b.ed.Tokens(), toks, from, to), b.semLook)
			}
		}
		if done != nil {
			done(err)
		}
	})
}

// semDone follows an answer: it asks again when the text changed since or
// the answer was an error that may pass.
func (b *Binding) semDone(err error) {
	s := &b.sem
	s.busy = false
	again := s.again
	s.again = false
	switch {
	case err == nil:
		s.retries = 0
	case errors.Is(err, lsp.ErrClosed):
		return
	case errors.Is(err, lsp.ErrTooLarge), errors.Is(err, lsp.ErrUnsupported):
		// Asking again gives the same. The lines in view may be few
		// enough.
		s.prev = nil
		s.ranged = s.full && b.c.Capabilities().SemanticTokensRange
		s.full = false
		s.stale, again = true, s.ranged
		if !s.ranged {
			b.ed.SetTokens(nil, nil)
		}
	default:
		if !errors.Is(err, lsp.ErrContentModified) && !errors.Is(err, lsp.ErrCancelled) {
			s.prev = nil // ask for the whole next
		}
		s.stale = true
		if !again && s.timer == nil && s.retries < semRetries {
			s.retries++
			b.semLater(semRetryDelay, false)
		}
	}
	if again {
		b.semAsk()
	}
}

// viewSpan returns the lines in view and as many as more views above and
// below, at least semMinLines lines when more is not 0.
func (b *Binding) viewSpan(more int) lsp.Span {
	snap := b.ed.Buffer().Snapshot()
	h := b.ed.Bounds().H
	first := snap.LineOf(b.ed.OffsetAt(gfx.Point{Y: -h * float64(more)}))
	last := snap.LineOf(b.ed.OffsetAt(gfx.Point{Y: h * float64(1+more)}))
	if more > 0 {
		last = max(last, min(first+semMinLines, snap.LineCount())-1)
	}
	return lsp.Span{Start: snap.LineStart(first), End: snap.LineEnd(last)}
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
func (b *Binding) semTokens(r *lsp.SemanticTokens, v int32) (toks []widget.CodeToken, ok bool) {
	if r == nil {
		return nil, true
	}
	moved := v != b.doc.Version()
	if moved && b.sem.changes > semMaxWork/max(1, len(r.Tokens)) {
		return nil, false
	}
	snap := b.ed.Buffer().Snapshot()
	toks = make([]widget.CodeToken, 0, len(r.Tokens))
	// The tokens of an answer share their Modifiers, so the first one's
	// address stands for them.
	type key struct {
		typ string
		mod *string
	}
	seen := map[key]int{}
	at := 0
	for i := range r.Tokens {
		t := &r.Tokens[i]
		k := key{typ: t.Type}
		if len(t.Modifiers) > 0 {
			k.mod = &t.Modifiers[0]
		}
		kind, known := seen[k]
		if !known {
			kind = b.semKind(t.Type, t.Modifiers)
			seen[k] = kind
		}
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
	key := typ + "\x00" + strings.Join(mods, "\x00")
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
		t = b.r.Theme()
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
