package x11

import (
	"io"
	"os"
	"slices"
	"testing"
)

// xcMisc is a fake server with XC-MISC that answers GetXIDRange with each
// of ranges in turn, then with the answer that means there are none.
func xcMisc(t *testing.T, ranges ...[2]uint32) *Conn {
	return fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
		b := make([]byte, 24)
		switch {
		case req[0] == opQueryExtension:
			if name := string(req[8 : 8+le.Uint16(req[4:])]); name != "XC-MISC" {
				t.Errorf("asked for %s", name)
			}
			b[0], b[1] = 1, 136
			writeReply(w, seq, 0, b)
		case req[0] == 136 && req[1] == 1:
			r := [2]uint32{0, 1}
			if len(ranges) > 0 {
				r, ranges = ranges[0], ranges[1:]
			}
			le.PutUint32(b[0:], r[0])
			le.PutUint32(b[4:], r[1])
			writeReply(w, seq, 0, b)
		}
	})
}

func newIDs(t *testing.T, c *Conn, n int) []uint32 {
	t.Helper()
	var ids []uint32
	for range n {
		id, err := c.NewID()
		if err != nil {
			t.Fatalf("after %d ids: %v", len(ids), err)
		}
		ids = append(ids, id)
	}
	return ids
}

// A connection that has used up its ids goes on with those the server has
// free again, without the ones just given out, which the server may not
// know of yet.
func TestNewIDStartsOver(t *testing.T) {
	base := xcMisc(t).Setup.ResourceIDBase
	c := xcMisc(t, [2]uint32{base | 6, 4}, [2]uint32{base | 1, 2})
	c.Setup.ResourceMask = 7
	if got, want := newIDs(t, c, 7), []uint32{base | 1, base | 2, base | 3, base | 4, base | 5, base | 6, base | 7}; !slices.Equal(got, want) {
		t.Fatalf("first ids %x, want %x", got, want)
	}
	c.Setup.ResourceMask = 0xff // so that 8 and 9 are ids too
	if got, want := newIDs(t, c, 2), []uint32{base | 8, base | 9}; !slices.Equal(got, want) {
		t.Fatalf("ids of the free range %x, want %x", got, want)
	}
	// 1 and 2 were given out lately: nothing is left.
	if id, err := c.NewID(); err == nil {
		t.Fatalf("got %x, which is given out", id)
	}
	if id, err := c.NewID(); err == nil {
		t.Fatalf("got %x from a server with no free ids", id)
	}
}

// The same with a real server: its ids are used up but for a few, as
// after weeks of menus, and new pixmaps still work.
func TestNewIDStartsOverE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("RADUI_E2E and DISPLAY not set")
	}
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	root := c.Setup.Screens[0].Root
	pixmap := func() uint32 {
		id, err := c.NewID()
		if err != nil {
			t.Fatal(err)
		}
		c.CreatePixmap(id, root, 1, 1, 1)
		return id
	}
	kept := map[uint32]bool{}
	for range 100 {
		kept[pixmap()] = true
	}
	c.idsLeft = 3
	for range 1000 {
		id := pixmap()
		if kept[id] {
			t.Fatalf("id %x is in use", id)
		}
		c.FreePixmap(id)
	}
	if err := c.Sync(); err != nil {
		t.Fatal(err)
	}
	if c.AsyncErrors > 0 {
		t.Fatalf("%d errors, the last: %v", c.AsyncErrors, c.LastAsync)
	}
}
