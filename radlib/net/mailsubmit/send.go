package mailsubmit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/idna"
)

// SendOptions are the optional settings of Send. Nil means none.
type SendOptions struct {
	// UTF8 asks for SMTPUTF8 (RFC 6531), which a message with a
	// non-ASCII local part in an address needs. With it, addresses keep
	// their non-ASCII domains. A server without SMTPUTF8 fails Send with
	// ErrUTF8Unsupported before anything is sent.
	UTF8 bool
	// Body8BitMIME sends BODY=8BITMIME (RFC 6152), for a raw message
	// with 8-bit text in its bodies. A server without 8BITMIME fails Send
	// with an error matching errors.ErrUnsupported. Messages from
	// net/mailmsg are 7-bit and do not need it.
	Body8BitMIME bool
	// Size is the message's size in bytes, sent as SIZE= (RFC 1870) when
	// the server has SIZE, so a server can refuse a message too large
	// before it is sent. A Size over the server's limit fails Send with
	// ErrTooLarge before anything is sent. Zero means not sent.
	Size int64
}

// pipelineBatch is the most commands written before their replies are
// read, so neither side blocks writing while the other is not reading.
const pipelineBatch = 64

// Send sends one message, read from msg, from the reverse path from to
// the recipients to, as one SMTP transaction. Addresses are given
// without angle brackets; from may be "" (the null reverse path, for
// bounces). A non-ASCII domain is checked with IDNA and converted to its
// ASCII form, or with opt.UTF8 to its canonical Unicode form; an ASCII
// domain (including "xn--" labels) is sent as given.
//
// Send is all or nothing: if the server refuses the sender, the
// transaction ends with a *[ReplyError]; if it refuses any recipient,
// the transaction is reset and Send returns a *[RecipientError] that
// lists each refused recipient with its reply. Nothing is sent in either
// case. With PIPELINING, MAIL and the RCPT commands go together and DATA
// follows once all are accepted.
//
// The message's line ends are made CRLF (a bare LF or CR becomes CRLF,
// so no line can end the data early) and lines starting with "." are
// doubled (dot-stuffing). A line over 998 bytes fails with
// ErrLineTooLong, and an error reading msg is returned wrapped; both
// close the connection in the middle of the data, so the server
// delivers nothing, and the Client is unusable afterwards. A message the
// server refuses after the data is a *ReplyError for "DATA".
//
// Addresses with a control character, space, '<' or '>', and a
// non-ASCII local part without opt.UTF8, fail with ErrInvalidArg before
// anything is sent.
//
// msg is read on the calling goroutine. ctx and Close stop a Send that
// waits on the network, but not one blocked in msg's Read: give a reader
// that returns when ctx ends.
//
// Experimental: it may also return the server's answer, which only OnReply
// sees now.
func (c *Client) Send(ctx context.Context, from string, to []string, msg io.Reader, opt *SendOptions) error {
	var o SendOptions
	if opt != nil {
		o = *opt
	}
	if len(to) == 0 {
		return fmt.Errorf("%w: no recipients", ErrInvalidArg)
	}
	if o.Size < 0 {
		return fmt.Errorf("%w: negative size", ErrInvalidArg)
	}
	from, err := envelopeAddr(from, o.UTF8, true)
	if err != nil {
		return err
	}
	rcpts := make([]string, len(to))
	for i, a := range to {
		if rcpts[i], err = envelopeAddr(a, o.UTF8, false); err != nil {
			return err
		}
	}
	end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	err = c.send1(ctx, from, to, rcpts, msg, &o)
	end(&err)
	return err
}

