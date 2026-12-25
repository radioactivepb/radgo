package progress

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/live"
	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Mode chooses how a Display draws.
type Mode int

const (
	// Auto is Live when the output is a terminal that takes escape
	// sequences, and Plain otherwise.
	Auto Mode = iota
	// Live redraws the bars in place at the bottom of the terminal.
	Live
	// Plain prints a line for a bar now and then, and when it ends.
	Plain
)

// Unit is what a bar counts.
type Unit int

const (
	// Count is items: "12/40".
	Count Unit = iota
	// Bytes is bytes, shown in KiB, MiB and so on, with a rate.
	Bytes
)

// sampleGap is the shortest time between two rate samples.
const sampleGap = 100 * time.Millisecond

const (
	defaultInterval      = 100 * time.Millisecond
	defaultPlainInterval = 10 * time.Second
)

// settleWait is how long the terminal's size must stay the same before
// the bars are drawn again after a resize. While the edge of a window is
// dragged a new size comes every few milliseconds. It is longer than
// the 250 ms that tmux may hold a new size back from the program, and
// than the 250 ms between two looks at the size on Windows.
const settleWait = 300 * time.Millisecond

// patience is how long the bars stand still, and output for above them is
// held back, when the window has become too short for the rows they were
// drawn on, so that their top is above it (see live.Region.Draw), or while
// its size goes on changing (see live.Region.Unsure). A window that is only passing through a
// small size gets no copy of the top bars in its scrollback that way. A
// window that stays so small gets the bars again after this long, drawn
// in the rows it has.
const patience = 3 * time.Second

// maxHeld is the most output, in bytes, that is held back while the
// bars wait (see patience): above it the display writes, so that a
// program that logs a lot does not fill memory.
const maxHeld = 1 << 20

// Options configure a [Display]. A nil *Options means the zero value.
type Options struct {
	// Out is where the display draws; nil means os.Stderr. Live needs an
	// *os.File that is a terminal.
	Out io.Writer
	// Mode is how to draw; Auto chooses.
	Mode Mode
	// Interval is how often a live display redraws; 0 or negative means 100
	// ms.
	Interval time.Duration
	// PlainInterval is the shortest time between two plain lines for one
	// bar; 0 or negative means 10 s.
	PlainInterval time.Duration
	// ASCII draws bars and spinners with ASCII only. It is also chosen
	// for TERM=linux and for a locale that is not UTF-8.
	ASCII bool
	// HideCursor hides the cursor while a live display runs. It is off
	// by default: a program killed before Close would leave it hidden.
	HideCursor bool
}

// BarOptions configure one bar. A nil *BarOptions means the zero value.
type BarOptions struct {
	// Unit is what the bar counts.
	Unit Unit
	// Remove drops the bar's line when it is done, instead of leaving
	// it as a finished line.
	Remove bool
}

// Display shows progress bars. Its methods and its bars' methods are
// safe for concurrent use.
type Display struct {
	out           io.Writer
	file          *os.File
	live          bool
	ascii         bool
	hide          bool
	interval      time.Duration
	plainInterval time.Duration
	now           func() time.Time
	waiting       time.Time // since when draws are left out (patience), or zero

	mu      sync.Mutex
	bars    []*Bar
	region  *live.Region
	frame   int
	drawn   bool         // the region shows rows
	partial live.Partial // Writer output after its last line break
	// Finished bars and Writer lines held back while the bars wait, in
	// the order they came, and their size.
	held     []heldOutput
	heldSize int
	closed   bool
	closing  bool // Close runs
	stop     context.CancelFunc
	done     chan struct{}
}

// Bar is one line of a Display: a bar when its total is known, or a
// spinner with a count when it is not.
type Bar struct {
	d      *Display
	label  string
	unit   Unit
	remove bool

	// Guarded by d.mu.
	done, total int64
	text        string
	ended       bool
	endAt       time.Time
	failed      string
	start       time.Time
	samples     []sample
	lastPlain   time.Time
}

// heldOutput is a finished bar, formatted when it is written as the
// window may be wider again by then, or else Writer lines.
type heldOutput struct {
	bar  *Bar
	text []byte
}

// plainLines takes the lines Writer completes in plain output.
type plainLines struct{ w io.Writer }

func (p plainLines) WriteAbove(b []byte) error {
	_, err := p.w.Write(b)
	return err
}

// heldLines takes the lines Writer completes while output is held.
type heldLines struct{ d *Display }

func (h heldLines) WriteAbove(p []byte) error {
	d := h.d
	if n := len(d.held); n == 0 || d.held[n-1].bar != nil {
		d.held = append(d.held, heldOutput{})
	}
	last := &d.held[len(d.held)-1]
	n := len(last.text)
	last.text = append(last.text, p...)
	if len(p) > 0 && p[len(p)-1] != '\n' {
		last.text = append(last.text, '\n') // a long line, cut
	}
	d.heldSize += len(last.text) - n
	return nil
}

