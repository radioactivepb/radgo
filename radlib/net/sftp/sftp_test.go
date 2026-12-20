package sftp

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"sort"
	"strings"
	"sync"
	"testing"
)

// memServer is a small in-memory SFTP v3 server for tests. It answers
// requests out of order to exercise the client's request matching.
type memServer struct {
	mu      sync.Mutex
	files   map[string][]byte
	dirs    map[string]bool
	handles map[string]string // handle -> path ("dir:" prefix for directories)
	listed  map[string]bool
	next    int
	reads   int // READ requests seen
}

type trd struct {
	b []byte
	i int
}

func (r *trd) u32() uint32 { v := binary.BigEndian.Uint32(r.b[r.i:]); r.i += 4; return v }
func (r *trd) u64() uint64 { v := binary.BigEndian.Uint64(r.b[r.i:]); r.i += 8; return v }
func (r *trd) str() string { n := int(r.u32()); s := string(r.b[r.i : r.i+n]); r.i += n; return s }
func (r *trd) attrs() {
	f := r.u32()
	if f&1 != 0 {
		r.u64()
	}
	if f&2 != 0 {
		r.u32()
		r.u32()
	}
	if f&4 != 0 {
		r.u32()
	}
	if f&8 != 0 {
		r.u32()
		r.u32()
	}
}

func pkt(typ byte, id uint32, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+5))
	b = append(b, typ)
	b = binary.BigEndian.AppendUint32(b, id)
	return append(b, body...)
}

func sstr(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
}

func status(code uint32, msg string) []byte {
	return sstr(sstr(binary.BigEndian.AppendUint32(nil, code), msg), "")
}

func fileAttrs(size int, dir bool) []byte {
	b := binary.BigEndian.AppendUint32(nil, 1|4)
	b = binary.BigEndian.AppendUint64(b, uint64(size))
	perm := uint32(0o100644)
	if dir {
		perm = 0o040755
	}
	return binary.BigEndian.AppendUint32(b, perm)
}

func (s *memServer) serve(c net.Conn) {
	defer c.Close()
	var wmu sync.Mutex
	write := func(b []byte) { wmu.Lock(); c.Write(b); wmu.Unlock() }
	hdr := make([]byte, 4)
	for {
		if _, err := io.ReadFull(c, hdr); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint32(hdr))
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		typ := body[0]
		if typ == 1 { // INIT
			write([]byte{0, 0, 0, 5, 2, 0, 0, 0, 3})
			continue
		}
		r := &trd{b: body[1:]}
		id := r.u32()
		reply := s.handle(typ, id, r)
		// shuffle: some replies go out from a goroutine after later ones
		if typ == 5 && id%3 == 0 {
			go write(reply)
		} else {
			write(reply)
		}
	}
}

func (s *memServer) handle(typ byte, id uint32, r *trd) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	newHandle := func(p string) []byte {
		s.next++
		h := string(rune('A' + s.next))
		s.handles[h] = p
		return pkt(102, id, sstr(nil, h))
	}
	switch typ {
	case 3: // OPEN
		p := r.str()
		flags := r.u32()
		r.attrs()
		if _, ok := s.files[p]; !ok {
			if flags&8 == 0 { // CREAT
				return pkt(101, id, status(2, "No such file"))
			}
			s.files[p] = nil
		}
		if flags&16 != 0 { // TRUNC
			s.files[p] = nil
		}
		return newHandle(p)
	case 11: // OPENDIR
		p := r.str()
		if !s.dirs[p] {
			return pkt(101, id, status(2, "No such directory"))
		}
		return newHandle("dir:" + p)
	case 4: // CLOSE
		delete(s.handles, r.str())
		return pkt(101, id, status(0, ""))
	case 5: // READ
		s.reads++
		p := s.handles[r.str()]
		off, n := r.u64(), int(r.u32())
		data := s.files[p]
		if off >= uint64(len(data)) {
			return pkt(101, id, status(1, "EOF"))
		}
		end := min(int(off)+n, len(data))
		return pkt(103, id, sstr(nil, string(data[off:end])))
	case 6: // WRITE
		p := s.handles[r.str()]
		off := int(r.u64())
		d := r.str()
		f := s.files[p]
		if len(f) < off+len(d) {
			f = append(f, make([]byte, off+len(d)-len(f))...)
		}
		copy(f[off:], d)
		s.files[p] = f
		return pkt(101, id, status(0, ""))
	case 12: // READDIR
		h := r.str()
		p := strings.TrimPrefix(s.handles[h], "dir:")
		if s.listed[h] {
			return pkt(101, id, status(1, "EOF"))
		}
		s.listed[h] = true
		var names []string
		for f := range s.files {
			if strings.HasPrefix(f, p+"/") && !strings.Contains(f[len(p)+1:], "/") {
				names = append(names, f[len(p)+1:])
			}
		}
		sort.Strings(names)
		b := binary.BigEndian.AppendUint32(nil, uint32(len(names)))
		for _, n := range names {
			b = sstr(b, n)
			b = sstr(b, "-rw-r--r-- 1 u g "+n)
			b = append(b, fileAttrs(len(s.files[p+"/"+n]), false)...)
		}
		return pkt(104, id, b)
	case 17, 7: // STAT, LSTAT
		p := r.str()
		if s.dirs[p] {
			return pkt(105, id, fileAttrs(0, true))
		}
		f, ok := s.files[p]
		if !ok {
			return pkt(101, id, status(2, "No such file"))
		}
		return pkt(105, id, fileAttrs(len(f), false))
	case 13: // REMOVE
		p := r.str()
		if _, ok := s.files[p]; !ok {
			return pkt(101, id, status(2, "No such file"))
		}
		delete(s.files, p)
		return pkt(101, id, status(0, ""))
	case 14: // MKDIR
		s.dirs[r.str()] = true
		return pkt(101, id, status(0, ""))
	case 18: // RENAME
		from, to := r.str(), r.str()
		s.files[to] = s.files[from]
		delete(s.files, from)
		return pkt(101, id, status(0, ""))
	case 16: // REALPATH
		p := r.str()
		b := binary.BigEndian.AppendUint32(nil, 1)
		b = sstr(sstr(b, "/home/u"+strings.TrimPrefix(p, ".")), "")
		return pkt(104, id, append(b, 0, 0, 0, 0))
	}
	return pkt(101, id, status(8, "unsupported"))
}

