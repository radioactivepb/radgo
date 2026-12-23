package mailmsg

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/net/idna"
)

// Errors returned by WriteTo and Envelope. Errors from them wrap one of
// these with the details.
var (
	// ErrInvalidAddress is returned for an address that does not parse,
	// has a domain that IDNA refuses, is longer than RFC 5321 allows (64
	// bytes for the local part, 254 in all), or has a local part with
	// characters other than letters, digits, visible non-ASCII UTF-8
	// and !#$%&'*+-/=?^_`{|}~. (so no space, quote, comma or "@": give
	// addresses unquoted, one per mail.Address), and for a display name
	// with a control character or invalid UTF-8.
	ErrInvalidAddress = errors.New("mailmsg: invalid address")
	// ErrInvalidHeader is returned for a header field name or value that
	// cannot be written safely: a control character (CR and LF included,
	// so a value cannot add a field of its own; also C1 controls, U+2028
	// and U+2029, and the bidi override, embedding and isolate
	// characters U+202A to U+202E and U+2066 to U+2069, which can make
	// text show as other text), invalid UTF-8, a name
	// the Message sets itself, a malformed ID or content type, or a line
	// over 998 characters that cannot be folded.
	ErrInvalidHeader = errors.New("mailmsg: invalid header field")
	// ErrNoRecipients is returned when To, Cc and Bcc are all empty.
	ErrNoRecipients = errors.New("mailmsg: no recipients")
	// ErrMissingContentID is returned for an inline part without a
	// ContentID, or inline parts in a message without HTML.
	ErrMissingContentID = errors.New("mailmsg: inline part without content ID, or without HTML")
	// ErrUnsupportedType is returned for a part whose content type is
	// multipart/* or message/*, which this package does not build. It
	// matches errors.ErrUnsupported.
	ErrUnsupportedType = errs.Unsupported("mailmsg: unsupported part content type")
)

// Message is one message to write. The zero value with From and one
// recipient set is a valid message with an empty text body.
//
// WriteTo and Envelope do not change the Message, so it may be written
// again (to retry a send) and used from several goroutines at once, as
// long as nothing changes it meanwhile.
type Message struct {
	// From is the author. Required.
	From *mail.Address
	// Sender is the mailbox that sends for From, when it differs. Nil
	// means none. When set it is also the envelope sender.
	Sender *mail.Address
	// ReplyTo are the addresses replies should go to. Empty means From.
	ReplyTo []*mail.Address
	// To and Cc are the visible recipients.
	To, Cc []*mail.Address
	// Bcc are hidden recipients: they are in the envelope only and never
	// written to the header. A Bcc recipient who should see their own
	// Bcc line needs a separate message.
	Bcc []*mail.Address

	// Subject is the subject line, UTF-8. Empty means no Subject field.
	Subject string
	// Date is the date field, written in its own time zone. Zero means
	// the time of each WriteTo, in UTC.
	Date time.Time
	// MessageID is the Message-ID, without angle brackets, such as one
	// from GenerateID. Empty means a new random ID on each WriteTo, at
	// the domain of From.
	MessageID string
	// InReplyTo and References are message IDs, without angle brackets,
	// for a reply (RFC 5322 section 3.6.4).
	InReplyTo  []string
	References []string

	// Header holds extra fields such as List-Unsubscribe or
	// Auto-Submitted. Each value is written as its own field, in name
	// order. Names the Message sets itself (Date, From, Sender, Reply-To,
	// To, Cc, Bcc, Subject, Message-ID, In-Reply-To, References,
	// MIME-Version and Content-*) are refused with ErrInvalidHeader.
	// Values are folded at spaces; a value with non-ASCII text is
	// written as RFC 2047 encoded words, so do not put non-ASCII text in
	// a field whose syntax is structured.
	Header textproto.MIMEHeader

	// Text is the text/plain body, UTF-8. Empty means none.
	Text string
	// HTML is the text/html body, UTF-8. Empty means none. With both,
	// the message is multipart/alternative and readers show the HTML
	// when they can.
	HTML string

	// Inline are parts shown inside the HTML, such as images it links
	// to as "cid:"+ContentID. They need HTML and a ContentID each.
	Inline []*Part
	// Attachments are parts the reader saves or opens on their own.
	Attachments []*Part
}

