package lineedit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/live"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/ttyin"
	"git.radon.win/radon/radgo/radlib/text/ansi"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

// editState is what one ReadLine remembers besides the text.
type editState struct {
	undo   []buffer // of the text shown
	typing bool     // the last change was typed text (undo groups it)
	saved  *term.State

	// The history when ReadLine began, with the edits made to entries
	// since, and the entry shown: len(hist) for the new text. left has
	// the text and undo of each one moved away from.
	hist []string
	hidx int
	left map[int]shown

	search  *searchState // a Ctrl+R or Ctrl+S search, or nil
	lastTab bool         // the last key was Tab
	// Kills that follow one another make one text for Ctrl+Y.
	killed  bool // the last key killed text
	killing bool // this key has
	more    bool // another key waits: it draws for this one too
}

// shown is a history entry, or the new text, as it was left.
type shown struct {
	buf  buffer
	undo []buffer
}

// carry is what one ReadLine leaves for the next: input typed ahead, the
// killed text, the last search and the terminal's width model. Only
// ReadLine uses it, under readMu.
type carry struct {
	queried  bool         // the width model query was done
	turnOn   bool         // the editor turns mode 2027 on while reading
	state    int          // the terminal's mode 2027 answer, 0 if none yet
	leftover []byte       // input read but not yet decoded
	dec      keys.Decoder // holds a partial sequence
	queue    []keys.Input // keys decoded but not yet used
	kill     string       // Ctrl+Y inserts it
	search   string       // the last search text that found a line

	// For Options.LiveResize: the terminal answers questions for its size,
	// how many answers are due, and since when.
	live  bool
	due   int
	asked time.Time
}

const maxUndo = 100

type chunk struct {
	data []byte
	err  error
}

