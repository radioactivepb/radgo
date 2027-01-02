package lineedit

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/flock"
)

// trimInPlace rewrites the history file in place: Windows will not
// replace a file this program holds open. A variable for tests.
var trimInPlace = runtime.GOOS == "windows"

// DefaultMaxHistory is the number of entries kept when
// HistoryOptions.Max is 0.
const DefaultMaxHistory = 1000

// DefaultMaxHistoryLine is the longest entry, in bytes, when
// HistoryOptions.MaxLine is 0.
const DefaultMaxHistoryLine = 64 << 10

// HistoryOptions configure a [History]. A nil *HistoryOptions means the
// zero value.
type HistoryOptions struct {
	// Max is the number of entries kept; 0 or negative means
	// DefaultMaxHistory.
	Max int
	// MaxLine is the longest entry in bytes; 0 or negative means
	// DefaultMaxHistoryLine. Longer lines are not added, and longer
	// entries in a file are skipped.
	MaxLine int
}

// History is the list of lines entered before, which Up, Down, Ctrl+R
// and Ctrl+S search. It may be kept in a file. It is safe for
// concurrent use.
//
// Experimental: new in 0.3.
type History struct {
	max, maxLine int

	mu      sync.Mutex
	entries []string
	path    string // "" for a history in memory
	added   int    // entries in the file, as far as this History knows
	closed  bool
}

// NewHistory returns an empty history kept in memory.
func NewHistory(opt *HistoryOptions) *History {
	h := &History{max: DefaultMaxHistory, maxLine: DefaultMaxHistoryLine}
	if opt != nil {
		if opt.Max > 0 {
			h.max = opt.Max
		}
		if opt.MaxLine > 0 {
			h.maxLine = opt.MaxLine
		}
	}
	return h
}

// OpenHistory loads the history file at path, which need not exist yet,
// and returns a History that appends each [History.Add] to it.
//
// The file holds one entry per line; a line break in an entry is
// written as backslash n and a backslash as two backslashes. It is
// created with permission 0600, as it may hold secrets typed at the
// prompt. OpenHistory keeps the last Max entries and skips entries
// longer than MaxLine. Several programs may share one file, as shells
// do: each Add is one append under a lock, and the file is cut back to
// Max entries (atomically) when it grows past twice that.
func OpenHistory(path string, opt *HistoryOptions) (*History, error) {
	h := NewHistory(opt)
	h.path = path
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lineedit: %w", err)
	}
	defer f.Close()
	if err := flock.Lock(f, flock.Shared); err != nil {
		return nil, fmt.Errorf("lineedit: %w", err)
	}
	entries, n, err := readHistory(f, h.max, h.maxLine)
	flock.Unlock(f)
	if err != nil {
		return nil, fmt.Errorf("lineedit: %w", err)
	}
	h.entries, h.added = entries, n
	return h, nil
}

// readHistory reads the last max entries of no more than maxLine bytes,
// and counts the lines in r.
func readHistory(r io.Reader, max, maxLine int) ([]string, int, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	ring := make([]string, 0, min(max, 1024))
	start, lines := 0, 0
	for {
		line, tooLong, err := readHistoryLine(br, maxLine)
		if err != nil && err != io.EOF {
			return nil, 0, err
		}
		if line != "" || tooLong {
			lines++
		}
		if line != "" && !tooLong {
			if len(ring) < max {
				ring = append(ring, line)
			} else {
				ring[start] = line
				start = (start + 1) % max
			}
		}
		if err == io.EOF {
			break
		}
	}
	return append(ring[start:], ring[:start]...), lines, nil
}