// Part is an attachment or an inline part. Set one of Data and Open:
// with both, Open is used and Data is ignored; with neither, the part is
// empty.
type Part struct {
	// Filename is the name shown and saved; it may be non-ASCII. Empty
	// means none.
	Filename string
	// ContentType is the media type, with any parameters, such as
	// "image/png" or "text/plain; charset=utf-8". Empty means
	// mime.TypeByExtension of the Filename's extension, else
	// application/octet-stream. That guess depends on the system's
	// tables, so set ContentType when it matters.
	ContentType string
	// ContentID identifies an inline part, without angle brackets, as
	// GenerateID makes them. Required for Inline parts.
	ContentID string
	// Data is the content. It is kept, not copied.
	Data []byte
	// Open returns the content. It is called once for each WriteTo, and
	// what it returns is closed.
	Open func() (io.ReadCloser, error)
	// Header holds extra part fields such as Content-Description. The
	// names Content-Type, Content-Transfer-Encoding, Content-Disposition
	// and Content-ID are refused with ErrInvalidHeader; values follow the
	// rules of Message.Header.
	Header textproto.MIMEHeader
}

// AttachFile returns a Part that reads the file at path on each write,
// named by the file's base name, with the content type guessed from its
// extension. It returns an error if path is not a regular file now.
func AttachFile(path string) (*Part, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("mailmsg: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("mailmsg: %s: not a regular file", path)
	}
	return &Part{
		Filename: filepath.Base(path),
		Open:     func() (io.ReadCloser, error) { return os.Open(path) },
	}, nil
}

// GenerateID returns a new random ID, "<32 hex digits>@domain" without
// angle brackets, for Message.MessageID or Part.ContentID. A non-ASCII
// domain is converted to its ASCII form; an empty one means "localhost".
func GenerateID(domain string) (string, error) {
	if domain == "" {
		domain = "localhost"
	}
	if !isASCII(domain) {
		d, err := idna.Lookup.ToASCII(domain)
		if err != nil {
			return "", fmt.Errorf("%w: domain %q: %v", ErrInvalidHeader, domain, err)
		}
		domain = d
	}
	var b [16]byte
	rand.Read(b[:])
	id := hex.EncodeToString(b[:]) + "@" + domain
	if err := checkID(id); err != nil {
		return "", err
	}
	return id, nil
}

// checked holds a Message's checked addresses.
type checked struct {
	from            address
	sender          []address // none or one
	replyTo, to, cc []address
	bcc             []address
}