// readEdit is ReadLine on a terminal.
func (e *Editor) readEdit(ctx context.Context) (line string, err error) {
	e.mu.Lock()
	saved, err := term.MakeRaw(e.in)
	if err != nil {
		e.mu.Unlock()
		e.plain = true
		return e.readPlain(ctx)
	}
	if term.EnableVT(e.out) != nil {
		// A console without escape sequences: read plain lines.
		term.Restore(e.in, saved)
		e.mu.Unlock()
		e.plain = true
		return e.readPlain(ctx)
	}
	e.raw = true
	e.mu.Unlock()
	e.edit = editState{saved: saved}
	if e.opt.History != nil {
		// Entries from a shared file may hold controls or be too long.
		for _, h := range e.opt.History.Entries() {
			if h = clean(h); h != "" && len(h) <= e.maxLine() {
				e.edit.hist = append(e.edit.hist, h)
			}
		}
		e.edit.hidx = len(e.edit.hist)
	}
	defer func() {
		e.mu.Lock()
		term.Restore(e.in, e.edit.saved)
		e.raw = false
		e.mu.Unlock()
	}()

	cols, rows := 80, 0
	if ws, err := term.Size(e.out); err == nil && ws.Col > 0 {
		cols, rows = int(ws.Col), int(ws.Row)
	}
	// Keys typed ahead of this ReadLine come first.
	dec := &e.carry.dec
	queue := e.carry.queue
	e.carry.queue = nil
	// A paste open now came from input read before this ReadLine. It may
	// never see its end marker (another program read it), so it ends
	// after a quiet pasteWait. A paste that starts later is live and
	// waits for its marker.
	stalePaste := false
	// stalled: a live paste has been quiet for livePasteWait, and its
	// text so far was shown (flushed, with no input since). It lasts
	// until that paste ends.
	stalled, flushed, flushing := false, false, false
	emit := func(in keys.Input) {
		if in.Pasted && !flushing {
			stalePaste, stalled = false, false
		}
		if cols, rows, ok := sizeReply(in.Reply); ok {
			e.mu.Lock()
			e.sizeAnswer(cols, rows)
			e.mu.Unlock()
			return
		}
		queue = append(queue, in)
	}
	dec.Feed(e.carry.leftover, emit)
	stalePaste = dec.InPaste()
	e.carry.leftover = nil
	defer func() {
		e.carry.queue = queue
		if errors.Is(err, ErrInterrupted) {
			// Ctrl+C drops type-ahead, as the terminal's own Ctrl+C does.
			// The reader goroutine has ended, so nothing reads now.
			e.carry.queue, e.carry.leftover = nil, nil
			*dec = keys.Decoder{}
			e.reader.Discard()
		}
	}()
	lastInput := time.Now()

	if !e.carry.queried {
		// Not under e.mu: the wait must not hold up Writer or Close.
		model := e.queryModel(ctx, dec, emit)
		e.mu.Lock()
		e.model = model
		e.mu.Unlock()
	}
	e.mu.Lock()
	mode := "\x1b[?2004h"
	if e.carry.turnOn {
		mode += "\x1b[?2027h"
	}
	io.WriteString(e.out, mode)
	e.region = e.newRegion(cols, rows)
	e.wake = make(chan struct{}, 1)
	e.buf = buffer{}
	e.reading = true
	e.render()
	e.mu.Unlock()

	// Read in a goroutine so resizes and ctx are seen while waiting.
	rctx, rcancel := context.WithCancel(ctx)
	chunks := make(chan chunk)
	readDone := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := e.reader.Read(rctx, buf)
			c := chunk{data: append([]byte(nil), buf[:n]...), err: err}
			select {
			case chunks <- c:
				if err != nil {
					readDone <- nil
					return
				}
			case <-rctx.Done():
				readDone <- c.data // keep what was read for the next ReadLine
				return
			}
		}
	}()
	defer func() {
		rcancel()
		e.carry.leftover = <-readDone
		e.mu.Lock()
		e.reading = false
		if t := e.partial.Take(); t != nil {
			// The line is done: held Writer text goes below it.
			e.region.WriteAbove(t)
		}
		mode := "\x1b[?2004l"
		if e.carry.turnOn {
			mode += "\x1b[?2027l"
		}
		io.WriteString(e.out, mode)
		e.region = nil
		e.mu.Unlock()
	}()
	sizes, _ := term.WatchSize(rctx, e.out)
	wake := e.wake
	// settled fires when no new size has come for settleWait: the
	// prompt is drawn again then, and not on each size (see live).
	var settled <-chan time.Time

	for {
		// Keys wait while the terminal is being resized (settled is
		// set): what they change could not be drawn well. With
		// LiveResize they wait until the cursor is parked.
		for len(queue) > 0 && (settled == nil || e.drawsLive()) {
			in := queue[0]
			queue = queue[1:]
			e.mu.Lock()
			e.edit.more = len(queue) > 0
			line, done, err := e.key(in)
			// The draw for this key may have found a new size.
			resizing := e.region.Resizing() && !e.region.Parked()
			if resizing {
				e.region.Probe()
			}
			e.mu.Unlock()
			if done {
				return line, err
			}
			if resizing {
				break
			}
		}
		if settled == nil {
			// A draw may have found the terminal at a new size
			// before this loop heard of it, or without it ever
			// hearing (a size that came and went).
			e.mu.Lock()
			if e.region.Resizing() {
				settled = time.After(settleWait)
				e.region.Probe()
			}
			e.mu.Unlock()
		}
		var unanswered <-chan time.Time
		if e.carry.live && e.carry.due > 0 {
			unanswered = time.After(time.Until(e.carry.asked.Add(answerWait)))
		}
		var timer <-chan time.Time
		if dec.Pending() {
			timer = time.After(escWait)
		}
		select {
		case <-wake:
		case c := <-chunks:
			lastInput = time.Now()
			if stalled && dec.InPaste() && onlyCtrlC(c.data) {
				// A read of nothing but Ctrl+C, after the paste stalled:
				// the way out of a paste whose end marker was lost.
				dec.EndPaste(emit)
				emit(keys.Input{Rune: 'c', Mods: keys.Mods{Ctrl: true}})
				c.data = nil
			}
			flushed = false
			if len(c.data) > 0 {
				dec.Feed(c.data, emit)
			}
			if c.err != nil {
				dec.Flush(emit)
				for len(queue) > 0 {
					in := queue[0]
					queue = queue[1:]
					e.mu.Lock()
					e.edit.more = len(queue) > 0
					line, done, err := e.key(in)
					e.mu.Unlock()
					if done {
						return line, err
					}
				}
				return e.endWith(ctx, c.err)
			}
		case ws, ok := <-sizes:
			if !ok {
				// WatchSize closes the channel when rctx ends.
				sizes = nil
				continue
			}
			if ws.Col == 0 {
				continue
			}
			e.mu.Lock()
			changed := e.region.Resize(int(ws.Col), int(ws.Row))
			if changed {
				e.region.Park()
				e.region.Probe()
				if e.region.Live && e.region.Parked() {
					e.render()
				}
			}
			e.mu.Unlock()
			if changed {
				settled = time.After(settleWait)
			}
		case <-settled:
			settled = nil
			e.mu.Lock()
			if e.region.Settle() {
				e.render()
			} else {
				settled = time.After(settleWait)
			}
			e.mu.Unlock()
		case <-unanswered:
			// Not a terminal to rely on: wait for the size to settle
			// from here on. Answers that come yet are replies, which no
			// key handles.
			e.mu.Lock()
			e.carry.live = false
			e.region.StopLive()
			e.mu.Unlock()
		case <-timer:
			dec.Flush(emit)
			// A paste carried over from the last ReadLine ends after a
			// quiet gap. A live one never ends early, as the rest would
			// run as keys: after a long gap, what came so far is shown,
			// and Ctrl+C alone ends it.
			quiet := time.Since(lastInput)
			switch {
			case stalePaste && dec.InPaste() && quiet >= pasteWait:
				dec.EndPaste(emit)
			case !flushed && dec.InPaste() && quiet >= livePasteWait:
				flushing = true
				dec.FlushPaste(emit)
				flushing = false
				stalled, flushed = true, true
			}
		case <-ctx.Done():
			// The reader may see rctx end first and keep its data as
			// leftover instead of sending it, so watch ctx here too.
			return e.endWith(ctx, ctx.Err())
		}
	}
}