func newTestClient(t *testing.T) (*Client, *memServer) {
	t.Helper()
	s := &memServer{files: map[string][]byte{}, dirs: map[string]bool{"/d": true}, handles: map[string]string{}, listed: map[string]bool{}}
	a, b := net.Pipe()
	go s.serve(b)
	c, err := NewClient(a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, s
}

func TestUploadDownload(t *testing.T) {
	c, s := newTestClient(t)
	n, _ := rand.Int(rand.Reader, big.NewInt(1000))
	data := make([]byte, 300_000+int(n.Int64()))
	rand.Read(data)

	h, err := c.Open("/d/f.bin", FlagWrite|FlagCreate|FlagTrunc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := c.Upload(h, 0, bytes.NewReader(data)); err != nil || w != int64(len(data)) {
		t.Fatalf("upload: %d %v", w, err)
	}
	c.CloseHandle(h)
	if !bytes.Equal(s.files["/d/f.bin"], data) {
		t.Fatal("uploaded data differs")
	}

	h, err = c.Open("/d/f.bin", FlagRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if got, err := c.Download(h, 0, -1, &out); err != nil || got != int64(len(data)) || !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("download: %d %v equal=%v", got, err, bytes.Equal(out.Bytes(), data))
	}
	out.Reset()
	if got, err := c.Download(h, 1000, 5000, &out); err != nil || got != 5000 || !bytes.Equal(out.Bytes(), data[1000:6000]) {
		t.Fatalf("range download: %d %v", got, err)
	}
	c.CloseHandle(h)
}

func TestStatDirErrors(t *testing.T) {
	c, s := newTestClient(t)
	s.files["/d/a"] = []byte("aa")
	s.files["/d/b"] = []byte("bbb")
	a, err := c.Stat("/d/b")
	if err != nil || a.Size != 3 || a.IsDir() {
		t.Fatalf("stat: %+v %v", a, err)
	}
	if a, err := c.Stat("/d"); err != nil || !a.IsDir() {
		t.Fatalf("stat dir: %+v %v", a, err)
	}
	_, err = c.Stat("/nope")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 2 {
		t.Fatalf("missing: %v", err)
	}
	h, err := c.OpenDir("/d")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for {
		ents, err := c.ReadDir(h)
		for _, e := range ents {
			names = append(names, e.Name)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(names, ",") != "a,b" {
		t.Fatalf("readdir: %v", names)
	}
	if err := c.Rename("/d/a", "/d/c"); err != nil || s.files["/d/c"] == nil {
		t.Fatalf("rename: %v", err)
	}
	if err := c.Remove("/d/c"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove("/d/c"); err == nil {
		t.Fatal("removed twice")
	}
	if p, err := c.RealPath("."); err != nil || p != "/home/u" {
		t.Fatalf("realpath: %q %v", p, err)
	}
}