func checkList(list []*mail.Address) ([]address, error) {
	out := make([]address, 0, len(list))
	for _, a := range list {
		c, err := checkAddress(a)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (m *Message) check() (*checked, error) {
	c := &checked{}
	var err error
	if m.From == nil {
		return nil, fmt.Errorf("%w: no From", ErrInvalidAddress)
	}
	if c.from, err = checkAddress(m.From); err != nil {
		return nil, err
	}
	if m.Sender != nil {
		a, err := checkAddress(m.Sender)
		if err != nil {
			return nil, err
		}
		c.sender = []address{a}
	}
	if c.replyTo, err = checkList(m.ReplyTo); err != nil {
		return nil, err
	}
	if c.to, err = checkList(m.To); err != nil {
		return nil, err
	}
	if c.cc, err = checkList(m.Cc); err != nil {
		return nil, err
	}
	if c.bcc, err = checkList(m.Bcc); err != nil {
		return nil, err
	}
	if len(c.to)+len(c.cc)+len(c.bcc) == 0 {
		return nil, ErrNoRecipients
	}
	return c, nil
}

// Envelope returns the SMTP envelope: the reverse path (Sender when set,
// else From) and every To, Cc and Bcc address once, in that order, with
// domains in their ASCII form and local parts quoted where SMTP needs
// it, all without angle brackets. It returns ErrInvalidAddress or
// ErrNoRecipients as WriteTo would.
func (m *Message) Envelope() (from string, to []string, err error) {
	c, err := m.check()
	if err != nil {
		return "", nil, err
	}
	from = c.from.spec
	if len(c.sender) > 0 {
		from = c.sender[0].spec
	}
	seen := map[string]bool{}
	for _, list := range [][]address{c.to, c.cc, c.bcc} {
		for _, a := range list {
			// Domains are case-insensitive, local parts are not.
			key := a.spec[:len(a.spec)-len(a.domain)] + strings.ToLower(a.domain)
			if !seen[key] {
				seen[key] = true
				to = append(to, a.spec)
			}
		}
	}
	return from, to, nil
}

// NeedsSMTPUTF8 reports whether an address of m keeps a non-ASCII local
// part, which only a server with the SMTPUTF8 extension (RFC 6531)
// accepts. Invalid addresses are not counted.
func (m *Message) NeedsSMTPUTF8() bool {
	all := []*mail.Address{m.From, m.Sender}
	for _, l := range [][]*mail.Address{m.ReplyTo, m.To, m.Cc, m.Bcc} {
		all = append(all, l...)
	}
	for _, a := range all {
		if a == nil {
			continue
		}
		if c, err := checkAddress(a); err == nil && c.utf8 {
			return true
		}
	}
	return false
}

// reserved names Message.Header may not set (canonical form).
var reserved = map[string]bool{
	"Date": true, "From": true, "Sender": true, "Reply-To": true, "To": true,
	"Cc": true, "Bcc": true, "Subject": true, "Message-Id": true,
	"In-Reply-To": true, "References": true, "Mime-Version": true,
}

// partReserved names Part.Header may not set (canonical form).
var partReserved = map[string]bool{
	"Content-Type": true, "Content-Transfer-Encoding": true,
	"Content-Disposition": true, "Content-Id": true, "Mime-Version": true,
}

// extraFields renders h's fields in name order, refusing names for
// which refuse returns true.
func extraFields(h textproto.MIMEHeader, refuse func(canon string) bool) (string, error) {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		if err := checkName(k); err != nil {
			return "", err
		}
		if refuse(textproto.CanonicalMIMEHeaderKey(k)) {
			return "", fmt.Errorf("%w: %s is set by the package", ErrInvalidHeader, k)
		}
		for _, v := range h[k] {
			if !checkText(v) || hasBidiControl(v) {
				return "", fmt.Errorf("%w: %s: control character, bidi control or invalid UTF-8", ErrInvalidHeader, k)
			}
			f := newField(k)
			f.unstructured(v, false)
			if f.tooBig {
				return "", fmt.Errorf("%w: %s: line over %d characters", ErrInvalidHeader, k, maxLine)
			}
			b.WriteString(f.String())
		}
	}
	return b.String(), nil
}

// idList renders a field of message IDs.
func idList(name string, ids []string) (string, error) {
	f := newField(name)
	for _, id := range ids {
		if err := checkID(id); err != nil {
			return "", err
		}
		f.atom("<" + id + ">")
	}
	return f.String(), nil
}

// header renders the message's own header fields, before the MIME ones.
func (m *Message) header(c *checked) (string, error) {
	var b strings.Builder
	date := m.Date
	if date.IsZero() {
		// UTC, so the message does not tell the machine's time zone.
		date = time.Now().UTC()
	}
	b.WriteString("Date: " + date.Format(time.RFC1123Z) + "\r\n")
	for _, l := range []struct {
		name string
		list []address
	}{{"From", []address{c.from}}, {"Sender", c.sender}, {"Reply-To", c.replyTo}, {"To", c.to}, {"Cc", c.cc}} {
		if len(l.list) == 0 {
			continue
		}
		f := newField(l.name)
		f.addresses(l.list)
		if f.tooBig {
			return "", fmt.Errorf("%w: %s: line over %d characters", ErrInvalidHeader, l.name, maxLine)
		}
		b.WriteString(f.String())
	}
	id := m.MessageID
	if id == "" {
		var err error
		if id, err = GenerateID(c.from.domain); err != nil {
			return "", err
		}
	}
	s, err := idList("Message-ID", []string{id})
	if err != nil {
		return "", err
	}
	b.WriteString(s)
	for _, l := range []struct {
		name string
		ids  []string
	}{{"In-Reply-To", m.InReplyTo}, {"References", m.References}} {
		if len(l.ids) == 0 {
			continue
		}
		s, err := idList(l.name, l.ids)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	if m.Subject != "" {
		if !checkText(m.Subject) || hasBidiControl(m.Subject) {
			return "", fmt.Errorf("%w: Subject: control character, bidi control or invalid UTF-8", ErrInvalidHeader)
		}
		f := newField("Subject")
		f.unstructured(m.Subject, true)
		if f.tooBig {
			return "", fmt.Errorf("%w: Subject: line over %d characters", ErrInvalidHeader, maxLine)
		}
		b.WriteString(f.String())
	}
	extra, err := extraFields(m.Header, func(k string) bool {
		return reserved[k] || strings.HasPrefix(k, "Content-")
	})
	if err != nil {
		return "", err
	}
	b.WriteString(extra)
	b.WriteString("MIME-Version: 1.0\r\n")
	return b.String(), nil
}

// node is one MIME entity to write: a leaf or a multipart.
type node struct {
	header   string // the Content-* fields and extra fields, each with CRLF
	body     func(w io.Writer) error
	children []*node // multipart when set
	subtype  string  // multipart subtype
}

// newBoundary returns a boundary. Tests replace it to get fixed output.
var newBoundary = func() string {
	var b [15]byte
	rand.Read(b[:])
	// "=_" cannot appear in base64 or quoted-printable output.
	return "=_" + hex.EncodeToString(b[:])
}

func multi(subtype string, children ...*node) *node {
	if len(children) == 1 {
		return children[0]
	}
	return &node{subtype: subtype, children: children}
}

// write writes n's header fields and body; boundaries are drawn as
// needed.
func (n *node) write(w io.Writer) error {
	if n.children == nil {
		if _, err := io.WriteString(w, n.header+"\r\n"); err != nil {
			return err
		}
		return n.body(w)
	}
	bd := newBoundary()
	f := newField("Content-Type")
	f.atom("multipart/" + n.subtype + ";")
	f.atom(renderParam("boundary", bd))
	if _, err := io.WriteString(w, f.String()+"\r\n"); err != nil {
		return err
	}
	for _, c := range n.children {
		if _, err := io.WriteString(w, "--"+bd+"\r\n"); err != nil {
			return err
		}
		if err := c.write(w); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "\r\n"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "--"+bd+"--\r\n")
	return err
}

// textNode returns a text/plain or text/html leaf.
func textNode(subtype, s string) *node {
	s = crlf(s)
	seven := sevenBit(s)
	h := "Content-Type: text/" + subtype + "; charset=utf-8\r\n"
	if seven {
		h += "Content-Transfer-Encoding: 7bit\r\n"
	} else {
		h += "Content-Transfer-Encoding: quoted-printable\r\n"
	}
	return &node{header: h, body: func(w io.Writer) error {
		if seven {
			_, err := io.WriteString(w, s)
			return err
		}
		return writeQP(w, s)
	}}
}

// partNode checks p and returns its leaf.
func partNode(p *Part, inline bool) (*node, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil part", ErrInvalidHeader)
	}
	if !checkFilename(p.Filename) {
		return nil, fmt.Errorf("%w: file name %q", ErrInvalidHeader, p.Filename)
	}
	ct := p.ContentType
	if ct == "" {
		if ext := filepath.Ext(p.Filename); ext != "" {
			ct = mime.TypeByExtension(ext)
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
	}
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return nil, fmt.Errorf("%w: content type %q: %v", ErrInvalidHeader, ct, err)
	}
	if strings.HasPrefix(mt, "multipart/") || strings.HasPrefix(mt, "message/") {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedType, mt)
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		if k != "name" || p.Filename == "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	ps := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		v := params[k]
		// ASCII only, and nothing that looks like an RFC 2047 word,
		// which mail programs would decode (a "name" could then carry
		// any character); set Filename for a non-ASCII name.
		if !isASCII(v) || !checkText(v) || strings.Contains(v, "=?") {
			return nil, fmt.Errorf("%w: content type parameter %s", ErrInvalidHeader, k)
		}
		ps = append(ps, renderParam(k, v))
	}
	var words []string // the rest of a name in several encoded words
	if p.Filename != "" {
		words = nameParam(p.Filename)
		ps, words = append(ps, words[0]), words[1:]
	}
	ctf := newField("Content-Type")
	ctf.params(mt, ps)
	for _, w := range words {
		ctf.atom(w)
	}
	var h strings.Builder
	h.WriteString(ctf.String())
	h.WriteString("Content-Transfer-Encoding: base64\r\n")
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	df := newField("Content-Disposition")
	var file []string
	if p.Filename != "" {
		file = filenameParams("filename", p.Filename)
	}
	df.params(disp, file)
	h.WriteString(df.String())
	if p.ContentID != "" {
		if err := checkID(p.ContentID); err != nil {
			return nil, err
		}
		h.WriteString("Content-ID: <" + p.ContentID + ">\r\n")
	}
	extra, err := extraFields(p.Header, func(k string) bool { return partReserved[k] })
	if err != nil {
		return nil, err
	}
	h.WriteString(extra)
	if ctf.tooBig || df.tooBig {
		return nil, fmt.Errorf("%w: part header line over %d characters", ErrInvalidHeader, maxLine)
	}
	return &node{header: h.String(), body: func(w io.Writer) error {
		bw := newBase64Writer(w)
		if p.Open == nil {
			if _, err := bw.Write(p.Data); err != nil {
				return err
			}
			return bw.Close()
		}
		r, err := p.Open()
		if err != nil {
			return &partError{p.Filename, err}
		}
		_, err = io.Copy(bw, readErr{r, p.Filename})
		cerr := r.Close()
		if err == nil && cerr != nil {
			err = &partError{p.Filename, cerr}
		}
		if err != nil {
			return err
		}
		return bw.Close()
	}}, nil
}