// endWith ends ReadLine because reading failed: the input ended, ctx
// ended or the editor was closed.
func (e *Editor) endWith(ctx context.Context, err error) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.region.Done()
	switch {
	case e.closed || errors.Is(err, ttyin.ErrClosed):
		return "", ErrClosed
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(err, io.EOF):
		return "", io.EOF
	}
	return "", err
}

// queryModel asks the terminal whether it clusters graphemes (mode
// 2027) and waits for the DA1 answer every terminal gives. Called in raw
// mode, without e.mu. Input that is not an answer goes to emit. It
// returns the width model to use.
func (e *Editor) queryModel(ctx context.Context, dec *keys.Decoder, emit func(keys.Input)) ansi.Model {
	e.mu.Lock()
	ask := "\x1b[?2027$p\x1b[c"
	if e.opt.LiveResize {
		ask = "\x1b[18t\x1b[>c" + ask
	}
	io.WriteString(e.out, ask)
	e.mu.Unlock()
	deadline := time.Now().Add(queryWait)
	gotDA, apple := false, appleTerminal()
	buf := make([]byte, 256)
	for !gotDA {
		qctx, cancel := context.WithDeadline(ctx, deadline)
		n, err := e.reader.Read(qctx, buf)
		cancel()
		dec.Feed(buf[:n], func(in keys.Input) {
			switch r := string(in.Reply); {
			case in.Reply == nil:
				emit(in)
			case isSizeReply(in.Reply):
				e.carry.live = e.opt.LiveResize
			case strings.HasPrefix(r, "\x1b[>1;95;"):
				apple = true
			case strings.HasPrefix(r, "\x1b[?2027;") && strings.HasSuffix(r, "$y"):
				e.carry.state = int(r[len("\x1b[?2027;")] - '0')
			case strings.HasPrefix(r, "\x1b[?") && strings.HasSuffix(r, "c"):
				gotDA = true
			}
		})
		if err != nil {
			break
		}
	}
	// Done when DA1 came or queryWait passed. When ctx ended first (or
	// Close), the next ReadLine asks again; answers that come late are
	// replies, which no key handles. A 2027 answer is kept in carry: the
	// DA1 that ends the next query may be this one's, come late.
	e.carry.queried = gotDA || ctx.Err() == nil
	e.carry.live = e.carry.live && !apple
	switch e.carry.state {
	case 1, 3:
		return ansi.Clusters
	case 2:
		e.carry.turnOn = true
		return ansi.Clusters
	}
	return ansi.Runes
}

// appleTerminal reports whether the program runs in Apple's Terminal and not in a
// multiplexer there, by what Terminal sets. Through ssh that does not come along, but
// Terminal alone answers "CSI > c" with "CSI > 1 ; 95 ; 0 c".
//
// LiveResize waits there: with macOS 27.3 each of many draws in a drag left a copy of
// the prompt and a screen of blank rows in the scrollback. It is not known why.
func appleTerminal() bool {
	return os.Getenv("TERM_PROGRAM") == "Apple_Terminal" && os.Getenv("TMUX") == "" && os.Getenv("STY") == "" && os.Getenv("ZELLIJ") == ""
}

