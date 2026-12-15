// Package dnsmsg builds DNS queries and parses answers in the RFC 1035
// wire format, enough for a stub resolver such as DNS-over-HTTPS (RFC 8484).
//
// # Quick start
//
//	q, err := dnsmsg.Query(0x1234, "example.com", dnsmsg.TypeA)
//	if err != nil {
//		panic(err)
//	}
//	// send q over DoH (RFC 8484) or UDP, then parse the reply:
//	m, err := dnsmsg.Parse(reply)
//	fmt.Println(m.Addresses("example.com"))
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package dnsmsg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
)

// Record types.
const (
	TypeA     uint16 = 1
	TypeNS    uint16 = 2
	TypeCNAME uint16 = 5
	TypeSOA   uint16 = 6
	TypeTXT   uint16 = 16
	TypeAAAA  uint16 = 28
	TypeOPT   uint16 = 41
	TypeSVCB  uint16 = 64
	TypeHTTPS uint16 = 65
)

// RCodes.
const (
	RCodeSuccess  = 0
	RCodeFormErr  = 1
	RCodeServFail = 2
	RCodeNXDomain = 3
	RCodeRefused  = 5
)

var errShort = errors.New("dnsmsg: message too short")

// Query builds a recursive query for name and qtype.
func Query(id uint16, name string, qtype uint16) ([]byte, error) {
	b := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(b[0:], id)
	b[2] = 0x01 // RD
	binary.BigEndian.PutUint16(b[4:], 1)
	b, err := appendName(b, name)
	if err != nil {
		return nil, err
	}
	b = binary.BigEndian.AppendUint16(b, qtype)
	return binary.BigEndian.AppendUint16(b, 1), nil // class IN
}

func appendName(b []byte, name string) ([]byte, error) {
	name = strings.TrimSuffix(name, ".")
	if len(name) > 253 {
		return nil, errors.New("dnsmsg: name too long")
	}
	if name != "" {
		for _, l := range strings.Split(name, ".") {
			if len(l) == 0 || len(l) > 63 {
				return nil, fmt.Errorf("dnsmsg: bad label in %q", name)
			}
			b = append(b, byte(len(l)))
			b = append(b, l...)
		}
	}
	return append(b, 0), nil
}

// RR is a resource record from the answer section.
type RR struct {
	Name  string
	Type  uint16
	Class uint16
	TTL   uint32
	Data  []byte
	IP    net.IP // A and AAAA
	CNAME string // CNAME
	SVCB  *SVCB  // SVCB and HTTPS
	TXT   []string
}

// Message is a parsed response.
type Message struct {
	ID       uint16
	Response bool
	Truncate bool
	RCode    int
	Question string
	QType    uint16
	Answers  []RR
	// NegativeTTL is the SOA minimum (capped by the SOA record's TTL) from
	// the authority section, for caching NXDOMAIN and empty answers
	// (RFC 2308). Zero when there is no SOA.
	NegativeTTL uint32
}

