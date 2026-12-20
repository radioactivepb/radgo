// Package mdns implements the address part of Multicast DNS (RFC 6762):
// a Responder that answers A and AAAA queries for names it owns, and
// Resolve, which looks a ".local" name up on the local link.
//
// WebRTC uses this to hide host addresses behind random names
// (draft-ietf-mmusic-mdns-ice-candidates): an ICE agent registers
// "<uuid>.local" for its address and signals the name instead of the IP.
//
// The Responder shares UDP port 5353 with other mDNS software on the host
// (SO_REUSEADDR/SO_REUSEPORT). Service discovery (DNS-SD) is not part of
// this package yet.
//
// # Status
//
// Experimental: one of the WebRTC building blocks, parked before the
// stack was finished (there is no SCTP or peer connection yet), so the
// API may change when it is. Not yet checked against another mDNS
// implementation (Avahi, Bonjour).
package mdns

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Port is the mDNS port.
const Port = 5353

// Multicast group addresses.
var (
	GroupIPv4 = netip.MustParseAddrPort("224.0.0.251:5353")
	GroupIPv6 = netip.MustParseAddrPort("[ff02::fb]:5353")
)

const (
	typeA      = 1
	typeAAAA   = 28
	typeANY    = 255
	classIN    = 1
	cacheFlush = 0x8000
	unicastQ   = 0x8000
	ttl        = 120
)

// ErrNotFound is returned by Resolve when nobody answered before the
// context's deadline passed.
var ErrNotFound = errors.New("mdns: name not found")

// question is one parsed question.
type question struct {
	name  string
	qtype uint16
	qu    bool
}

type record struct {
	name  string
	rtype uint16
	data  []byte
}

// message is the subset of DNS this package needs.
type message struct {
	id        uint16
	response  bool
	questions []question
	answers   []record
}

var errMalformed = errors.New("mdns: malformed message")

func parse(b []byte) (*message, error) {
	if len(b) < 12 {
		return nil, errMalformed
	}
	m := &message{id: binary.BigEndian.Uint16(b), response: b[2]&0x80 != 0}
	qd := int(binary.BigEndian.Uint16(b[4:]))
	an := int(binary.BigEndian.Uint16(b[6:])) + int(binary.BigEndian.Uint16(b[8:])) + int(binary.BigEndian.Uint16(b[10:]))
	if qd > 64 || an > 256 {
		return nil, errMalformed
	}
	off := 12
	for i := 0; i < qd; i++ {
		name, n, err := readName(b, off)
		if err != nil {
			return nil, err
		}
		off = n
		if off+4 > len(b) {
			return nil, errMalformed
		}
		cls := binary.BigEndian.Uint16(b[off+2:])
		m.questions = append(m.questions, question{name, binary.BigEndian.Uint16(b[off:]), cls&unicastQ != 0})
		off += 4
	}
	for i := 0; i < an; i++ {
		name, n, err := readName(b, off)
		if err != nil {
			return nil, err
		}
		off = n
		if off+10 > len(b) {
			return nil, errMalformed
		}
		rt := binary.BigEndian.Uint16(b[off:])
		rdlen := int(binary.BigEndian.Uint16(b[off+8:]))
		off += 10
		if off+rdlen > len(b) {
			return nil, errMalformed
		}
		m.answers = append(m.answers, record{name, rt, b[off : off+rdlen]})
		off += rdlen
	}
	return m, nil
}

// readName reads a possibly compressed name and returns it lower-cased
// without the trailing dot.
func readName(b []byte, off int) (string, int, error) {
	var sb strings.Builder
	end := -1
	for jumps := 0; ; {
		if off >= len(b) {
			return "", 0, errMalformed
		}
		l := int(b[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.ToLower(sb.String()), end, nil
		case l&0xc0 == 0xc0:
			if off+1 >= len(b) || jumps > 16 {
				return "", 0, errMalformed
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(b[off:]) & 0x3fff)
			jumps++
		case l&0xc0 != 0:
			return "", 0, errMalformed
		default:
			if off+1+l > len(b) || sb.Len()+l > 255 {
				return "", 0, errMalformed
			}
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.Write(b[off+1 : off+1+l])
			off += 1 + l
		}
	}
}

func appendName(b []byte, name string) []byte {
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		b = append(b, byte(len(label)))
		b = append(b, label...)
	}
	return append(b, 0)
}

