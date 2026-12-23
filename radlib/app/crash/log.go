package crash

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// maxLogLine bounds one kept log record, in bytes; longer ones are cut.
const maxLogLine = 2048

// Handler returns a slog.Handler that keeps the newest Options.LogLines
// records at Options.LogLevel or above for this run's crash report,
// formatted as slog.TextHandler does, and passes every record to next as
// well (next may be nil). Records next does not accept are still kept
// when their level is high enough; records too long are cut to 2 KiB.
//
// Each kept record is written to disk at once (one write, no sync), so
// the log tail is there after any crash of the process, not only after a
// panic in Go. Errors writing the tail are ignored; Handle returns what
// next.Handle returns. After Close the handler only passes records on.
func (r *Recorder) Handler(next slog.Handler) slog.Handler {
	h := &handler{next: next, level: r.opt.LogLevel}
	if h.level == nil {
		h.level = slog.LevelInfo
	}
	if r.log != nil {
		h.ring = slog.NewTextHandler(r.log, &slog.HandlerOptions{Level: h.level})
	}
	return h
}

type handler struct {
	ring  slog.Handler // nil when LogLines < 0
	next  slog.Handler // may be nil
	level slog.Leveler
}

func (h *handler) keep(l slog.Level) bool { return h.ring != nil && l >= h.level.Level() }

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.keep(l) || (h.next != nil && h.next.Enabled(ctx, l))
}

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	if h.keep(rec.Level) {
		h.ring.Handle(ctx, rec) // a failed write must not stop logging
	}
	if h.next != nil && h.next.Enabled(ctx, rec.Level) {
		return h.next.Handle(ctx, rec)
	}
	return nil
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	c := *h
	if c.ring != nil {
		c.ring = c.ring.WithAttrs(as)
	}
	if c.next != nil {
		c.next = c.next.WithAttrs(as)
	}
	return &c
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	if c.ring != nil {
		c.ring = c.ring.WithGroup(name)
	}
	if c.next != nil {
		c.next = c.next.WithGroup(name)
	}
	return &c
}

// ring keeps the newest lines records in two files, base+".log0" and
// base+".log1", that take turns: when the one being written holds lines
// records, the other is emptied and written next. Each line starts with a
// sequence number, so the reader can order the two files whatever moment
// the process died at, and the two together always hold the newest lines
// records. slog.TextHandler writes one record per Write call.
type ring struct {
	base   string
	lines  int
	mu     sync.Mutex
	f      *os.File
	cur    int // which file f is
	n      int // records in f
	seq    uint64
	closed bool
}

func (g *ring) Write(p []byte) (int, error) {
	line := strings.ReplaceAll(strings.TrimRight(string(p), "\n"), "\n", " ")
	if len(line) > maxLogLine {
		line = truncUTF8(line, maxLogLine-3) + "..."
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return len(p), nil
	}
	if g.f == nil || g.n >= g.lines {
		if g.f != nil {
			g.f.Close()
			g.f = nil
			g.cur ^= 1
		}
		f, err := os.OpenFile(g.base+".log"+strconv.Itoa(g.cur), os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return 0, err
		}
		g.f, g.n = f, 0
	}
	g.seq++
	b := make([]byte, 0, len(line)+24)
	b = strconv.AppendUint(b, g.seq, 10)
	b = append(b, ' ')
	b = append(b, line...)
	b = append(b, '\n')
	g.n++
	if _, err := g.f.Write(b); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (g *ring) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	if g.f != nil {
		g.f.Close()
		g.f = nil
	}
}

// maxLogRead bounds what readLog reads of each log file, in bytes: the
// end of a larger file (one written with a larger LogLines, or not ours).
const maxLogRead = 4 << 20

// readLog returns the newest n records kept under base, oldest first. It
// reads at most maxLogRead bytes from the end of each file and keeps the
// last n records of each, so memory stays bounded whatever is on disk.
func readLog(base string, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	type rec struct {
		seq  uint64
		text string
	}
	var all []rec
	for _, ext := range []string{".log0", ".log1"} {
		b, err := readTail(base+ext, maxLogRead)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var recs []rec
		for len(b) > 0 {
			line := b
			if i := bytes.IndexByte(b, '\n'); i >= 0 {
				line, b = b[:i], b[i+1:]
			} else {
				b = nil
			}
			if len(line) > maxLogLine+24 {
				continue // not one of ours
			}
			num, text, ok := strings.Cut(string(line), " ")
			if !ok {
				continue
			}
			seq, err := strconv.ParseUint(num, 10, 64)
			if err != nil {
				continue
			}
			recs = append(recs, rec{seq, text})
		}
		if len(recs) > n {
			recs = recs[len(recs)-n:]
		}
		all = append(all, recs...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].seq < all[j].seq })
	if len(all) > n {
		all = all[len(all)-n:]
	}
	out := make([]string, len(all))
	for i, r := range all {
		out[i] = r.text
	}
	return out, nil
}

// readTail returns the last limit bytes of the file at path, or all of it if
// it is smaller. When it starts inside the file, the partial first line is
// dropped.
func readTail(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := max(0, fi.Size()-limit)
	b, err := io.ReadAll(io.NewSectionReader(f, off, limit))
	if err != nil {
		return nil, err
	}
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			b = nil
		}
	}
	return b, nil
}
