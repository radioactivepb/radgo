package lineedit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/live"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/ttyin"
	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Errors from ReadLine. Ctrl+D on an empty line, or the end of input,
// gives io.EOF.
var (
	ErrInterrupted = errors.New("lineedit: interrupted") // Ctrl+C
	ErrTooLarge    = errors.New("lineedit: line too long")
	ErrClosed      = errors.New("lineedit: editor closed")
)

// DefaultMaxLine is the longest line, in bytes, when Options.MaxLine is 0
// or less.
const DefaultMaxLine = 1 << 20

// escWait is how long an ESC waits for the rest of a sequence.
const escWait = 50 * time.Millisecond

// settleWait is how long the terminal's size must stay the same before
// the prompt is drawn again after a resize. While the edge of a window is
// dragged a new size comes every few milliseconds. It is longer than
// the 250 ms that tmux may hold a new size back from the program, and
// than the 250 ms between two looks at the size on Windows.
const settleWait = 300 * time.Millisecond

// queryWait is the longest wait for the terminal's answer to the width
// model query.
const queryWait = 200 * time.Millisecond

// answerWait is the longest wait for the terminal's answer to a question for
// its size while it is resized (Options.LiveResize).
const answerWait = 200 * time.Millisecond

// pasteWait is how long a paste carried over from the last ReadLine may
// wait for more input before it is taken as ended.
const pasteWait = time.Second

// livePasteWait is how long a paste in progress may wait for more input
// before its text so far is shown. A variable for tests.
var livePasteWait = 10 * time.Second

// Options configure an [Editor]. A nil *Options means the zero value.
type Options struct {
	// In and Out are the terminal; nil means os.Stdin and os.Stdout.
	In, Out *os.File
	// Prompt is shown before the text. It may hold SGR colour codes and
	// line breaks; its last line is the editing line.
	Prompt string
	// ContinuationPrompt starts the later lines of multiline text; ""
	// means spaces as wide as the prompt's last line.
	ContinuationPrompt string
	// NeedMore, when set, is called on Enter: while it returns true,
	// Enter inserts a line break instead of ending the line (for REPL
	// statements that go on). It runs on ReadLine's goroutine and may
	// use Writer and SetPrompt.
	NeedMore func(text string) bool
	// History, when set, is the history for Up, Down, Ctrl+P, Ctrl+N,
	// Ctrl+R and Ctrl+S. Each line typed is added to it (in plain mode
	// too, but not lines read from a pipe or file). Entries longer than
	// MaxLine are not offered.
	History *History
	// Complete, when set, is called on Tab with the text and the cursor's
	// byte offset. It returns candidates that replace text[start:cursor].
	// One candidate is inserted; several insert their common prefix, and
	// a second Tab lists them above the prompt. It runs on ReadLine's
	// goroutine and may use Writer.
	Complete func(text string, cursor int) (start int, c []Completion)
	// MaxLine is the longest line in bytes; 0 or negative means
	// DefaultMaxLine. Typing or pasting past it is refused with a bell; in
	// plain mode a longer line is an ErrTooLarge.
	MaxLine int
	// LiveResize draws the prompt at every new size while the terminal's
	// window is dragged, and lets keys work then, where the editor else
	// waits until the size has not changed for 0.3 seconds. The cursor is
	// hidden in the meantime. It needs a terminal that answers a question
	// for its size ("CSI 18 t"), as most do; on others the editor waits as
	// without it, and also in Apple's Terminal, which would keep copies of
	// the prompt in its scrollback. Where the window grows very fast a copy
	// of the prompt's first rows may stay behind above it, in rare cases.
	//
	// Experimental: new in 1.4.
	LiveResize bool
	// Plain reads plain lines and never edits.
	Plain bool
}

// Editor reads lines from a terminal. Its methods are safe for
// concurrent use, but only one ReadLine runs at a time.
type Editor struct {
	in, out *os.File
	opt     Options
	plain   bool
	inTTY   bool // In is a terminal: lines are typed, not piped

	mu      sync.Mutex // guards what follows and all writes to out
	prompt  string
	reading bool
	raw     bool // the terminal is in raw mode (output needs CR LF)
	region  *live.Region
	partial live.Partial // Writer text after its last line break
	// wake tells ReadLine that a draw found the terminal at a new size
	// (region.Resizing), so that it draws again when the size settles.
	wake   chan struct{}
	buf    buffer
	model  ansi.Model
	closed bool
	reader *ttyin.Reader
	readMu sync.Mutex // one ReadLine at a time
	stop   context.CancelFunc

	edit  editState
	carry carry

	// plain mode
	lines chan plainLine
	want  chan struct{}
	br    *bufio.Reader
	asked bool // a line was asked for and not yet taken
}