// newRegion returns a live region for a terminal of cols by rows cells.
func (e *Editor) newRegion(cols, rows int) *live.Region {
	r := live.New(e.out, cols, rows, e.model)
	r.Size = func() (int, int, bool) {
		ws, err := term.Size(e.out)
		return int(ws.Col), int(ws.Row), err == nil
	}
	r.Live = e.carry.live
	r.Asked = func() {
		e.carry.due++
		e.carry.asked = time.Now()
	}
	return r
}

// sizeReply reads a terminal's answer to "CSI 18 t":
// "CSI 8 ; rows ; columns t". A number that is no terminal's size is refused: the
// region tries each width up to the greatest it has heard of.
func sizeReply(reply []byte) (cols, rows int, ok bool) {
	s, ok := strings.CutPrefix(string(reply), "\x1b[8;")
	if !ok {
		return 0, 0, false
	}
	if s, ok = strings.CutSuffix(s, "t"); !ok {
		return 0, 0, false
	}
	h, w, _ := strings.Cut(s, ";")
	rows, err1 := strconv.Atoi(h)
	cols, err2 := strconv.Atoi(w)
	return cols, rows, err1 == nil && err2 == nil && cols > 0 && rows > 0 && cols <= math.MaxUint16 && rows <= math.MaxUint16
}

func isSizeReply(reply []byte) bool {
	_, _, ok := sizeReply(reply)
	return ok
}

// sizeAnswer hands the region the answer to its question, if it is the last
// one's: answers come in the order of the questions. Called with e.mu held.
func (e *Editor) sizeAnswer(cols, rows int) {
	if e.carry.due == 0 {
		return
	}
	e.carry.due--
	if e.carry.due > 0 || e.region == nil || !e.region.Live {
		return
	}
	e.region.Answer(cols, rows)
	if e.region.Resizing() && e.region.Parked() {
		e.render()
	}
}

// drawsLive reports whether a draw may come while the size changes.
func (e *Editor) drawsLive() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.region != nil && e.region.Live && e.region.Parked()
}

// render draws the prompt and text. Called with e.mu held. While the
// terminal is being resized it draws nothing: ReadLine calls it again
// when the size has settled. With LiveResize it draws then too, once the
// cursor is parked.
func (e *Editor) render() {
	if e.region == nil || e.region.Resizing() && !(e.region.Live && e.region.Parked()) {
		return
	}
	m := e.model
	cols := e.region.Cols()
	before, last := e.promptLines()
	if e.edit.search != nil {
		last = e.searchPrompt()
	}
	cont := e.opt.ContinuationPrompt
	if cont == "" {
		cont = strings.Repeat(" ", ansi.Width(last, m))
	}
	var rows []string
	var joined []bool // rows[i] and the next are one line, cut
	add := func(cut []string) {
		for i := range cut {
			joined = append(joined, i+1 < len(cut))
		}
		rows = append(rows, cut...)
	}
	for _, p := range before {
		add(ansi.Rows(p, cols, m))
	}
	text := e.buf.text
	li := strings.Count(text[:e.buf.pos], "\n")
	off := e.buf.pos - e.buf.lineStart(e.buf.pos)
	crow, ccol := 0, 0
	for i, l := range strings.Split(text, "\n") {
		pre := last
		if i > 0 {
			pre = cont
		}
		r := ansi.Rows(pre+l, cols, m)
		if i == li {
			c := ansi.Rows(pre+l[:off], cols, m)
			crow, ccol = len(rows)+len(c)-1, ansi.Width(c[len(c)-1], m)
			if ccol >= cols {
				crow, ccol = crow+1, 0
				if crow >= len(rows)+len(r) {
					r = append(r, "")
				}
			}
		}
		add(r)
	}
	e.region.Draw(rows, joined, crow, ccol)
	e.noteResize()
}