// envelopeAddr checks an address for MAIL or RCPT and converts its
// domain to ASCII unless utf8 is set.
func envelopeAddr(a string, utf8ok, allowEmpty bool) (string, error) {
	if a == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: empty address", ErrInvalidArg)
	}
	if !validArg(a) || !utf8.ValidString(a) || len(a) > 1000 {
		return "", fmt.Errorf("%w: address %q", ErrInvalidArg, a)
	}
	local, domain := a, ""
	if at := strings.LastIndexByte(a, '@'); at >= 0 {
		local, domain = a[:at], a[at+1:]
	}
	for _, r := range a {
		// Unicode controls (such as U+0085, a line break to some
		// servers), format characters (bidi overrides) and spaces.
		if r >= utf8.RuneSelf && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Z)) {
			return "", fmt.Errorf("%w: address %q has %U", ErrInvalidArg, a, r)
		}
	}
	if utf8ok {
		// Keep the domain's Unicode form, in its canonical form (UTS #46
		// maps fullwidth letters and dots and drops ignored characters),
		// so the server gets the domain that was checked.
		if !isASCII(domain) {
			d, err := idna.Lookup.ToASCII(domain)
			if err == nil {
				d, err = idna.Lookup.ToUnicode(d)
			}
			if err != nil {
				return "", fmt.Errorf("%w: address %q: %v", ErrInvalidArg, a, err)
			}
			return local + "@" + d, nil
		}
		return a, nil
	}
	if !isASCII(local) {
		return "", fmt.Errorf("%w: address %q has a non-ASCII local part and needs SendOptions.UTF8", ErrInvalidArg, a)
	}
	if !isASCII(domain) {
		d, err := idna.Lookup.ToASCII(domain)
		if err != nil {
			return "", fmt.Errorf("%w: address %q: %v", ErrInvalidArg, a, err)
		}
		return local + "@" + d, nil
	}
	return a, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// send1 runs one transaction. Called with c.mu held.
func (c *Client) send1(ctx context.Context, from string, to, rcpts []string, msg io.Reader, o *SendOptions) error {
	mail := "MAIL FROM:<" + from + ">"
	if o.UTF8 {
		if _, ok := c.ext["SMTPUTF8"]; !ok {
			return keep{ErrUTF8Unsupported}
		}
	}
	if o.Body8BitMIME {
		if _, ok := c.ext["8BITMIME"]; !ok {
			return keep{fmt.Errorf("mailsubmit: server does not support 8BITMIME: %w", errors.ErrUnsupported)}
		}
		mail += " BODY=8BITMIME"
	}
	if o.Size > 0 {
		if max := c.maxSize(); max > 0 && o.Size > max {
			return keep{fmt.Errorf("%w: message of %d bytes, server limit %d", ErrTooLarge, o.Size, max)}
		}
		if _, ok := c.ext["SIZE"]; ok {
			mail += " SIZE=" + strconv.FormatInt(o.Size, 10)
		}
	}
	if o.UTF8 {
		mail += " SMTPUTF8"
	}
	cmds := make([]string, 0, 1+len(rcpts))
	cmds = append(cmds, mail)
	for _, r := range rcpts {
		cmds = append(cmds, "RCPT TO:<"+r+">")
	}
	replies, err := c.commands(cmds)
	if err != nil {
		return err
	}
	if replies[0].Code != 250 {
		return c.abort(ctx, replies[0].err("MAIL"))
	}
	var refused *RecipientError
	for i, r := range replies[1:] {
		if r.Code != 250 && r.Code != 251 {
			if refused == nil {
				refused = &RecipientError{}
			}
			refused.Recipients = append(refused.Recipients, to[i])
			refused.Replies = append(refused.Replies, r.err("RCPT"))
		}
	}
	if refused != nil {
		return c.abort(ctx, refused)
	}
	if _, err := c.expect("DATA", "DATA", 354); err != nil {
		var re *ReplyError
		if errors.As(err, &re) {
			return c.abort(ctx, err)
		}
		return err
	}
	bw := bufio.NewWriterSize(c.conn, 8192)
	dw := &dotWriter{w: bw, bol: true}
	if _, err := io.Copy(dw, msg); err != nil {
		if !errors.Is(err, ErrLineTooLong) && dw.werr == nil {
			err = fmt.Errorf("mailsubmit: reading the message: %w", err)
		}
		// The data cannot be ended without delivering a partial
		// message: drop the connection, whatever the error wraps.
		return c.failData(ctx, err)
	}
	if err := dw.Close(); err != nil {
		return c.failData(ctx, err)
	}
	r, err := c.readReply()
	if err != nil {
		return err
	}
	if r.Code != 250 {
		return r.err("DATA")
	}
	return nil
}

