package mailsubmit

import (
	"bufio"
	"context"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/net/mailmsg"
)

// SendMessage sends m to the addresses of its envelope (To, Cc and Bcc;
// see mailmsg.Message.Envelope), from its Sender or From, with SMTPUTF8
// when m.NeedsSMTPUTF8 reports it. The message is written straight into
// the data as m.WriteTo makes it, without a copy in memory.
//
// An m that WriteTo refuses (a mailmsg error such as
// mailmsg.ErrInvalidHeader) fails before anything is sent, and the
// Client stays usable. A part's Open or Read error comes during the
// data, so it closes the connection as any error reading the message
// does (see Send). Otherwise errors are those of Send; a server without
// SMTPUTF8 for a message that needs it gives ErrUTF8Unsupported.
//
// WriteTo runs in its own goroutine, which SendMessage waits for before
// it returns, unless ctx ends first: then a part's Open or Read that
// does not return keeps that goroutine until it does.
func (c *Client) SendMessage(ctx context.Context, m *mailmsg.Message) error {
	from, to, err := m.Envelope()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mailsubmit: %w", err)
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := m.WriteTo(pw)
		pw.CloseWithError(err)
	}()
	// When ctx ends, a read of the pipe returns at once, even while
	// WriteTo waits on a part's Open or Read.
	stop := context.AfterFunc(ctx, func() { pr.CloseWithError(ctx.Err()) })
	defer func() {
		stop()
		// Stop WriteTo if Send returned before reading everything, and
		// wait for it, so nothing outlives the call; but not past the
		// end of ctx, in case it is blocked in a part's Read.
		pr.CloseWithError(io.ErrClosedPipe)
		select {
		case <-done:
		case <-ctx.Done():
		}
	}()
	// WriteTo checks the whole header before it writes a byte: wait for
	// the first bytes, so a refused message fails before MAIL.
	br := bufio.NewReaderSize(pr, 4096)
	if _, err := br.Peek(1); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return fmt.Errorf("mailsubmit: %w", cerr)
		}
		return err
	}
	return c.Send(ctx, from, to, br, &SendOptions{UTF8: m.NeedsSMTPUTF8()})
}

// SendMail dials addr with opt, sends m with SendMessage and quits: the
// one-call path for a "Send feedback" button. ctx bounds all of it. The
// connection is closed whatever happens. Once the server has accepted the
// message SendMail returns nil, whatever QUIT does.
//
// Experimental: opt and m may change places, so that options come last.
func SendMail(ctx context.Context, addr string, opt *Options, m *mailmsg.Message) error {
	c, err := Dial(ctx, addr, opt)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SendMessage(ctx, m); err != nil {
		return err
	}
	// The message is sent: an error now would have the caller send it
	// again.
	_ = c.Quit(ctx)
	return nil
}