// noteResize wakes ReadLine if the region found the terminal at a new
// size. Called with e.mu held, after drawing.
func (e *Editor) noteResize() {
	if e.region != nil && e.region.Resizing() {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
}

// change records an undo step before an edit. typing groups typed text.
func (e *Editor) change(typing bool) {
	if typing && e.edit.typing {
		return
	}
	e.edit.typing = typing
	e.edit.undo = append(e.edit.undo, e.buf)
	if len(e.edit.undo) > maxUndo {
		e.edit.undo = e.edit.undo[1:]
	}
}

// redraw draws after a key, unless the next one is here already: typed
// ahead keys are drawn once. Called with e.mu held.
func (e *Editor) redraw() {
	if !e.edit.more {
		e.render()
	}
}

// insert puts s at the cursor, within MaxLine.
func (e *Editor) insert(s string, typing bool) {
	s = clean(s)
	if room := e.maxLine() - len(e.buf.text); len(s) > room {
		s = s[:max(room, 0)]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		e.bell()
	}
	if s == "" {
		return
	}
	e.change(typing)
	e.buf.replace(e.buf.pos, e.buf.pos, s)
}

// remove deletes text[a:c].
func (e *Editor) remove(a, c int) {
	if a >= c {
		return
	}
	e.change(false)
	e.buf.replace(a, c, "")
}

// kill deletes text[a:c] and keeps it for Ctrl+Y. Right after another
// kill it joins that one's text: at its start when c is the cursor (a
// kill backward), at its end otherwise.
func (e *Editor) kill(a, c int) {
	if a >= c {
		e.edit.killing = e.edit.killed // nothing to add: the run goes on
		return
	}
	switch text := e.buf.text[a:c]; {
	case !e.edit.killed:
		e.carry.kill = text
	case c == e.buf.pos:
		e.carry.kill = text + e.carry.kill
	default:
		e.carry.kill += text
	}
	e.edit.killing = true
	e.remove(a, c)
}

// accept ends the line. Called with e.mu held.
func (e *Editor) accept(suffix string) {
	e.buf.pos = len(e.buf.text)
	// Not when the size has settled, if it is changing: the line is
	// entered now.
	e.region.SettleNow()
	e.render()
	if suffix != "" {
		io.WriteString(e.out, suffix)
	}
	e.region.Done()
}

// key handles one input. Called with e.mu held. done reports that
// ReadLine returns line and err.
func (e *Editor) key(in keys.Input) (line string, done bool, err error) {
	b := &e.buf
	if in.Reply != nil {
		e.redraw() // for the keys before it, which did not draw
		return "", false, nil
	}
	tab := in.Key == keys.KeyTab && in.Mods == (keys.Mods{})
	e.edit.killing = false
	defer func() { e.edit.lastTab, e.edit.killed = tab, e.edit.killing }()
	if e.edit.search != nil && e.searchKey(in) {
		e.redraw()
		return "", false, nil
	}
	switch {
	case in.Pasted:
		e.insert(in.Paste, false)
		if in.Truncated {
			e.bell()
		}
	case in.Key != 0:
		if line, done, err := e.specialKey(in); done {
			return line, done, err
		}
	case in.Mods.Ctrl && !in.Mods.Alt:
		if line, done, err := e.ctrlKey(in.Rune); done {
			return line, done, err
		}
	case in.Mods.Alt:
		switch in.Rune {
		case 'b', 'B':
			b.pos = b.prevWordStart(b.pos)
		case 'f', 'F':
			b.pos = b.nextWordEnd(b.pos)
		case 'd', 'D':
			e.kill(b.pos, b.nextWordEnd(b.pos))
		}
	default:
		e.insert(string(in.Rune), true)
	}
	if in.Rune == 0 || in.Mods.Ctrl || in.Mods.Alt {
		e.edit.typing = false
	}
	e.redraw()
	return "", false, nil
}

func (e *Editor) specialKey(in keys.Input) (string, bool, error) {
	b := &e.buf
	word := in.Mods.Ctrl || in.Mods.Alt
	switch in.Key {
	case keys.KeyEnter, keys.KeyKPEnter:
		more := in.Mods.Alt || in.Mods.Shift
		if !more && e.opt.NeedMore != nil {
			// Not under e.mu, as in complete: NeedMore may use Writer
			// and SetPrompt. Only this goroutine changes the buffer.
			text := b.text
			e.mu.Unlock()
			more = e.opt.NeedMore(text)
			e.mu.Lock()
		}
		if more {
			e.insert("\n", false)
			return "", false, nil
		}
		e.accept("")
		return b.text, true, nil
	case keys.KeyBackspace:
		if in.Mods.Alt {
			e.kill(b.prevWordStart(b.pos), b.pos)
		} else {
			e.remove(b.prevCluster(b.pos), b.pos)
		}
	case keys.KeyDelete:
		e.remove(b.pos, b.nextCluster(b.pos))
	case keys.KeyLeft:
		if word {
			b.pos = b.prevWordStart(b.pos)
		} else if b.pos > 0 {
			b.pos = b.prevCluster(b.pos)
		}
	case keys.KeyRight:
		if word {
			b.pos = b.nextWordEnd(b.pos)
		} else {
			b.pos = b.nextCluster(b.pos)
		}
	case keys.KeyHome:
		b.pos = b.lineStart(b.pos)
	case keys.KeyEnd:
		b.pos = b.lineEnd(b.pos)
	case keys.KeyUp:
		e.upDown(-1)
	case keys.KeyDown:
		e.upDown(1)
	case keys.KeyTab:
		if e.opt.Complete == nil || in.Mods != (keys.Mods{}) {
			e.bell()
		} else {
			e.complete()
		}
	}
	return "", false, nil
}

func (e *Editor) ctrlKey(r rune) (string, bool, error) {
	b := &e.buf
	switch r {
	case 'a':
		b.pos = b.lineStart(b.pos)
	case 'e':
		b.pos = b.lineEnd(b.pos)
	case 'b':
		if b.pos > 0 {
			b.pos = b.prevCluster(b.pos)
		}
	case 'f':
		b.pos = b.nextCluster(b.pos)
	case 'd':
		if b.text == "" {
			e.render() // show it empty, if the keys before did not draw
			e.region.Done()
			return "", true, io.EOF
		}
		e.remove(b.pos, b.nextCluster(b.pos))
	case 'h':
		e.remove(b.prevCluster(b.pos), b.pos)
	case 'w':
		e.kill(b.prevSpaceWord(b.pos), b.pos)
	case 'k':
		e.kill(b.pos, b.lineEnd(b.pos))
	case 'u':
		e.kill(b.lineStart(b.pos), b.pos)
	case 'y':
		e.insert(e.carry.kill, false)
	case 't':
		e.transpose()
	case '/', '_', '-':
		if n := len(e.edit.undo); n > 0 {
			e.buf = e.edit.undo[n-1]
			e.edit.undo = e.edit.undo[:n-1]
		}
	case 'l':
		e.region.Done() // shows the cursor again if a resize hid it
		io.WriteString(e.out, "\x1b[H\x1b[2J")
		e.region = e.newRegion(e.region.Cols(), e.region.Height())
	case 'p':
		e.upDown(-1)
	case 'n':
		e.upDown(1)
	case 'r', 's':
		if e.opt.History != nil {
			e.startSearch(r == 'r')
		}
	case 'j':
		return e.specialKey(keys.Input{Key: keys.KeyEnter})
	case 'c':
		e.accept("^C")
		return "", true, ErrInterrupted
	case 'z':
		e.render() // what stays on the screen while stopped
		e.suspend()
	}
	return "", false, nil
}

// transpose swaps the two clusters before the cursor, or around it.
func (e *Editor) transpose() {
	b := &e.buf
	if b.pos == 0 || b.text == "" {
		return
	}
	end := b.pos
	if end == b.lineEnd(end) {
		end = b.pos
	} else {
		end = b.nextCluster(b.pos)
	}
	mid := b.prevCluster(end)
	start := b.prevCluster(mid)
	if start == mid || strings.Contains(b.text[start:end], "\n") {
		return
	}
	e.change(false)
	b.replace(start, end, b.text[mid:end]+b.text[start:mid])
}

// vertical moves the cursor to the line above or below in multiline
// text, keeping its column as near as it can.
func (e *Editor) vertical(dir int) {
	b := &e.buf
	ls := b.lineStart(b.pos)
	col := width.Runes(b.text[ls:b.pos])
	var target int
	if dir < 0 {
		if ls == 0 {
			return
		}
		target = b.lineStart(ls - 1)
	} else {
		le := b.lineEnd(b.pos)
		if le == len(b.text) {
			return
		}
		target = le + 1
	}
	end := b.lineEnd(target)
	p := target
	for p < end {
		n := b.nextCluster(p)
		if width.Runes(b.text[target:n]) > col {
			break
		}
		p = n
	}
	b.pos = p
}

// onlyCtrlC reports whether p decodes to Ctrl+C keys and nothing else,
// however the terminal encodes them (a control byte, CSI u with lock
// modifiers or a release event, modifyOtherKeys).
func onlyCtrlC(p []byte) bool {
	var d keys.Decoder
	ok, n := true, 0
	check := func(in keys.Input) {
		n++
		if in.Pasted || in.Reply != nil || in.Key != 0 || in.Rune != 'c' || !in.Mods.Ctrl || in.Mods.Alt || in.Mods.Shift {
			ok = false
		}
	}
	d.Feed(p, check)
	if d.InPaste() || bytes.Contains(p, []byte("\x1b[20")) {
		return false // a paste marker: not only Ctrl+C
	}
	d.Flush(check)
	return ok && n > 0
}