// failData makes the Client unusable after an error in the data and
// returns it, or the ctx error when ctx ended.
func (c *Client) failData(ctx context.Context, err error) error {
	if cerr := ctxErr(ctx); cerr != nil {
		err = fmt.Errorf("mailsubmit: %w", cerr)
	}
	c.fail(err)
	return err
}

// commands sends cmds and returns their replies: all at once in batches
// with PIPELINING, else one at a time, stopping after a refused MAIL.
func (c *Client) commands(cmds []string) ([]reply, error) {
	replies := make([]reply, 0, len(cmds))
	if _, ok := c.ext["PIPELINING"]; ok {
		for len(cmds) > 0 {
			n := min(len(cmds), pipelineBatch)
			var b strings.Builder
			for _, l := range cmds[:n] {
				if strings.ContainsAny(l, "\r\n\x00") {
					return nil, keep{fmt.Errorf("%w: CR, LF or NUL in a command", ErrInvalidArg)}
				}
			}
			for _, l := range cmds[:n] {
				c.show(l)
				b.WriteString(l + "\r\n")
			}
			if _, err := io.WriteString(c.conn, b.String()); err != nil {
				return nil, fmt.Errorf("mailsubmit: %w", err)
			}
			for range n {
				r, err := c.readReply()
				if err != nil {
					return nil, err
				}
				replies = append(replies, r)
			}
			cmds = cmds[n:]
		}
		return replies, nil
	}
	for i, l := range cmds {
		r, err := c.cmd(l)
		if err != nil {
			return nil, err
		}
		replies = append(replies, r)
		if i == 0 && r.Code != 250 {
			break
		}
	}
	return replies, nil
}

// abort resets the transaction after a refusal and returns err. When
// RSET fails (a server often closes after a refusal) the Client is
// unusable, and the error joins the refusal and the failure, so callers
// still see the refusal's code.
func (c *Client) abort(ctx context.Context, err error) error {
	if _, rerr := c.cmd("RSET"); rerr != nil {
		if cerr := ctxErr(ctx); cerr != nil {
			rerr = fmt.Errorf("mailsubmit: %w", cerr)
		}
		c.fail(rerr)
		return errors.Join(err, rerr)
	}
	return err
}

// dotWriter writes a message as SMTP data: line ends made CRLF, leading
// dots doubled, lines bounded.
type dotWriter struct {
	w    *bufio.Writer
	bol  bool  // at the beginning of a line
	cr   bool  // the last byte was CR, already written as CRLF
	line int   // bytes in the current line
	werr error // an error from w
}

func (d *dotWriter) Write(p []byte) (int, error) {
	for i, b := range p {
		if d.cr {
			d.cr = false
			if b == '\n' {
				continue
			}
		}
		var err error
		switch b {
		case '\r', '\n':
			_, err = d.w.WriteString("\r\n")
			d.cr = b == '\r'
			d.bol, d.line = true, 0
		default:
			if d.bol && b == '.' {
				err = d.w.WriteByte('.')
			}
			d.bol = false
			if d.line++; d.line > 998 {
				return i, ErrLineTooLong
			}
			if err == nil {
				err = d.w.WriteByte(b)
			}
		}
		if err != nil {
			d.werr = err
			return i, fmt.Errorf("mailsubmit: %w", err)
		}
	}
	return len(p), nil
}

// Close ends the last line and the data, and flushes.
func (d *dotWriter) Close() error {
	end := ".\r\n"
	if !d.bol {
		end = "\r\n.\r\n"
	}
	d.w.WriteString(end)
	if err := d.w.Flush(); err != nil {
		return fmt.Errorf("mailsubmit: %w", err)
	}
	return nil
}
