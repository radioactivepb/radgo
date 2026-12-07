// Package dnsmsg builds DNS queries and parses answers in the RFC 1035
// wire format, enough for a stub resolver such as DNS-over-HTTPS (RFC 8484).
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
	TypeCNAME uint16 = 5
	TypeAAAA  uint16 = 28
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
		}
		off += rdlen
		m.Answers = append(m.Answers, rr)
	}
	return m, nil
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
