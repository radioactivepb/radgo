// Package sftp is an SFTP version 3 client (draft-ietf-secsh-filexfer-02),
// the version OpenSSH implements, over any byte stream such as an SSH
// "sftp" subsystem channel.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package sftp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
)

// Packet types.
const (
	fxpInit     = 1
	fxpVersion  = 2
	fxpOpen     = 3
	fxpClose    = 4
	fxpRead     = 5
	fxpWrite    = 6
	fxpLstat    = 7
	fxpFstat    = 8
	fxpSetstat  = 9
	fxpFsetstat = 10
	fxpOpendir  = 11
	fxpReaddir  = 12
	fxpRemove   = 13
	fxpMkdir    = 14
	fxpRmdir    = 15
	fxpRealpath = 16
	fxpStat     = 17
	fxpRename   = 18
	fxpReadlink = 19
	fxpSymlink  = 20
	fxpExtended = 200
	fxpStatus   = 101
	fxpHandle   = 102
	fxpData     = 103
	fxpName     = 104
	fxpAttrs    = 105
	fxpExtReply = 201
)

// Open flags.
const (
	FlagRead   = 0x01
	FlagWrite  = 0x02
	FlagAppend = 0x04
	FlagCreate = 0x08
	FlagTrunc  = 0x10
	FlagExcl   = 0x20
)

// Status codes.
const (
	StatusOK               = 0
	StatusEOF              = 1
	StatusNoSuchFile       = 2
	StatusPermissionDenied = 3
	StatusFailure          = 4
	StatusBadMessage       = 5
	StatusNoConnection     = 6
	StatusConnectionLost   = 7
	StatusOpUnsupported    = 8
)

// StatusError is a non-OK status reply.
type StatusError struct {
	Code uint32
	Msg  string
}

// Error returns the error message.
func (e *StatusError) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("sftp: %s (status %d)", e.Msg, e.Code)
	}
	return fmt.Sprintf("sftp: status %d", e.Code)
}

// Is reports whether the status matches target: StatusNoSuchFile matches
// fs.ErrNotExist, StatusPermissionDenied fs.ErrPermission and
// StatusOpUnsupported errors.ErrUnsupported.
func (e *StatusError) Is(target error) bool {
	switch e.Code {
	case StatusNoSuchFile:
		return target == fs.ErrNotExist
	case StatusPermissionDenied:
		return target == fs.ErrPermission
	case StatusOpUnsupported:
		return target == errors.ErrUnsupported
	}
	return false
}

// Attribute flags.
const (
	AttrSize        = 0x1
	AttrUIDGID      = 0x2
	AttrPermissions = 0x4
	AttrACModTime   = 0x8
	AttrExtended    = 0x80000000
)

// Attrs are file attributes.
type Attrs struct {
	Flags        uint32
	Size         uint64
	UID, GID     uint32
	Perm         uint32
	Atime, Mtime uint32
}

// IsDir reports whether the permissions say directory.
func (a *Attrs) IsDir() bool { return a.Flags&AttrPermissions != 0 && a.Perm&0o170000 == 0o040000 }

// IsRegular reports whether the permissions say regular file.
func (a *Attrs) IsRegular() bool {
	return a.Flags&AttrPermissions == 0 || a.Perm&0o170000 == 0o100000
}

// DirEntry is one READDIR result.
type DirEntry struct {
	Name     string
	LongName string
	Attrs    Attrs
}

// Client is an SFTP session. Its methods may be called from several
// goroutines at once (requests are pipelined); Close fails every pending
// request. Version and Ext are set by NewClient and are read-only.
type Client struct {
	rw      io.ReadWriteCloser
	wmu     sync.Mutex
	mu      sync.Mutex
	next    uint32
	pending map[uint32]chan []byte
	err     error
	Version uint32
	Ext     map[string]string
}

// NewClient performs the INIT/VERSION exchange.
func NewClient(rw io.ReadWriteCloser) (*Client, error) {
	c := &Client{rw: rw, pending: map[uint32]chan []byte{}, Ext: map[string]string{}}
	if err := c.send(fxpInit, binary.BigEndian.AppendUint32(nil, 3)); err != nil {
		return nil, err
	}
	p, err := c.readPacket()
	if err != nil {
		return nil, err
	}
	if p[0] != fxpVersion {
		return nil, errors.New("sftp: server did not answer INIT with VERSION")
	}
	r := &rd{b: p[1:]}
	c.Version = r.u32()
	if r.err != nil {
		return nil, errors.New("sftp: malformed VERSION reply")
	}
	for len(r.b) > 0 && r.err == nil {
		k, v := r.str(), r.str()
		c.Ext[k] = v
	}
	go c.loop()
	return c, nil
}