// Parse decodes a DNS message.
func Parse(b []byte) (*Message, error) {
	if len(b) < 12 {
		return nil, errShort
	}
	m := &Message{ID: binary.BigEndian.Uint16(b), Response: b[2]&0x80 != 0, Truncate: b[2]&0x02 != 0, RCode: int(b[3] & 0x0f)}
	qd, an := int(binary.BigEndian.Uint16(b[4:])), int(binary.BigEndian.Uint16(b[6:]))
	off := 12
	for i := 0; i < qd; i++ {
		name, n, err := readName(b, off)
		if err != nil {
			return nil, err
		}
		off = n
		if off+4 > len(b) {
			return nil, errShort
		}
		if i == 0 {
			m.Question, m.QType = name, binary.BigEndian.Uint16(b[off:])
		}
		off += 4
	}
	for i := 0; i < an; i++ {
		name, n, err := readName(b, off)
		if err != nil {
			return nil, err
		}
		off = n
		if off+10 > len(b) {
			return nil, errShort
		}
		rr := RR{Name: name, Type: binary.BigEndian.Uint16(b[off:]), Class: binary.BigEndian.Uint16(b[off+2:]), TTL: binary.BigEndian.Uint32(b[off+4:])}
		rdlen := int(binary.BigEndian.Uint16(b[off+8:]))
		off += 10
		if off+rdlen > len(b) {
			return nil, errShort
		}
		rr.Data = b[off : off+rdlen]
		switch rr.Type {
		case TypeA:
			if rdlen == 4 {
				rr.IP = net.IP(append([]byte(nil), rr.Data...))
			}
		case TypeAAAA:
			if rdlen == 16 {
				rr.IP = net.IP(append([]byte(nil), rr.Data...))
			}
		case TypeCNAME:
			if rr.CNAME, _, err = readName(b, off); err != nil {
				return nil, err
			}
		case TypeSVCB, TypeHTTPS:
			if rr.SVCB, err = parseSVCB(b, off, rdlen); err != nil {
				return nil, err
			}
		case TypeTXT:
			for p := rr.Data; len(p) > 0; {
				l := int(p[0])
				if 1+l > len(p) {
					return nil, errShort
				}
				rr.TXT = append(rr.TXT, string(p[1:1+l]))
				p = p[1+l:]
			}
		}
		off += rdlen
		m.Answers = append(m.Answers, rr)
	}
	ns := int(binary.BigEndian.Uint16(b[8:]))
	for i := 0; i < ns; i++ {
		_, n, err := readName(b, off)
		if err != nil {
			return m, nil // the answer is usable without the authority section
		}
		off = n
		if off+10 > len(b) {
			return m, nil
		}
		typ := binary.BigEndian.Uint16(b[off:])
		ttl := binary.BigEndian.Uint32(b[off+4:])
		rdlen := int(binary.BigEndian.Uint16(b[off+8:]))
		off += 10
		if off+rdlen > len(b) {
			return m, nil
		}
		if typ == TypeSOA {
			// MNAME, RNAME, then SERIAL REFRESH RETRY EXPIRE MINIMUM.
			_, p, err := readName(b, off)
			if err == nil {
				_, p, err = readName(b, p)
			}
			if err == nil && p+20 <= off+rdlen {
				min := binary.BigEndian.Uint32(b[p+16:])
				m.NegativeTTL = min
				if ttl < min {
					m.NegativeTTL = ttl
				}
			}
		}
		off += rdlen
	}
	return m, nil
}

// SVCB is the data of an SVCB or HTTPS record (RFC 9460).
type SVCB struct {
	Priority      uint16 // 0 means alias mode
	Target        string // "" (written ".") means the owner name
	ALPN          []string
	NoDefaultALPN bool
	Port          uint16 // 0 when absent
	IPv4Hint      []net.IP
	IPv6Hint      []net.IP
	ECH           []byte // ECHConfigList, for crypto/tls EncryptedClientHelloConfigList
	// Params holds every parameter by key, raw, including the ones above.
	Params map[uint16][]byte
}

// SVCB parameter keys.
const (
	SvcMandatory     = 0
	SvcALPN          = 1
	SvcNoDefaultALPN = 2
	SvcPort          = 3
	SvcIPv4Hint      = 4
	SvcECH           = 5
	SvcIPv6Hint      = 6
)

func parseSVCB(b []byte, off, rdlen int) (*SVCB, error) {
	end := off + rdlen
	if rdlen < 3 {
		return nil, errShort
	}
	s := &SVCB{Priority: binary.BigEndian.Uint16(b[off:]), Params: map[uint16][]byte{}}
	// TargetName is not compressed (RFC 9460 2.2), but readName copes.
	target, p, err := readName(b[:end], off+2)
	if err != nil {
		return nil, err
	}
	s.Target = target
	last := -1
	for p < end {
		if p+4 > end {
			return nil, errShort
		}
		key := binary.BigEndian.Uint16(b[p:])
		l := int(binary.BigEndian.Uint16(b[p+2:]))
		p += 4
		if p+l > end {
			return nil, errShort
		}
		if int(key) <= last {
			return nil, errors.New("dnsmsg: SVCB keys out of order")
		}
		last = int(key)
		v := append([]byte(nil), b[p:p+l]...)
		p += l
		s.Params[key] = v
		switch key {
		case SvcALPN:
			for q := v; len(q) > 0; {
				n := int(q[0])
				if n == 0 || 1+n > len(q) {
					return nil, errors.New("dnsmsg: bad SVCB alpn")
				}
				s.ALPN = append(s.ALPN, string(q[1:1+n]))
				q = q[1+n:]
			}
		case SvcNoDefaultALPN:
			s.NoDefaultALPN = true
		case SvcPort:
			if len(v) != 2 {
				return nil, errors.New("dnsmsg: bad SVCB port")
			}
			s.Port = binary.BigEndian.Uint16(v)
		case SvcIPv4Hint:
			if len(v) == 0 || len(v)%4 != 0 {
				return nil, errors.New("dnsmsg: bad SVCB ipv4hint")
			}
			for i := 0; i < len(v); i += 4 {
				s.IPv4Hint = append(s.IPv4Hint, net.IP(v[i:i+4]))
			}
		case SvcIPv6Hint:
			if len(v) == 0 || len(v)%16 != 0 {
				return nil, errors.New("dnsmsg: bad SVCB ipv6hint")
			}
			for i := 0; i < len(v); i += 16 {
				s.IPv6Hint = append(s.IPv6Hint, net.IP(v[i:i+16]))
			}
		case SvcECH:
			s.ECH = v
		}
	}
	return s, nil
}