func canonical(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

// listenMulticast joins the mDNS group on every multicast-capable
// interface and returns the socket.
func listenMulticast(v6 bool) (*net.UDPConn, error) {
	network, group := "udp4", GroupIPv4
	if v6 {
		network, group = "udp6", GroupIPv6
	}
	lc := net.ListenConfig{Control: reuseControl}
	pc, err := lc.ListenPacket(context.Background(), network, net.JoinHostPort(anyAddr(v6), "5353"))
	if err != nil {
		return nil, err
	}
	c := pc.(*net.UDPConn)
	ifs, _ := net.Interfaces()
	joined := 0
	for i := range ifs {
		ifi := &ifs[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if joinGroup(c, ifi, group.Addr(), v6) == nil {
			joined++
		}
	}
	if joined == 0 {
		c.Close()
		return nil, errors.New("mdns: could not join the multicast group on any interface")
	}
	return c, nil
}

func anyAddr(v6 bool) string {
	if v6 {
		return "::"
	}
	return "0.0.0.0"
}

// Responder answers A/AAAA queries for registered names.
type Responder struct {
	mu    sync.Mutex
	names map[string][]netip.Addr
	conns []*net.UDPConn
	wg    sync.WaitGroup
}

// NewResponder starts a responder on the IPv4 and (when available) IPv6
// groups. It fails only when neither family works.
func NewResponder() (*Responder, error) {
	r := &Responder{names: make(map[string][]netip.Addr)}
	var firstErr error
	for _, v6 := range []bool{false, true} {
		c, err := listenMulticast(v6)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		r.conns = append(r.conns, c)
		r.wg.Add(1)
		go r.serve(c, v6)
	}
	if len(r.conns) == 0 {
		return nil, firstErr
	}
	return r, nil
}

// Register makes the responder answer for name (for example
// "1f2e3d4c-....local") with addrs, and announces it once.
func (r *Responder) Register(name string, addrs ...netip.Addr) {
	name = canonical(name)
	r.mu.Lock()
	r.names[name] = append([]netip.Addr(nil), addrs...)
	r.mu.Unlock()
	for _, c := range r.conns {
		v6 := c.LocalAddr().(*net.UDPAddr).IP.To4() == nil
		if b := r.answer(0, []question{{name: name, qtype: typeANY}}); b != nil {
			c.WriteToUDPAddrPort(b, group(v6))
		}
	}
}

// Unregister stops answering for name.
func (r *Responder) Unregister(name string) {
	r.mu.Lock()
	delete(r.names, canonical(name))
	r.mu.Unlock()
}

func group(v6 bool) netip.AddrPort {
	if v6 {
		return GroupIPv6
	}
	return GroupIPv4
}

// answer builds a response to qs, or nil if none of them are ours.
func (r *Responder) answer(id uint16, qs []question) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := make([]byte, 12, 512)
	binary.BigEndian.PutUint16(b, id)
	b[2] = 0x84 // response, authoritative
	n := 0
	for _, q := range qs {
		addrs, ok := r.names[q.name]
		if !ok {
			continue
		}
		for _, a := range addrs {
			rt := uint16(typeA)
			if a.Is6() && !a.Is4In6() {
				rt = typeAAAA
			}
			if q.qtype != typeANY && q.qtype != rt {
				continue
			}
			b = appendName(b, q.name)
			b = binary.BigEndian.AppendUint16(b, rt)
			b = binary.BigEndian.AppendUint16(b, classIN|cacheFlush)
			b = binary.BigEndian.AppendUint32(b, ttl)
			if rt == typeA {
				a4 := a.Unmap().As4()
				b = binary.BigEndian.AppendUint16(b, 4)
				b = append(b, a4[:]...)
			} else {
				a16 := a.As16()
				b = binary.BigEndian.AppendUint16(b, 16)
				b = append(b, a16[:]...)
			}
			n++
		}
	}
	if n == 0 {
		return nil
	}
	binary.BigEndian.PutUint16(b[6:], uint16(n))
	return b
}

func (r *Responder) serve(c *net.UDPConn, v6 bool) {
	defer r.wg.Done()
	buf := make([]byte, 9000)
	for {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		m, err := parse(buf[:n])
		if err != nil || m.response || len(m.questions) == 0 {
			continue
		}
		legacy := from.Port() != Port
		id := uint16(0)
		if legacy {
			id = m.id
		}
		resp := r.answer(id, m.questions)
		if resp == nil {
			continue
		}
		if legacy {
			// RFC 6762 6.7: one-shot queriers get a unicast reply that
			// repeats the question.
			resp = withQuestions(resp, m.questions)
			c.WriteToUDPAddrPort(resp, from)
			continue
		}
		qu := false
		for _, q := range m.questions {
			qu = qu || q.qu
		}
		if qu {
			c.WriteToUDPAddrPort(resp, from)
		} else {
			c.WriteToUDPAddrPort(resp, group(v6))
		}
	}
}

func withQuestions(resp []byte, qs []question) []byte {
	out := append([]byte(nil), resp[:12]...)
	binary.BigEndian.PutUint16(out[4:], uint16(len(qs)))
	for _, q := range qs {
		out = appendName(out, q.name)
		out = binary.BigEndian.AppendUint16(out, q.qtype)
		out = binary.BigEndian.AppendUint16(out, classIN)
	}
	return append(out, resp[12:]...)
}

// Close stops the responder.
func (r *Responder) Close() error {
	for _, c := range r.conns {
		c.Close()
	}
	r.wg.Wait()
	return nil
}

// Resolve looks up a ".local" name with a multicast ANY query sent on IPv4
// and IPv6, and returns the first A or AAAA address that answers. It resends
// the query every second until an answer arrives or ctx is done, so give ctx
// a deadline: without one Resolve waits forever. If the deadline passes, it
// returns ErrNotFound; if ctx is cancelled, it returns ctx.Err(). The name
// is compared case-insensitively and a trailing dot is ignored. The package
// does not check that the name ends in ".local".
func Resolve(ctx context.Context, name string) (netip.Addr, error) {
	name = canonical(name)
	found := make(chan netip.Addr, 1)
	var conns []*net.UDPConn
	for _, v6 := range []bool{false, true} {
		network := "udp4"
		if v6 {
			network = "udp6"
		}
		c, err := net.ListenUDP(network, nil)
		if err != nil {
			continue
		}
		conns = append(conns, c)
		go func(c *net.UDPConn) {
			buf := make([]byte, 9000)
			for {
				n, _, err := c.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				m, err := parse(buf[:n])
				if err != nil || !m.response {
					continue
				}
				for _, rr := range m.answers {
					if rr.name != name {
						continue
					}
					var a netip.Addr
					switch {
					case rr.rtype == typeA && len(rr.data) == 4:
						a = netip.AddrFrom4([4]byte(rr.data))
					case rr.rtype == typeAAAA && len(rr.data) == 16:
						a = netip.AddrFrom16([16]byte(rr.data))
					default:
						continue
					}
					select {
					case found <- a:
					default:
					}
					return
				}
			}
		}(c)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	if len(conns) == 0 {
		return netip.Addr{}, errors.New("mdns: no usable socket")
	}
	q := make([]byte, 12, 64)
	q = appendName(q, name)
	q = binary.BigEndian.AppendUint16(q, typeANY)
	q = binary.BigEndian.AppendUint16(q, classIN)
	binary.BigEndian.PutUint16(q[4:], 1)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		for _, c := range conns {
			v6 := c.LocalAddr().(*net.UDPAddr).IP.To4() == nil
			c.WriteToUDPAddrPort(q, group(v6))
		}
		select {
		case a := <-found:
			return a, nil
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return netip.Addr{}, ErrNotFound
			}
			return netip.Addr{}, ctx.Err()
		case <-t.C:
		}
	}
}