// Close ends the session.
func (c *Client) Close() error { return c.rw.Close() }

func (c *Client) send(typ byte, body []byte) error {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+1))
	b = append(b, typ)
	b = append(b, body...)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.rw.Write(b)
	return err
}

func (c *Client) readPacket() ([]byte, error) {
	var lb [4]byte
	if _, err := io.ReadFull(c.rw, lb[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(lb[:])
	if n == 0 || n > 1<<20 {
		return nil, errors.New("sftp: invalid packet length")
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(c.rw, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (c *Client) loop() {
	for {
		p, err := c.readPacket()
		if err == nil && len(p) < 5 {
			err = errors.New("sftp: short packet")
		}
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			c.mu.Lock()
			c.err = err
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		id := binary.BigEndian.Uint32(p[1:])
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- p
		}
	}
}

// start sends a request and returns the channel its reply arrives on.
func (c *Client) start(typ byte, body []byte) (chan []byte, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	id := c.next
	c.next++
	ch := make(chan []byte, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.send(typ, append(binary.BigEndian.AppendUint32(nil, id), body...)); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	return ch, nil
}

func (c *Client) wait(ch chan []byte) ([]byte, error) {
	p, ok := <-ch
	if !ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		return nil, c.err
	}
	return p, nil
}

func (c *Client) call(typ byte, body []byte) ([]byte, error) {
	ch, err := c.start(typ, body)
	if err != nil {
		return nil, err
	}
	return c.wait(ch)
}

func statusErr(p []byte) error {
	r := &rd{b: p[5:]}
	code := r.u32()
	if r.err != nil {
		return errors.New("sftp: truncated STATUS reply")
	}
	msg := r.str()
	if code == StatusOK {
		return nil
	}
	if code == StatusEOF {
		return io.EOF
	}
	return &StatusError{Code: code, Msg: msg}
}

func expect(p []byte, typ byte) (*rd, error) {
	if p[0] == fxpStatus {
		if err := statusErr(p); err != nil {
			return nil, err
		}
		return nil, errors.New("sftp: unexpected OK status")
	}
	if p[0] != typ {
		return nil, fmt.Errorf("sftp: unexpected reply type %d", p[0])
	}
	return &rd{b: p[5:]}, nil
}

func (c *Client) statusCall(typ byte, body []byte) error {
	p, err := c.call(typ, body)
	if err != nil {
		return err
	}
	if p[0] != fxpStatus {
		return fmt.Errorf("sftp: unexpected reply type %d", p[0])
	}
	return statusErr(p)
}

func str(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
}

func (a *Attrs) marshal(b []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, a.Flags&^AttrExtended)
	if a.Flags&AttrSize != 0 {
		b = binary.BigEndian.AppendUint64(b, a.Size)
	}
	if a.Flags&AttrUIDGID != 0 {
		b = binary.BigEndian.AppendUint32(b, a.UID)
		b = binary.BigEndian.AppendUint32(b, a.GID)
	}
	if a.Flags&AttrPermissions != 0 {
		b = binary.BigEndian.AppendUint32(b, a.Perm)
	}
	if a.Flags&AttrACModTime != 0 {
		b = binary.BigEndian.AppendUint32(b, a.Atime)
		b = binary.BigEndian.AppendUint32(b, a.Mtime)
	}
	return b
}

func readAttrs(r *rd) Attrs {
	var a Attrs
	a.Flags = r.u32()
	if a.Flags&AttrSize != 0 {
		a.Size = r.u64()
	}
	if a.Flags&AttrUIDGID != 0 {
		a.UID, a.GID = r.u32(), r.u32()
	}
	if a.Flags&AttrPermissions != 0 {
		a.Perm = r.u32()
	}
	if a.Flags&AttrACModTime != 0 {
		a.Atime, a.Mtime = r.u32(), r.u32()
	}
	if a.Flags&AttrExtended != 0 {
		n := r.u32()
		for i := uint32(0); i < n && r.err == nil; i++ {
			r.str()
			r.str()
		}
	}
	return a
}

func (c *Client) attrsCall(typ byte, body []byte) (*Attrs, error) {
	p, err := c.call(typ, body)
	if err != nil {
		return nil, err
	}
	r, err := expect(p, fxpAttrs)
	if err != nil {
		return nil, err
	}
	a := readAttrs(r)
	return &a, r.err
}

// Stat follows symlinks.
func (c *Client) Stat(p string) (*Attrs, error) { return c.attrsCall(fxpStat, str(nil, p)) }

// Lstat does not follow symlinks.
func (c *Client) Lstat(p string) (*Attrs, error) { return c.attrsCall(fxpLstat, str(nil, p)) }

// Fstat stats an open handle.
func (c *Client) Fstat(h string) (*Attrs, error) { return c.attrsCall(fxpFstat, str(nil, h)) }

// SetStat changes attributes.
func (c *Client) SetStat(p string, a *Attrs) error {
	return c.statusCall(fxpSetstat, a.marshal(str(nil, p)))
}

func (c *Client) nameCall(typ byte, body []byte) (string, error) {
	p, err := c.call(typ, body)
	if err != nil {
		return "", err
	}
	r, err := expect(p, fxpName)
	if err != nil {
		return "", err
	}
	if r.u32() < 1 {
		return "", errors.New("sftp: empty NAME reply")
	}
	s := r.str()
	return s, r.err
}

// RealPath canonicalises a path ("." is the home directory).
func (c *Client) RealPath(p string) (string, error) { return c.nameCall(fxpRealpath, str(nil, p)) }

// ReadLink reads a symlink.
func (c *Client) ReadLink(p string) (string, error) { return c.nameCall(fxpReadlink, str(nil, p)) }

// Open opens a file and returns its handle.
func (c *Client) Open(p string, flags uint32, a *Attrs) (string, error) {
	if a == nil {
		a = &Attrs{}
	}
	body := binary.BigEndian.AppendUint32(str(nil, p), flags)
	return c.handleCall(fxpOpen, a.marshal(body))
}

func (c *Client) handleCall(typ byte, body []byte) (string, error) {
	p, err := c.call(typ, body)
	if err != nil {
		return "", err
	}
	r, err := expect(p, fxpHandle)
	if err != nil {
		return "", err
	}
	h := r.str()
	return h, r.err
}

// OpenDir opens a directory for ReadDir.
func (c *Client) OpenDir(p string) (string, error) { return c.handleCall(fxpOpendir, str(nil, p)) }

// CloseHandle closes a file or directory handle.
func (c *Client) CloseHandle(h string) error { return c.statusCall(fxpClose, str(nil, h)) }

// ReadDir returns the next batch of entries, or io.EOF.
func (c *Client) ReadDir(h string) ([]DirEntry, error) {
	p, err := c.call(fxpReaddir, str(nil, h))
	if err != nil {
		return nil, err
	}
	r, err := expect(p, fxpName)
	if err != nil {
		return nil, err
	}
	n := r.u32()
	out := make([]DirEntry, 0, min(n, 1024))
	for i := uint32(0); i < n && r.err == nil; i++ {
		e := DirEntry{Name: r.str(), LongName: r.str()}
		e.Attrs = readAttrs(r)
		out = append(out, e)
	}
	return out, r.err
}

// Remove deletes a file.
func (c *Client) Remove(p string) error { return c.statusCall(fxpRemove, str(nil, p)) }

// Mkdir creates a directory.
func (c *Client) Mkdir(p string, perm uint32) error {
	a := Attrs{Flags: AttrPermissions, Perm: perm}
	return c.statusCall(fxpMkdir, a.marshal(str(nil, p)))
}

// Rmdir removes a directory.
func (c *Client) Rmdir(p string) error { return c.statusCall(fxpRmdir, str(nil, p)) }

// Rename renames a file.
func (c *Client) Rename(from, to string) error {
	return c.statusCall(fxpRename, str(str(nil, from), to))
}

// Symlink creates link pointing at target. Arguments go in OpenSSH's
// (reversed from the draft) order.
func (c *Client) Symlink(target, link string) error {
	return c.statusCall(fxpSymlink, str(str(nil, target), link))
}

// Extended sends an extended request and returns the reply body.
func (c *Client) Extended(name string, body []byte) ([]byte, error) {
	p, err := c.call(fxpExtended, append(str(nil, name), body...))
	if err != nil {
		return nil, err
	}
	if p[0] == fxpStatus {
		return nil, statusErr(p)
	}
	return p[5:], nil
}

// ReadAt reads up to n bytes at off; io.EOF at end of file.
func (c *Client) ReadAt(h string, off uint64, n uint32) ([]byte, error) {
	ch, err := c.startRead(h, off, n)
	if err != nil {
		return nil, err
	}
	return c.finishRead(ch)
}

func (c *Client) startRead(h string, off uint64, n uint32) (chan []byte, error) {
	body := binary.BigEndian.AppendUint64(str(nil, h), off)
	return c.start(fxpRead, binary.BigEndian.AppendUint32(body, n))
}

func (c *Client) finishRead(ch chan []byte) ([]byte, error) {
	p, err := c.wait(ch)
	if err != nil {
		return nil, err
	}
	r, err := expect(p, fxpData)
	if err != nil {
		return nil, err
	}
	d := r.bytes()
	return d, r.err
}

const chunk = 32 << 10

// Download copies the file behind h from offset off to w, keeping several
// reads in flight. limit < 0 means to the end of the file. It returns the
// number of bytes written.
func (c *Client) Download(h string, off uint64, limit int64, w io.Writer) (int64, error) {
	type req struct {
		off uint64
		n   uint32
		ch  chan []byte
	}
	var q []req
	next := off
	end := uint64(1<<63 - 1)
	if limit >= 0 {
		end = off + uint64(limit)
	}
	eof := false
	var written int64
	issue := func() error {
		for len(q) < 16 && !eof && next < end {
			n := uint32(min(uint64(chunk), end-next))
			ch, err := c.startRead(h, next, n)
			if err != nil {
				return err
			}
			q = append(q, req{next, n, ch})
			next += uint64(n)
		}
		return nil
	}
	if err := issue(); err != nil {
		return 0, err
	}
	for len(q) > 0 {
		r := q[0]
		q = q[1:]
		d, err := c.finishRead(r.ch)
		if err == io.EOF || (err == nil && eof) {
			// Nothing is written past the first EOF, even if a later
			// read (of a file that is growing) returns data.
			eof = true
			continue
		}
		if err == nil && (len(d) == 0 || uint32(len(d)) > r.n) {
			err = errors.New("sftp: server returned a bad amount of data")
		}
		if err != nil {
			for _, o := range q {
				c.wait(o.ch)
			}
			return written, err
		}
		if _, err := w.Write(d); err != nil {
			for _, o := range q {
				c.wait(o.ch)
			}
			return written, err
		}
		written += int64(len(d))
		if uint32(len(d)) < r.n {
			// Short read: fetch the rest of this chunk before continuing.
			// Drop outstanding reads, which may now be out of order.
			for _, o := range q {
				c.wait(o.ch)
			}
			q = nil
			next = r.off + uint64(len(d))
		}
		if err := issue(); err != nil {
			return written, err
		}
	}
	return written, nil
}

// Upload writes r to the file behind h starting at off, pipelining writes.
func (c *Client) Upload(h string, off uint64, r io.Reader) (int64, error) {
	var q []chan []byte
	var total int64
	buf := make([]byte, chunk)
	flush := func(all bool) error {
		for len(q) > 0 && (all || len(q) >= 16) {
			p, err := c.wait(q[0])
			q = q[1:]
			if err != nil {
				return err
			}
			if p[0] != fxpStatus {
				return errors.New("sftp: unexpected WRITE reply")
			}
			if err := statusErr(p); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		n, rerr := io.ReadFull(r, buf)
		if n > 0 {
			body := binary.BigEndian.AppendUint64(str(nil, h), off)
			body = append(binary.BigEndian.AppendUint32(body, uint32(n)), buf[:n]...)
			ch, err := c.start(fxpWrite, body)
			if err != nil {
				return total, err
			}
			q = append(q, ch)
			off += uint64(n)
			total += int64(n)
			if err := flush(false); err != nil {
				return total, err
			}
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			return total, flush(true)
		}
		if rerr != nil {
			flush(true)
			return total, rerr
		}
	}
}

type rd struct {
	b   []byte
	err error
}

func (r *rd) u32() uint32 {
	if len(r.b) < 4 {
		r.err = errors.New("sftp: truncated packet")
		r.b = nil
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *rd) u64() uint64 { return uint64(r.u32())<<32 | uint64(r.u32()) }

func (r *rd) bytes() []byte {
	n := r.u32()
	if r.err != nil || uint64(n) > uint64(len(r.b)) {
		r.err = errors.New("sftp: truncated packet")
		r.b = nil
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *rd) str() string { return string(r.bytes()) }