// partError is an error from a Part's Open, Read or Close.
type partError struct {
	name string
	err  error
}

func (e *partError) Error() string { return fmt.Sprintf("mailmsg: part %q: %v", e.name, e.err) }
func (e *partError) Unwrap() error { return e.err }

// readErr marks errors from r as part errors, so they can be told from
// errors writing.
type readErr struct {
	r    io.Reader
	name string
}

func (r readErr) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF {
		err = &partError{r.name, err}
	}
	return n, err
}

// tree checks m's body and returns its MIME tree.
func (m *Message) tree() (*node, error) {
	if len(m.Inline) > 0 && m.HTML == "" {
		return nil, ErrMissingContentID
	}
	var body *node
	if m.HTML == "" {
		body = textNode("plain", m.Text)
	} else {
		html := textNode("html", m.HTML)
		rel := []*node{html}
		for _, p := range m.Inline {
			if p != nil && p.ContentID == "" {
				return nil, ErrMissingContentID
			}
			n, err := partNode(p, true)
			if err != nil {
				return nil, err
			}
			rel = append(rel, n)
		}
		html = multi("related", rel...)
		if m.Text != "" {
			body = multi("alternative", textNode("plain", m.Text), html)
		} else {
			body = html
		}
	}
	mixed := []*node{body}
	for _, p := range m.Attachments {
		n, err := partNode(p, false)
		if err != nil {
			return nil, err
		}
		mixed = append(mixed, n)
	}
	return multi("mixed", mixed...), nil
}