type sample struct {
	t time.Time
	n int64
}

// New starts a display. It starts one goroutine, which Close stops.
func New(opt *Options) *Display {
	var o Options
	if opt != nil {
		o = *opt
	}
	d := &Display{
		out:           o.Out,
		ascii:         o.ASCII || asciiOnly(),
		hide:          o.HideCursor,
		interval:      o.Interval,
		plainInterval: o.PlainInterval,
		now:           time.Now,
		done:          make(chan struct{}),
	}
	if d.out == nil {
		d.out = os.Stderr
	}
	if d.interval <= 0 {
		d.interval = defaultInterval
	}
	if d.plainInterval <= 0 {
		d.plainInterval = defaultPlainInterval
	}
	d.file, _ = d.out.(*os.File)
	switch o.Mode {
	case Live:
		d.live = d.file != nil && term.IsTerminal(d.file) && term.EnableVT(d.file) == nil
	case Auto:
		d.live = d.file != nil && term.IsTerminal(d.file) && os.Getenv("TERM") != "dumb" && term.EnableVT(d.file) == nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.stop = cancel
	if d.live {
		cols, rows := 80, 0
		if ws, err := term.Size(d.file); err == nil && ws.Col > 0 {
			cols, rows = int(ws.Col), int(ws.Row)
		}
		d.region = live.New(d.out, cols, rows, ansi.Runes)
		d.region.Hidden = d.hide
		d.region.Size = func() (int, int, bool) {
			ws, err := term.Size(d.file)
			return int(ws.Col), int(ws.Row), err == nil
		}
		if d.hide {
			io.WriteString(d.out, "\x1b[?25l")
		}
		sizes, _ := term.WatchSize(ctx, d.file)
		go d.loop(ctx, sizes)
	} else {
		close(d.done)
	}
	return d
}

// asciiOnly reports a terminal or locale that may lack the block and
// braille characters.
func asciiOnly() bool {
	if os.Getenv("TERM") == "linux" {
		return true
	}
	for _, v := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if s := os.Getenv(v); s != "" {
			s = strings.ToLower(s)
			return !strings.Contains(s, "utf-8") && !strings.Contains(s, "utf8")
		}
	}
	return false // no locale set: Windows, or a default UTF-8 system
}

func (d *Display) loop(ctx context.Context, sizes <-chan term.Winsize) {
	defer close(d.done)
	t := time.NewTicker(d.interval)
	defer t.Stop()
	// settled fires when no new size has come for settleWait. Until
	// then the bars are not drawn again (see live).
	var settled <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ws, ok := <-sizes:
			if !ok {
				sizes = nil
				continue
			}
			if ws.Col == 0 {
				continue
			}
			d.mu.Lock()
			if d.region.Resize(int(ws.Col), int(ws.Row)) {
				d.region.Park()
			}
			// Another look at the size may have found it before.
			changed := d.region.Resizing()
			d.mu.Unlock()
			if changed {
				settled = time.After(settleWait)
			}
		case <-settled:
			settled = nil
			d.mu.Lock()
			if d.region.Settle() {
				d.draw()
			} else {
				settled = time.After(settleWait)
			}
			d.mu.Unlock()
		case <-t.C:
			d.mu.Lock()
			d.frame++
			// This draw can wait for a size that has not been heard of
			// yet: the bars could be somewhere else by the time it
			// gets to the terminal (#523).
			if d.region.Check() {
				d.region.Park()
				settled = time.After(settleWait)
			}
			// Held output does not wait for a resize past its time.
			if !d.region.Resizing() || len(d.held) > 0 && d.now().Sub(d.waiting) >= patience {
				d.draw()
			}
			// A draw, this one or another, may have found the
			// terminal at a new size before this loop heard of it.
			if settled == nil && d.region.Resizing() {
				settled = time.After(settleWait)
			}
			d.mu.Unlock()
		}
	}
}