// readHistoryLine reads one line and decodes it. A line whose encoded
// form is longer than 2*maxLine+1 bytes, or whose entry is longer than
// maxLine, is read to its end and reported as tooLong.
func readHistoryLine(br *bufio.Reader, maxLine int) (string, bool, error) {
	var raw []byte
	tooLong := false
	for {
		frag, err := br.ReadSlice('\n')
		if !tooLong {
			raw = append(raw, frag...)
			if len(raw) > 2*maxLine+1 {
				tooLong, raw = true, nil
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			return "", true, err
		}
		raw = bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte("\n")), []byte("\r"))
		s := decodeHistory(string(raw))
		// A carriage return at the end of an entry is written as \r, so
		// that it isn't taken for a line end.
		if t, ok := bytes.CutSuffix(raw, []byte(`\r`)); ok && backslashes(t)%2 == 0 {
			s = decodeHistory(string(t)) + "\r"
		}
		if len(s) > maxLine {
			return "", true, err
		}
		return s, false, err
	}
}

func encodeHistory(s string) string {
	s = strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
	if t, ok := strings.CutSuffix(s, "\r"); ok {
		s = t + `\r`
	}
	return s
}

// backslashes counts the backslashes at the end of b.
func backslashes(b []byte) int {
	return len(b) - len(bytes.TrimRight(b, `\`))
}

func decodeHistory(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Add adds line as the newest entry and appends it to the file. It skips
// an empty line, a line longer than MaxLine and a repeat of the newest
// entry. An error from the file leaves the entry added in memory.
func (h *History) Add(line string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if line == "" || len(line) > h.maxLine {
		return nil
	}
	if n := len(h.entries); n > 0 && h.entries[n-1] == line {
		return nil
	}
	h.entries = append(h.entries, line)
	if over := len(h.entries) - h.max; over > 0 {
		h.entries = append(h.entries[:0:0], h.entries[over:]...)
	}
	if h.path == "" || h.closed {
		return nil
	}
	if err := h.appendFile(line); err != nil {
		return fmt.Errorf("lineedit: %w", err)
	}
	return nil
}

// appendFile appends one entry under an exclusive lock and trims the
// file when it has grown past twice Max. Called with h.mu held.
func (h *History) appendFile(line string) error {
	for range 10 {
		// Not O_APPEND: on Windows that rules out Truncate. Writes seek
		// to the end under the exclusive lock instead.
		f, err := os.OpenFile(h.path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		if err := flock.Lock(f, flock.Exclusive); err != nil {
			f.Close()
			return err
		}
		// Another program may have replaced the file while we waited
		// for the lock; then lock the new one.
		fi, err1 := f.Stat()
		pi, err2 := os.Stat(h.path)
		if err1 != nil || err2 != nil || !os.SameFile(fi, pi) {
			flock.Unlock(f)
			f.Close()
			continue
		}
		err = h.appendLocked(f, line)
		flock.Unlock(f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	}
	return errors.New("history file keeps changing")
}

func (h *History) appendLocked(f *os.File, line string) error {
	rec := encodeHistory(line) + "\n"
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		// Do not join a last line that has no line break.
		var last [1]byte
		if _, err := f.ReadAt(last[:], fi.Size()-1); err == nil && last[0] != '\n' {
			rec = "\n" + rec
		}
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if _, err := f.WriteString(rec); err != nil {
		return err
	}
	h.added++
	if h.added <= 2*h.max {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries, n, err := readHistory(f, h.max, h.maxLine)
	if err != nil {
		return err
	}
	h.added = n
	if n <= 2*h.max {
		return nil // other programs trimmed it
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(encodeHistory(e))
		b.WriteByte('\n')
	}
	if trimInPlace {
		// Windows will not replace a file this program holds open (and
		// locked), so rewrite it in place, still under the lock.
		// Write first, then cut the old tail: a crash in between loses
		// at most part of the file, never all of it.
		if _, err := f.WriteAt([]byte(b.String()), 0); err != nil {
			return err
		}
		if err := f.Truncate(int64(b.Len())); err != nil {
			return err
		}
	} else if err := atomicfile.WriteFile(h.path, []byte(b.String()), &atomicfile.Options{Perm: 0o600}); err != nil {
		return err
	}
	h.added = len(entries)
	return nil
}

// Entries returns a copy of the entries, oldest first.
func (h *History) Entries() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.entries...)
}

// Close stops writing to the file. Later Adds change only the history
// in memory. It never fails; the error is for io.Closer.
func (h *History) Close() error {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	return nil
}
