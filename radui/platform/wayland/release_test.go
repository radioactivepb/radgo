//go:build unix

package wayland

import (
	"syscall"
	"testing"
)

// Release methods zombify the object: an event already on its way is
// dropped instead of reaching the handler.
func TestReleaseDropsLateEvents(t *testing.T) {
	cases := []struct {
		name string
		mk   func(c *Conn) (id uint32, release func() error, hook func(*bool))
		op   uint16
		body []uint32
	}{
		{"Keyboard", func(c *Conn) (uint32, func() error, func(*bool)) {
			k := &Keyboard{}
			c.Register(&k.Proxy, k)
			k.ver = 3
			return k.ID(), k.Release, func(r *bool) { k.OnKey = func(_, _, _, _ uint32) { *r = true } }
		}, 3, []uint32{1, 2, 30, 1}},
		{"Pointer", func(c *Conn) (uint32, func() error, func(*bool)) {
			p := &Pointer{}
			c.Register(&p.Proxy, p)
			p.ver = 3
			return p.ID(), p.Release, func(r *bool) { p.OnLeave = func(_, _ uint32) { *r = true } }
		}, 1, []uint32{1, 2}},
		{"Seat", func(c *Conn) (uint32, func() error, func(*bool)) {
			s := &Seat{}
			c.Register(&s.Proxy, s)
			s.ver = 5
			return s.ID(), s.Release, func(r *bool) { s.OnCapabilities = func(uint32) { *r = true } }
		}, 0, []uint32{3}},
		{"Output", func(c *Conn) (uint32, func() error, func(*bool)) {
			o := &Output{}
			c.Register(&o.Proxy, o)
			o.ver = 3
			return o.ID(), o.Release, func(r *bool) { o.OnDone = func() { *r = true } }
		}, 2, nil},
		{"DataDevice", func(c *Conn) (uint32, func() error, func(*bool)) {
			d := &DataDevice{}
			c.Register(&d.Proxy, d)
			d.ver = 2
			return d.ID(), d.Release, func(r *bool) { d.OnSelection = func(*DataOffer) { *r = true } }
		}, 5, []uint32{0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fds, _ := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
			client, server := fileConn(t, fds[0]), fileConn(t, fds[1])
			defer server.Close()
			c := NewConn(client).conn
			defer c.Close()
			id, release, hook := tc.mk(c)
			ran := false
			hook(&ran)
			if err := release(); err != nil {
				t.Fatal(err)
			}
			if _, ok := c.objects[id].(zombie); !ok {
				t.Fatalf("object is %T after Release, want a zombie", c.objects[id])
			}
			var b []byte
			for _, v := range tc.body {
				b = order.AppendUint32(b, v)
			}
			if _, err := server.Write(msg(id, tc.op, b)); err != nil {
				t.Fatal(err)
			}
			if err := c.Dispatch(); err != nil {
				t.Fatal(err)
			}
			if ran {
				t.Error("handler ran for an event after Release")
			}
		})
	}
}
