package sftp

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"strings"
	"testing"
)

type heldReq struct {
	typ byte
	id  uint32
}

// holdServer answers INIT and then only passes requests to reqs; the
// test decides whether and when to answer.
func holdServer(t *testing.T) (*Client, net.Conn, chan heldReq) {
	t.Helper()
	cl, sv := net.Pipe()
	t.Cleanup(func() { cl.Close(); sv.Close() })
	reqs := make(chan heldReq, 64)
	go func() {
		defer close(reqs)
		var lb [4]byte
		for {
			if _, err := io.ReadFull(sv, lb[:]); err != nil {
				return
			}
			p := make([]byte, binary.BigEndian.Uint32(lb[:]))
			if _, err := io.ReadFull(sv, p); err != nil {
				return
			}
			if p[0] == fxpInit {
				b := binary.BigEndian.AppendUint32(nil, 5)
				b = append(b, fxpVersion)
				sv.Write(binary.BigEndian.AppendUint32(b, 3))
				continue
			}
			reqs <- heldReq{p[0], binary.BigEndian.Uint32(p[1:])}
		}
	}()
	c, err := NewClient(cl)
	if err != nil {
		t.Fatal(err)
	}
	return c, sv, reqs
}

// TestContextVariants (#151): each Context variant returns ctx.Err() when
// ctx ends while it waits for the server, and a reply that arrives later
// is dropped without disturbing the next request.
func TestContextVariants(t *testing.T) {
	c, sv, reqs := holdServer(t)
	calls := map[string]func(context.Context) error{
		"Stat":        func(ctx context.Context) error { _, err := c.StatContext(ctx, "/a"); return err },
		"Lstat":       func(ctx context.Context) error { _, err := c.LstatContext(ctx, "/a"); return err },
		"Fstat":       func(ctx context.Context) error { _, err := c.FstatContext(ctx, "h"); return err },
		"SetStat":     func(ctx context.Context) error { return c.SetStatContext(ctx, "/a", &Attrs{}) },
		"RealPath":    func(ctx context.Context) error { _, err := c.RealPathContext(ctx, "."); return err },
		"ReadLink":    func(ctx context.Context) error { _, err := c.ReadLinkContext(ctx, "/l"); return err },
		"Open":        func(ctx context.Context) error { _, err := c.OpenContext(ctx, "/a", FlagRead, nil); return err },
		"OpenDir":     func(ctx context.Context) error { _, err := c.OpenDirContext(ctx, "/"); return err },
		"CloseHandle": func(ctx context.Context) error { return c.CloseHandleContext(ctx, "h") },
		"ReadDir":     func(ctx context.Context) error { _, err := c.ReadDirContext(ctx, "h"); return err },
		"Remove":      func(ctx context.Context) error { return c.RemoveContext(ctx, "/a") },
		"Mkdir":       func(ctx context.Context) error { return c.MkdirContext(ctx, "/d", 0o755) },
		"Rmdir":       func(ctx context.Context) error { return c.RmdirContext(ctx, "/d") },
		"Rename":      func(ctx context.Context) error { return c.RenameContext(ctx, "/a", "/b") },
		"Symlink":     func(ctx context.Context) error { return c.SymlinkContext(ctx, "/a", "/l") },
		"Extended":    func(ctx context.Context) error { _, err := c.ExtendedContext(ctx, "x@y", nil); return err },
		"ReadAt":      func(ctx context.Context) error { _, err := c.ReadAtContext(ctx, "h", 0, 10); return err },
		"Download": func(ctx context.Context) error {
			_, err := c.DownloadContext(ctx, "h", 0, 10, io.Discard) // one READ
			return err
		},
		"Upload": func(ctx context.Context) error {
			_, err := c.UploadContext(ctx, "h", 0, strings.NewReader("data"))
			return err
		},
	}
	for name, call := range calls {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- call(ctx) }()
		r := <-reqs // the request reached the server
		if len(reqs) != 0 {
			t.Fatalf("%s sent more than one request", name)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want context.Canceled", name, err)
		}
		// Late reply to the abandoned request: dropped.
		sv.Write(pkt(fxpStatus, r.id, status(StatusOK, "")))
		// A pre-cancelled ctx sends nothing.
		if err := call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("%s with a done ctx: %v", name, err)
		}
	}
	// The client still works and matches replies to the right request.
	done := make(chan error, 1)
	go func() { done <- c.RemoveContext(context.Background(), "/a") }()
	r := <-reqs
	if r.typ != fxpRemove {
		t.Fatalf("got request type %d, want REMOVE", r.typ)
	}
	sv.Write(pkt(fxpStatus, r.id, status(StatusNoSuchFile, "gone")))
	if err := <-done; !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Remove after cancellations: %v", err)
	}
}

// TestNewClientContextCancel: a server that never sends VERSION; the
// cancelled NewClientContext returns ctx.Err() and closes rw.
func TestNewClientContextCancel(t *testing.T) {
	cl, sv := net.Pipe()
	defer sv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := NewClientContext(ctx, cl)
		done <- err
	}()
	init := make([]byte, 9)
	if _, err := io.ReadFull(sv, init); err != nil || init[4] != fxpInit {
		t.Fatalf("INIT: %x %v", init, err)
	}
	go io.Copy(io.Discard, sv)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("NewClientContext: %v", err)
	}
	if _, err := cl.Write([]byte{0}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("rw not closed: %v", err)
	}
}
