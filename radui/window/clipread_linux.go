//go:build linux

package window

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// Reading the clipboard without stopping the app (RequestClipboard,
// #284). On Wayland the pipe is read by a goroutine. On X11 the answer
// comes as events and properties, which only the goroutine that owns the
// connection can take, so a read has a connection of its own.

func (b *wlBackend) startClipboardRead(q ClipboardRequest) (string, []byte, error, clipJob) {
	c := &b.clip
	var offered []string
	var receive func(mime string, fd int) error
	if q.Primary {
		if c.psrc != nil || c.pdev == nil { // our own
			if slices.Contains(q.Types, MimeText) && (c.psrc != nil || c.ptext != "") {
				return MimeText, []byte(c.ptext), nil, nil
			}
			return "", nil, ErrNoClipboardData, nil
		}
		if c.poffer != nil {
			offered, receive = c.poffer.Mimes, c.poffer.Receive
		}
	} else {
		if c.src != nil || c.dev == nil { // our own
			for _, m := range q.Types {
				if d, ok := b.clipboardData(m); ok {
					return m, d, nil, nil
				}
			}
			return "", nil, ErrNoClipboardData, nil
		}
		if c.offer != nil {
			offered, receive = c.offer.Mimes, c.offer.Receive
		}
	}
	typ, mime := "", ""
	for _, m := range q.Types {
		if m == MimeText {
			mime = pickMime(offered, textMimes)
		} else if !q.Primary && slices.Contains(offered, m) {
			mime = m
		}
		if mime != "" {
			typ = m
			break
		}
	}
	if mime == "" {
		return "", nil, ErrNoClipboardData, nil
	}
	// The request goes out here, while the offer is there: a new
	// selection destroys the offer, but not a transfer that has begun.
	f, err := receivePipe(func(fd int) error { return receive(mime, fd) })
	if err != nil {
		return "", nil, err, nil
	}
	return "", nil, nil, func(ctx context.Context) (string, []byte, error) {
		data, err := readStalling(ctx, f, maxReceive, q.Stall)
		if err == nil && typ == MimeText {
			data = []byte(textFrom(mime, data))
		}
		return typ, data, err
	}
}

// receivePipe makes a pipe, has send hand the compositor its write end,
// and returns the read end, for readStalling.
func receivePipe(send func(fd int) error) (*os.File, error) {
	var p [2]int
	if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
		return nil, err
	}
	err := send(p[1])
	syscall.Close(p[1])
	if err != nil {
		syscall.Close(p[0])
		return nil, err
	}
	syscall.SetNonblock(p[0], true)
	return os.NewFile(uintptr(p[0]), "clipboard"), nil
}

// readStalling reads f to the end and closes it. It fails when nothing
// comes for stall (negative: no limit), when more than limit bytes come,
// and when ctx ends.
func readStalling(ctx context.Context, f *os.File, limit int, stall time.Duration) ([]byte, error) {
	defer f.Close()
	defer context.AfterFunc(ctx, func() { f.Close() })()
	var data []byte
	for {
		if stall >= 0 {
			f.SetReadDeadline(time.Now().Add(stall))
		}
		data = slices.Grow(data, serveChunk)
		n, err := f.Read(data[len(data):cap(data)])
		data = data[:len(data)+n]
		switch {
		case len(data) > limit:
			return nil, ErrClipboardTooLarge
		case n > 0:
			// An error comes again at the next Read.
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, os.ErrDeadlineExceeded):
			return nil, ErrClipboardStalled
		case errors.Is(err, io.EOF):
			return data, nil
		case err != nil:
			return nil, err
		}
	}
}

func (b *x11Backend) startClipboardRead(q ClipboardRequest) (string, []byte, error, clipJob) {
	text := slices.Contains(q.Types, MimeText)
	if d := b.ownRich(); d != nil && !q.Primary {
		for _, m := range q.Types {
			if v, ok := d[m]; ok {
				return m, slices.Clone(v), nil, nil
			}
		}
		return "", nil, ErrNoClipboardData, nil
	}
	s, own := b.clip.kept(b.selections(), q.Primary)
	if !own && b.sel != nil {
		s, own = b.sel.Owned(q.Primary)
	}
	if own || b.sel == nil {
		if own && text {
			return MimeText, []byte(s), nil, nil
		}
		return "", nil, ErrNoClipboardData, nil
	}
	if q.Primary && !text {
		return "", nil, ErrNoClipboardData, nil
	}
	return "", nil, nil, func(ctx context.Context) (string, []byte, error) {
		return x11ReadClipboard(ctx, q)
	}
}

// x11ReadClipboard reads another client's selection over a connection of
// its own.
func x11ReadClipboard(ctx context.Context, q ClipboardRequest) (typ string, data []byte, err error) {
	c, err := x11.Dial()
	if err != nil {
		return "", nil, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, c.Abort)()
	sel, err := x11.NewSelections(c)
	if err != nil {
		return "", nil, err
	}
	const forever = math.MaxInt64 / 4
	sel.Timeout, sel.Limit = q.Stall, forever
	if q.Stall < 0 {
		sel.Timeout = forever
	}
	// Some owners (xclip) answer any target with the text they have, so
	// other types are read only if they are offered.
	var offered []uint32
	if !q.Primary && slices.ContainsFunc(q.Types, func(m string) bool { return m != MimeText }) {
		offered, err = sel.Targets(false)
		switch {
		case errors.Is(err, x11.ErrTimeout):
			return "", nil, ErrClipboardStalled
		case err != nil && !errors.Is(err, x11.ErrNoSelection):
			return "", nil, err
		}
	}
	for _, m := range q.Types {
		if m == MimeText {
			var s string
			s, err = sel.Get(q.Primary)
			data = []byte(s)
		} else if q.Primary {
			continue
		} else {
			var a uint32
			if a, err = c.InternAtom(m, true); err == nil && !slices.Contains(offered, a) {
				continue // a is 0 if no client ever named the type
			}
			if err == nil {
				data, err = sel.Read(false, a)
			}
		}
		switch {
		case err == nil:
			return m, data, nil
		case errors.Is(err, x11.ErrNoSelection):
			continue
		case errors.Is(err, x11.ErrTimeout):
			err = ErrClipboardStalled
		case errors.Is(err, x11.ErrSelectionTooLarge):
			err = ErrClipboardTooLarge
		}
		return "", nil, err
	}
	return "", nil, ErrNoClipboardData
}

var (
	_ clipRequester = (*wlBackend)(nil)
	_ clipRequester = (*x11Backend)(nil)
)