// countWriter counts the bytes written to w.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// WriteTo writes the message to w with CRLF line ends. Header lines are
// at most 78 characters, or 76 with encoded words, where the content
// allows and never over 998; bodies are 7-bit (quoted-printable text,
// base64 parts), so the message needs no 8BITMIME. Only a non-ASCII
// local part in an address leaves 8-bit text in the header (see
// NeedsSMTPUTF8).
//
// Everything but the parts' content is checked before the first byte is
// written. Errors wrap ErrInvalidAddress, ErrInvalidHeader,
// ErrNoRecipients, ErrMissingContentID or ErrUnsupportedType, or are an
// error from a Part's Open, Read or Close (wrapped, with the part's
// name) or from w. WriteTo implements io.WriterTo.
func (m *Message) WriteTo(w io.Writer) (n int64, err error) {
	c, err := m.check()
	if err != nil {
		return 0, err
	}
	head, err := m.header(c)
	if err != nil {
		return 0, err
	}
	t, err := m.tree()
	if err != nil {
		return 0, err
	}
	cw := &countWriter{w: w}
	bw := bufio.NewWriterSize(cw, 8192)
	_, err = io.WriteString(bw, head)
	if err == nil {
		err = t.write(bw)
	}
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		return cw.n, wrapWrite(err)
	}
	return cw.n, nil
}

func wrapWrite(err error) error {
	var pe *partError
	if errors.As(err, &pe) {
		return err
	}
	return fmt.Errorf("mailmsg: %w", err)
}

var _ io.WriterTo = (*Message)(nil)
