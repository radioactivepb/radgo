package progress

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

// maxPartial is the most Writer text kept while it waits for a line
// break; more is written as a line.
const maxPartial = 4096

// sampleGap is the shortest time between two rate samples.
const sampleGap = 100 * time.Millisecond

const (
	defaultInterval      = 100 * time.Millisecond
	defaultPlainInterval = 10 * time.Second
)

// Options configure a [Display]. A nil *Options means the zero value.
type Options struct {
	// Out is where the display draws; nil means os.Stderr. Live needs an
	// *os.File that is a terminal.
	Out io.Writer
	// Mode is how to draw; Auto chooses.
	Mode Mode
	// Interval is how often a live display redraws; 0 means 100 ms.
	Interval time.Duration
	// PlainInterval is the shortest time between two plain lines for one
	// bar; 0 means 10 s.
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

	mu      sync.Mutex
	bars    []*Bar
	region  *live.Region
	rows    int // terminal rows; 0 if unknown
	frame   int
	drawn   bool   // the region shows rows
	partial []byte // Writer output after its last line break
	closed  bool
	closing bool // Close runs
	stop    context.CancelFunc
	done    chan struct{}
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
	failed      string
	start       time.Time
	samples     []sample
	lastPlain   time.Time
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
		cols := 80
		if ws, err := term.Size(d.file); err == nil && ws.Col > 0 {
			cols, d.rows = int(ws.Col), int(ws.Row)
		}
		d.region = live.New(d.out, cols, ansi.Runes)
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
			d.rows = int(ws.Row)
			d.region.Resize(int(ws.Col))
			d.draw()
			d.mu.Unlock()
		case <-t.C:
			d.mu.Lock()
			d.frame++
			d.draw()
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

// Writer returns a writer whose lines appear above the bars. It is safe
// for concurrent use.
func (d *Display) Writer() io.Writer { return displayWriter{d} }

type displayWriter struct{ d *Display }

func (w displayWriter) Write(p []byte) (int, error) {
	d := w.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.region != nil && !d.closed {
		// Only whole lines go above the bars; the rest waits for its
		// line break, Close, or maxPartial bytes.
		n := len(p)
		var err error
		if i := bytes.LastIndexByte(p, '\n'); i >= 0 {
			line := append(d.partial, p[:i+1]...)
			d.partial = nil
			p = p[i+1:]
			err = d.region.WriteAbove(line)
		}
		d.partial = append(d.partial, p...)
		if len(d.partial) > maxPartial {
			cut := safeCut(d.partial)
			if werr := d.region.WriteAbove(d.partial[:cut]); werr != nil {
				// Drop what could not be written rather than let it grow;
				// keep the unfinished tail, at most ansi.MaxSequence.
				err = werr
			}
			d.partial = append(d.partial[:0], d.partial[cut:]...)
		}
		if len(d.partial) == 0 {
			d.partial = nil
		}
		return n, err
	}
	return d.out.Write(p)
}

// Close draws a last time and stops the display. Bars that are done
// stay as lines, and so do bars that are not. Later changes to bars are
// ignored.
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
		for _, b := range d.bars {
			d.plainLine(b) // bars not ended; ended ones printed already
		}
		d.bars = nil
		return nil
	}
	rows := d.lines(false)
	d.bars = nil
	var err error
	if d.drawn {
		err = d.region.Clear()
	}
	if d.partial != nil {
		rows = append([]string{string(d.partial)}, rows...)
		d.partial = nil
	}
	if len(rows) > 0 && err == nil {
		err = d.region.WriteAbove([]byte(strings.Join(rows, "\n")))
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
		// Clear first, so the region does not redraw the old rows below
		// the finished line.
		if d.drawn {
			d.region.Clear()
			d.drawn = false
		}
		d.region.WriteAbove([]byte(d.line(b, d.region.Cols())))
		d.draw()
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

// draw redraws the live bars. Called with d.mu held.
func (d *Display) draw() {
	if d.closed || d.region == nil {
		return
	}
	rows := d.lines(true)
	if len(rows) == 0 {
		if d.drawn {
			d.region.Clear() // not when empty: it would erase the line
			d.drawn = false
		}
		return
	}
	d.drawn = true
	last := rows[len(rows)-1]
	d.region.Draw(rows, len(rows)-1, ansi.Width(last, ansi.Runes))
}

// lines are the rows of the live bars, fitted to the terminal's width,
// and to its height if fit is set.
func (d *Display) lines(fit bool) []string {
	cols := d.region.Cols()
	bars := d.bars
	more := 0
	if room := d.rows - 1; fit && d.rows > 0 && len(bars) > room {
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

// safeCut is where to cut held text so that no rune or escape sequence
// is split: before an unfinished string sequence (OSC, DCS, APC, PM,
// SOS), CSI or rune at the end. A sequence longer than ansi.MaxSequence
// is not one, and is cut anyway.
func safeCut(p []byte) int {
	cut := len(p)
	// The last string sequence start; unfinished if no BEL or ST follows.
	for k := len(p) - 2; k >= 0 && len(p)-k <= ansi.MaxSequence; k-- {
		if p[k] == 0x1b && strings.IndexByte("]P_^X", p[k+1]) >= 0 {
			if bytes.IndexByte(p[k:], 0x07) < 0 && !bytes.Contains(p[k+2:], []byte("\x1b\\")) {
				cut = k
			}
			break
		}
	}
	// A CSI or other sequence at the end: ESC dropped by Strip alone
	// means it is unfinished.
	if k := bytes.LastIndexByte(p[:cut], 0x1b); k >= 0 && cut-k <= 64 {
		tail := string(p[k:cut])
		if ansi.Strip(tail) == tail[1:] && len(tail) > 1 && strings.IndexByte("]P_^X", tail[1]) < 0 || len(tail) == 1 {
			cut = k
		}
	}
	rs := cut
	for rs > 0 && cut-rs < utf8.UTFMax && !utf8.RuneStart(p[rs-1]) {
		rs--
	}
	if rs > 0 && !utf8.FullRune(p[rs-1:cut]) {
		cut = rs - 1
	}
	if cut == 0 {
		return len(p)
	}
	return cut
}