// Bar adds a bar. A total below 0 means unknown: the bar is a spinner
// with a count.
func (d *Display) Bar(label string, total int64, opt *BarOptions) *Bar {
	b := &Bar{d: d, label: oneLine(label), total: total}
	if opt != nil {
		b.unit, b.remove = opt.Unit, opt.Remove
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	b.start = d.now()
	if d.closed {
		b.ended = true
		return b
	}
	d.bars = append(d.bars, b)
	return b
}

// Spinner adds a bar with an unknown total.
func (d *Display) Spinner(label string) *Bar { return d.Bar(label, -1, nil) }

// Writer returns a writer whose lines appear above the bars, and in
// plain output between the bars' lines. It writes whole lines: text
// without a line break waits for one (or for Close, or 4 KiB). After
// Close it writes straight to Out. It is safe for concurrent use. While the window's size changes, and in a window too
// short for the bars, the lines may show a few seconds late (see the
// package comment).
func (d *Display) Writer() io.Writer { return displayWriter{d} }

type displayWriter struct{ d *Display }

func (w displayWriter) Write(p []byte) (int, error) {
	d := w.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.region != nil && !d.closed {
		// Only whole lines go above the bars; the rest waits for its
		// line break, Close, or live.MaxPartial bytes.
		n := len(p)
		if len(d.held) == 0 && !d.holding() {
			err := d.partial.Write(d.region, p)
			return n, err
		}
		// Behind what is held already; draw writes it all once it may.
		d.partial.Write(heldLines{d}, p)
		d.draw()
		return n, nil
	}
	if !d.closed {
		if err := d.partial.Write(plainLines{d.out}, p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return d.out.Write(p)
}

// Close draws a last time and stops the display. Bars that are done
// stay as lines, and so do bars that are not. Output held back for a
// window too short for the bars is written first. Later changes to bars
// are ignored.
func (d *Display) Close() error {
	d.mu.Lock()
	if d.closed || d.closing {
		d.mu.Unlock()
		return nil
	}
	// Until the end of Close, Writer output and bar changes still go
	// through the live region, so nothing lands on the bar rows.
	d.closing = true
	d.mu.Unlock()
	d.stop()
	<-d.done
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	if !d.live {
		if t := d.partial.Take(); t != nil {
			if len(d.bars) > 0 {
				t = append(t, '\n') // the bars' lines follow
			}
			d.out.Write(t)
		}
		for _, b := range d.bars {
			d.plainLine(b) // bars not ended; ended ones printed already
		}
		d.bars = nil
		return nil
	}
	rows := d.lines(false)
	d.bars = nil
	d.region.SettleNow() // the draws below do not wait for a resize to end
	var err error
	if d.drawn {
		err = d.region.Clear()
	}
	out := d.takeHeld()
	if t := d.partial.Take(); t != nil {
		rows = append([]string{string(t)}, rows...)
	}
	out = append(out, strings.Join(rows, "\n")...)
	if len(out) > 0 && err == nil {
		err = d.region.WriteAbove(out)
	}
	if d.hide {
		io.WriteString(d.out, "\x1b[?25h")
	}
	return err
}

// Add adds n to the bar's count.
func (b *Bar) Add(n int64) {
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.ended {
		return
	}
	b.done += n
	d.changed(b)
}

// Set sets the count and the total. A total below 0 means unknown. Its
// shape fits download and file copy progress callbacks.
func (b *Bar) Set(done, total int64) {
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.ended {
		return
	}
	b.done, b.total = done, total
	d.changed(b)
}

// SetText sets text shown after the counts. It may hold SGR colour
// codes; other controls are dropped.
func (b *Bar) SetText(s string) {
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.ended {
		return
	}
	b.text = oneLineSGR(s)
}

// Done ends the bar. It stays as a finished line unless
// BarOptions.Remove is set.
func (b *Bar) Done() { b.end("") }

// Fail ends the bar with a message, shown in place of the counts.
func (b *Bar) Fail(msg string) {
	if msg == "" {
		msg = "failed"
	}
	b.end(oneLine(msg))
}

func (b *Bar) end(failed string) {
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if b.ended {
		return
	}
	b.ended, b.failed = true, failed
	b.endAt = d.now()
	if d.closed {
		return
	}
	// A finished bar leaves the live area for a line above it.
	for i, x := range d.bars {
		if x == b {
			d.bars = append(d.bars[:i:i], d.bars[i+1:]...)
			break
		}
	}
	if b.remove && failed == "" {
		if d.live {
			d.draw()
		}
		return
	}
	if d.live {
		d.held = append(d.held, heldOutput{bar: b})
		d.heldSize += len(b.label) + len(b.failed)
		d.draw() // writes it, now or when the bars need not wait
	} else {
		d.plainLine(b)
	}
}

// Reader returns a reader that adds the bytes read from r to the bar.
func (b *Bar) Reader(r io.Reader) io.Reader { return &barReader{r, b} }

type barReader struct {
	r io.Reader
	b *Bar
}

func (r *barReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.b.Add(int64(n))
	}
	return n, err
}

// changed records a sample and prints a plain line when one is due.
// Called with d.mu held.
func (d *Display) changed(b *Bar) {
	now := d.now()
	// One sample per sampleGap at most: a fast transfer updates the last
	// one, so the samples still span rateWindow.
	if n := len(b.samples); n >= 2 && now.Sub(b.samples[n-2].t) < sampleGap {
		b.samples[n-1] = sample{now, b.done}
	} else {
		b.samples = append(b.samples, sample{now, b.done})
	}
	cut := 0
	for cut < len(b.samples)-2 && now.Sub(b.samples[cut].t) > rateWindow {
		cut++
	}
	b.samples = b.samples[cut:]
	if !d.live && !d.closed && now.Sub(b.lastPlain) >= d.plainInterval {
		d.plainLine(b)
	}
}

// plainLine prints the bar as one plain line. Called with d.mu held.
func (d *Display) plainLine(b *Bar) {
	b.lastPlain = d.now()
	io.WriteString(d.out, ansi.Strip(d.line(b, 0))+"\n")
}

// holding reports whether output is to be held back: the size of the
// window is changing, or the top of the rows drawn is above the window, or
// was and the size has not settled since, and the time the bars wait for
// that is not up. Called with d.mu held.
func (d *Display) holding() bool {
	if !d.drawn || d.heldSize > maxHeld {
		return false
	}
	// During a resize the region cannot always tell (tmux), so a wait
	// that has begun goes on until the size settles.
	if d.region.Check() {
		d.region.Park()
	}
	if !(!d.waiting.IsZero() && d.region.Resizing()) && !d.region.Unsure() && !d.region.OutOfReach() {
		return false
	}
	if d.waiting.IsZero() {
		d.waiting = d.now()
	}
	return d.now().Sub(d.waiting) < patience
}

// takeHeld returns the held output as lines and forgets it. Called with
// d.mu held.
func (d *Display) takeHeld() []byte {
	var out []byte
	for _, h := range d.held {
		if h.bar != nil {
			out = append(out, d.line(h.bar, d.region.Cols())+"\n"...)
		}
		out = append(out, h.text...)
	}
	d.held, d.heldSize = nil, 0
	return out
}

// draw writes the held output, unless it has to wait, and redraws the
// live bars. Called with d.mu held.
func (d *Display) draw() {
	if d.closed || d.region == nil {
		return
	}
	holding := d.holding()
	if !holding && len(d.held) > 0 {
		// Clear first, so the region does not redraw the old rows below
		// the finished lines.
		if d.drawn {
			d.region.Clear()
			d.drawn = false
		}
		d.region.WriteAbove(d.takeHeld())
	}
	rows := d.lines(true)
	if holding && (len(rows) == 0 || d.region.Resizing()) {
		return // not even cleared: that would leave the copy
	}
	if len(rows) == 0 {
		if d.drawn {
			d.region.Clear() // not when empty: it would erase the line
			d.drawn = false
			d.waiting = time.Time{}
		}
		return
	}
	d.drawn = true
	last := rows[len(rows)-1]
	now := d.now()
	d.region.Patient = d.waiting.IsZero() || now.Sub(d.waiting) < patience
	d.region.Draw(rows, nil, len(rows)-1, ansi.Width(last, ansi.Runes))
	switch {
	case !d.region.Waiting():
		d.waiting = time.Time{}
	case d.waiting.IsZero():
		d.waiting = now
	}
}

// lines are the rows of the live bars, fitted to the terminal's width,
// and to its height if fit is set.
func (d *Display) lines(fit bool) []string {
	cols := d.region.Cols()
	bars := d.bars
	more := 0
	if room := d.region.Height() - 1; fit && room >= 0 && len(bars) > room {
		keep := max(room-1, 0)
		more, bars = len(bars)-keep, bars[:keep]
	}
	rows := make([]string, 0, len(bars)+1)
	for _, b := range bars {
		rows = append(rows, d.line(b, cols))
	}
	if more > 0 {
		rows = append(rows, fmt.Sprintf("%s and %d more", d.tail(), more))
	}
	return rows
}

// oneLine drops escape sequences and controls.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			if r == '\t' || r == '\n' {
				return ' '
			}
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// sgr matches one SGR sequence.
var sgr = regexp.MustCompile(`\x1b\[[0-9;:]{0,64}m`)

// oneLineSGR drops controls and escape sequences other than SGR, and
// resets the style at the end if it set one.
func oneLineSGR(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range sgr.FindAllStringIndex(s, -1) {
		b.WriteString(oneLine(s[last:m[0]]))
		b.WriteString(s[m[0]:m[1]])
		last = m[1]
	}
	b.WriteString(oneLine(s[last:]))
	if last > 0 && !strings.HasSuffix(b.String(), "\x1b[m") && !strings.HasSuffix(b.String(), "\x1b[0m") {
		b.WriteString("\x1b[m")
	}
	return b.String()
}
