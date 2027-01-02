//go:build unix

package wayland

import (
	"os"
	"syscall"
	"testing"
)

// Every type whose Dispatch takes fds declares them, so its zombie can
// take them too.
var (
	_ fdEventer = (*DataSource)(nil)
	_ fdEventer = (*PrimarySource)(nil)
	_ fdEventer = (*Keyboard)(nil)
	_ fdEventer = (*DmabufFeedback)(nil)
	_ fdEventer = (*ColorInformation)(nil)
)

// TestDestroyedSourceTakesItsFd checks that a send event on its way to a
// source that was destroyed has its fd taken and closed by the zombie,
// so the next fd-carrying event (here a keymap) gets its own fd and the
// program pasting from the source sees end of file at once (#64).
func TestDestroyedSourceTakesItsFd(t *testing.T) {
	cases := []struct {
		name   string
		newSrc func(c *Conn) (id uint32, setHandler func(func(string, int)), destroy func() error)
		sendOp uint16
	}{
		{"DataSource", func(c *Conn) (uint32, func(func(string, int)), func() error) {
			s := &DataSource{}
			c.Register(&s.Proxy, s)
			return s.ID(), func(f func(string, int)) { s.OnSend = f }, s.Destroy
		}, 1},
		{"PrimarySource", func(c *Conn) (uint32, func(func(string, int)), func() error) {
			s := &PrimarySource{}
			c.Register(&s.Proxy, s)
			return s.ID(), func(f func(string, int)) { s.OnSend = f }, s.Destroy
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			client := fileConn(t, fds[0])
			server := fileConn(t, fds[1])
			defer server.Close()
			c := NewConn(client).conn
			defer c.Close()

			srcID, setSend, destroy := tc.newSrc(c)
			setSend(func(string, int) { t.Error("send handled after destroy") })
			kb := &Keyboard{}
			c.Register(&kb.Proxy, kb)
			got := -2
			kb.OnKeymap = func(_ uint32, fd int, _ uint32) { got = fd }
			if err := destroy(); err != nil {
				t.Fatal(err)
			}

			// send("a", fd1) to the destroyed source, then
			// wl_keyboard.keymap(1, fd2, 4), with both fds in one message.
			var e Encoder
			e.String("a")
			batch := msg(srcID, tc.sendOp, e.buf)
			batch = append(batch, msg(kb.ID(), 0, order.AppendUint32(order.AppendUint32(nil, 1), 4))...)
			var p [2]int
			// Pipe, not Pipe2: this file builds on every unix, and
			// darwin has no pipe2.
			if err := syscall.Pipe(p[:]); err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(p[0])
			if err := syscall.SetNonblock(p[0], true); err != nil {
				t.Fatal(err)
			}
			km, err := os.CreateTemp(t.TempDir(), "km")
			if err != nil {
				t.Fatal(err)
			}
			defer km.Close()
			rights := syscall.UnixRights(p[1], int(km.Fd()))
			if _, _, err := server.WriteMsgUnix(batch, rights, nil); err != nil {
				t.Fatal(err)
			}
			syscall.Close(p[1])
			for got == -2 {
				if err := c.Dispatch(); err != nil {
					t.Fatal(err)
				}
			}
			defer syscall.Close(got)
			var a, b syscall.Stat_t
			if err := syscall.Fstat(got, &a); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Fstat(int(km.Fd()), &b); err != nil {
				t.Fatal(err)
			}
			if a.Dev != b.Dev || a.Ino != b.Ino {
				t.Error("the keymap event got the destroyed source's fd")
			}
			// The pipe's write end, sent to the source, was closed: the
			// read end sees end of file at once (EAGAIN if it were open).
			var one [1]byte
			if n, err := syscall.Read(p[0], one[:]); n != 0 || err != nil {
				t.Errorf("read from the source's pipe = %d, %v; want end of file", n, err)
			}
			if len(c.rfds) != 0 {
				t.Errorf("%d fds left unclaimed", len(c.rfds))
			}
		})
	}
}

// TestZombieWithoutFDs checks that events for a destroyed object without
// fd events are still dropped and take no fds that belong to others.
func TestZombieWithoutFDs(t *testing.T) {
	z := newZombie(5, &XdgSurface{})
	if z.fds != nil {
		t.Fatal("XdgSurface has no fd events")
	}
	c := &Conn{rfds: []int{-1}}
	d := Decoder{c: c}
	if err := z.Dispatch(0, &d); err != nil || d.Err != nil || len(c.rfds) != 1 {
		t.Fatalf("zombie took an fd: err=%v decErr=%v left=%d", err, d.Err, len(c.rfds))
	}
}
