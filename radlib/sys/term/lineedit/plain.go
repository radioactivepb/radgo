package lineedit

import (
	"bufio"
	"bytes"
	"context"
	"io"
)

type plainLine struct {
	s   string
	err error
}

// readPlain is ReadLine without editing: it writes the prompt and reads
// one line. A goroutine reads, one line per request, so that ctx and
// Close can end the wait; a line it reads after that is kept for the
// next ReadLine.
func (e *Editor) readPlain(ctx context.Context) (string, error) {
	e.mu.Lock()
	io.WriteString(e.out, e.prompt)
	if e.lines == nil {
		e.lines = make(chan plainLine)
		e.want = make(chan struct{})
		e.br = bufio.NewReader(e.in)
		go e.plainLoop()
	}
	asked := e.asked
	e.mu.Unlock()
	if !asked {
		select {
		case e.want <- struct{}{}:
			e.asked = true
		case <-ctx.Done():
			return "", e.ctxErr(ctx)
		}
	}
	select {
	case l := <-e.lines:
		e.asked = false
		return l.s, l.err
	case <-ctx.Done():
		return "", e.ctxErr(ctx)
	}
}

func (e *Editor) ctxErr(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	return ctx.Err()
}

func (e *Editor) plainLoop() {
	for range e.want {
		s, err := readLimited(e.br, e.maxLine())
		e.lines <- plainLine{s, err}
	}
}

// readLimited reads a line of at most max bytes, without its line
// break. A longer line is read to its end and dropped with ErrTooLarge.
func readLimited(r *bufio.Reader, max int) (string, error) {
	var line []byte
	tooLong := false
	for {
		frag, err := r.ReadSlice('\n')
		if !tooLong {
			line = append(line, frag...)
			if len(bytes.TrimRight(line, "\r\n")) > max {
				tooLong, line = true, nil
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			if err == nil || len(frag) > 0 {
				return "", ErrTooLarge
			}
			return "", err
		}
		if err != nil && len(line) == 0 {
			return "", err
		}
		return string(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))), nil
	}
}