// New returns an Editor. It does not touch the terminal until ReadLine.
// The editor is plain (no editing, no terminal modes) when Plain is set,
// In is not a terminal, TERM is "dumb", or the terminal cannot give raw
// input with escape sequences (a console without VT input).
func New(opt *Options) (*Editor, error) {
	e := &Editor{}
	if opt != nil {
		e.opt = *opt
	}
	e.in, e.out = e.opt.In, e.opt.Out
	if e.in == nil {
		e.in = os.Stdin
	}
	if e.out == nil {
		e.out = os.Stdout
	}
	if e.opt.MaxLine <= 0 {
		e.opt.MaxLine = DefaultMaxLine
	}
	e.prompt = e.opt.Prompt
	e.inTTY = term.IsTerminal(e.in)
	e.plain = e.opt.Plain || !e.inTTY || !term.IsTerminal(e.out) || os.Getenv("TERM") == "dumb"
	if !e.plain {
		r, err := ttyin.New(e.in)
		if err != nil {
			e.plain = true
		} else {
			e.reader = r
		}
	}
	return e, nil
}

// SetPrompt changes the prompt; a running ReadLine shows it at once.
func (e *Editor) SetPrompt(p string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prompt = p
	if e.reading {
		e.render()
	}
}

// Writer returns a writer whose output appears above the prompt while
// ReadLine runs, and goes straight to the terminal otherwise. While
// ReadLine runs it shows whole lines: text without a line break waits
// for one (or for ReadLine to end, or 4 KiB). It is safe for concurrent
// use; give it to loggers and background tasks.
func (e *Editor) Writer() io.Writer { return editorWriter{e} }

type editorWriter struct{ e *Editor }

func (w editorWriter) Write(p []byte) (int, error) {
	e := w.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.reading && e.region != nil {
		// WriteAbove ends each call with a line break: hold the text
		// after the last one until the rest of its line comes.
		err := e.partial.Write(e.region, p)
		e.noteResize()
		if err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if e.raw {
		// Raw mode, but no region yet (the width query): a newline
		// would not return the carriage.
		if _, err := e.out.Write(bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n"))); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return e.out.Write(p)
}

// Close ends a running ReadLine with ErrClosed; later calls return
// ErrClosed too. It is safe to call from any goroutine. It does not close
// In or Out.
func (e *Editor) Close() error {
	e.mu.Lock()
	e.closed = true
	stop := e.stop
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
	if e.reader != nil {
		e.reader.Close()
	}
	return nil
}

// ReadLine shows the prompt and returns the line the user enters,
// without the final line break. The terminal is in raw mode only while
// it runs. It returns io.EOF at the end of input or for Ctrl+D on an
// empty line, ErrInterrupted for Ctrl+C, ErrClosed after Close, and
// ctx.Err() when ctx ends; the terminal is restored in every case.
func (e *Editor) ReadLine(ctx context.Context) (string, error) {
	e.readMu.Lock()
	defer e.readMu.Unlock()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return "", ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.stop = cancel
	e.mu.Unlock()
	var line string
	var err error
	if e.plain {
		line, err = e.readPlain(ctx)
	} else {
		line, err = e.readEdit(ctx)
	}
	if err == nil && e.opt.History != nil && e.inTTY {
		// Not under e.mu: Add may wait for the file's lock. Piped input
		// is not history, as in shells; plain lines may hold controls.
		e.opt.History.Add(clean(line)) // an error only loses the file copy
	}
	return line, err
}

func (e *Editor) maxLine() int { return e.opt.MaxLine }

// bell rings the terminal's bell. Called with e.mu held.
func (e *Editor) bell() { io.WriteString(e.out, "\a") }

// promptLines splits the prompt into the lines before the editing line
// and the editing line's prompt.
func (e *Editor) promptLines() ([]string, string) {
	lines := strings.Split(e.prompt, "\n")
	return lines[:len(lines)-1], lines[len(lines)-1]
}