// QueryEDNS builds a recursive query with an EDNS(0) OPT record
// advertising udpSize, padded (RFC 7830) to a multiple of padBlock bytes
// when padBlock > 0. RFC 8467 recommends 128 for queries over encrypted
// transports such as DNS-over-HTTPS. It returns an error if the padded
// query would exceed 65535 bytes, the largest DNS message.
func QueryEDNS(id uint16, name string, qtype uint16, udpSize uint16, padBlock int) ([]byte, error) {
	b, err := Query(id, name, qtype)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(b[10:], 1) // ARCOUNT
	b = append(b, 0)                      // root name
	b = binary.BigEndian.AppendUint16(b, TypeOPT)
	b = binary.BigEndian.AppendUint16(b, udpSize)
	b = binary.BigEndian.AppendUint32(b, 0) // extended rcode, version, flags
	if padBlock <= 0 {
		return binary.BigEndian.AppendUint16(b, 0), nil
	}
	// RDLEN, then option 12 (padding) with its 4-byte header.
	base := len(b) + 2 + 4
	pad := (padBlock - base%padBlock) % padBlock
	if base+pad > 0xffff {
		return nil, errors.New("dnsmsg: padBlock too large: padded query exceeds 65535 bytes")
	}
	b = binary.BigEndian.AppendUint16(b, uint16(4+pad))
	b = binary.BigEndian.AppendUint16(b, 12)
	b = binary.BigEndian.AppendUint16(b, uint16(pad))
	return append(b, make([]byte, pad)...), nil
}

// readName reads a possibly compressed name at off and returns it with
// the offset just past it.
func readName(b []byte, off int) (string, int, error) {
	var labels []string
	end := -1
	total := 0
	for jumps := 0; ; {
		if off >= len(b) {
			return "", 0, errShort
		}
		l := int(b[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(labels, "."), end, nil
		case l&0xc0 == 0xc0:
			if off+1 >= len(b) {
				return "", 0, errShort
			}
			if end < 0 {
				end = off + 2
			}
			jumps++
			if jumps > 64 {
				return "", 0, errors.New("dnsmsg: compression loop")
			}
			off = int(binary.BigEndian.Uint16(b[off:]) & 0x3fff)
		case l&0xc0 != 0:
			return "", 0, errors.New("dnsmsg: bad label type")
		default:
			if off+1+l > len(b) {
				return "", 0, errShort
			}
			// RFC 1035 2.3.4: a name is at most 255 octets on the wire.
			// Without this, pointer chains could expand a small message
			// into megabytes per name.
			if total += l + 1; total > 254 {
				return "", 0, errors.New("dnsmsg: name too long")
			}
			labels = append(labels, string(b[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// Addresses follows the CNAME chain from name and returns the A or AAAA
// addresses it ends at.
func (m *Message) Addresses(name string) []net.IP {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	for hops := 0; hops < 16; hops++ {
		var ips []net.IP
		next := ""
		for _, rr := range m.Answers {
			if !strings.EqualFold(strings.TrimSuffix(rr.Name, "."), name) {
				continue
			}
			switch {
			case rr.IP != nil:
				ips = append(ips, rr.IP)
			case rr.Type == TypeCNAME:
				next = strings.ToLower(rr.CNAME)
			}
		}
		if len(ips) > 0 || next == "" {
			return ips
		}
		name = next
	}
	return nil
}
