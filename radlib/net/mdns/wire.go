package mdns

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
)

const (
	typeA      = 1
	typePTR    = 12
	typeTXT    = 16
	typeAAAA   = 28
	typeSRV    = 33
	typeANY    = 255
	classIN    = 1
	cacheFlush = 0x8000
	unicastQ   = 0x8000
	ttl        = 120
	// serviceTTL is the TTL of PTR, SRV and TXT records (RFC 6762 10:
	// 75 minutes for records not tied to a host address).
	serviceTTL = 4500
	// maxMessage bounds the messages this package writes (RFC 6762 17).
	maxMessage = 8972
	// maxPacket is what the package packs into one message: the UDP
	// payload of a 1500-byte IPv6 packet, so nothing relies on IP
	// fragmentation. Only a record that does not fit an otherwise
	// empty message makes it longer, up to maxMessage (RFC 6762 17).
	maxPacket = 1500 - 40 - 8
	// maxLegacy bounds a reply to a legacy unicast query: a plain DNS
	// resolver without EDNS reads 512 bytes (RFC 1035 4.2.1).
	maxLegacy = 512
	// legacyTTL caps the TTLs of a legacy unicast reply (RFC 6762 6.7).
	legacyTTL = 10
	// flagTC is the truncated bit in the second flags byte.
	flagTC = 0x02
)

// Hostile-input bounds.
const (
	maxQuestions = 64
	maxRecords   = 256
	maxTXT       = 64 // TXT strings kept per record
	maxAddrs     = 16 // addresses kept per resolved service
)

// question is one parsed question.
type question struct {
	name  string // lower-cased, escaped presentation form
	qtype uint16
	qu    bool
}

// Record sections.
const (
	sectAnswer = iota
	sectAuthority
	sectAdditional
)

// record is one parsed resource record. data points into the packet
// buffer; target and txt are copies.
type record struct {
	name    string // lower-cased, escaped presentation form
	rawName string // the same with the case kept
	rtype   uint16
	class   uint16 // without the cache-flush bit
	ttl     uint32
	sect    int
	data    []byte
	target  string // PTR and SRV target, case kept, escaped
	port    uint16 // SRV
	txt     []string
}

// message is the subset of DNS this package needs.
type message struct {
	id        uint16
	response  bool
	questions []question
	answers   []record // every section; see record.sect
}

var errMalformed = errors.New("mdns: malformed message")

func parse(b []byte) (*message, error) {
	if len(b) < 12 {
		return nil, errMalformed
	}
	m := &message{id: binary.BigEndian.Uint16(b), response: b[2]&0x80 != 0}
	qd := int(binary.BigEndian.Uint16(b[4:]))
	counts := [3]int{int(binary.BigEndian.Uint16(b[6:])), int(binary.BigEndian.Uint16(b[8:])), int(binary.BigEndian.Uint16(b[10:]))}
	if qd > maxQuestions || counts[0]+counts[1]+counts[2] > maxRecords {
		return nil, errMalformed
	}
	off := 12
	for i := 0; i < qd; i++ {
		raw, n, err := readName(b, off)
		if err != nil {
			return nil, err
		}
		off = n
		if off+4 > len(b) {
			return nil, errMalformed
		}
		cls := binary.BigEndian.Uint16(b[off+2:])
		m.questions = append(m.questions, question{asciiLower(raw), binary.BigEndian.Uint16(b[off:]), cls&unicastQ != 0})
		off += 4
	}
	for sect, an := range counts {
		for i := 0; i < an; i++ {
			raw, n, err := readName(b, off)
			if err != nil {
				return nil, err
			}
			off = n
			if off+10 > len(b) {
				return nil, errMalformed
			}
			r := record{
				name:    asciiLower(raw),
				rawName: raw,
				rtype:   binary.BigEndian.Uint16(b[off:]),
				class:   binary.BigEndian.Uint16(b[off+2:]) &^ cacheFlush,
				ttl:     binary.BigEndian.Uint32(b[off+4:]),
				sect:    sect,
			}
			rdlen := int(binary.BigEndian.Uint16(b[off+8:]))
			off += 10
			if off+rdlen > len(b) {
				return nil, errMalformed
			}
			r.data = b[off : off+rdlen]
			if err := r.decode(b, off); err != nil {
				return nil, err
			}
			m.answers = append(m.answers, r)
			off += rdlen
		}
	}
	return m, nil
}

// decode fills the typed fields of PTR, SRV and TXT records; off is where
// the rdata starts in the message b (names in rdata may be compressed).
func (r *record) decode(b []byte, off int) error {
	switch r.rtype {
	case typePTR:
		t, end, err := readName(b, off)
		if err != nil || end > off+len(r.data) {
			return errMalformed
		}
		r.target = t
	case typeSRV:
		if len(r.data) < 7 {
			return errMalformed
		}
		r.port = binary.BigEndian.Uint16(r.data[4:])
		t, end, err := readName(b, off+6)
		if err != nil || end > off+len(r.data) {
			return errMalformed
		}
		r.target = t
	case typeTXT:
		d := r.data
		for len(d) > 0 {
			l := int(d[0])
			if 1+l > len(d) {
				return errMalformed
			}
			if len(r.txt) < maxTXT && l > 0 {
				r.txt = append(r.txt, string(d[1:1+l]))
			}
			d = d[1+l:]
		}
	}
	return nil
}

// readName reads a possibly compressed name and returns it in escaped
// presentation form (labels joined by dots; a dot or backslash inside a
// label is escaped with a backslash), with the case kept and without the
// trailing dot.
func readName(b []byte, off int) (string, int, error) {
	var sb strings.Builder
	end := -1
	wire := 0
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
			return sb.String(), end, nil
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
			if off+1+l > len(b) || wire+l+1 > 255 {
				return "", 0, errMalformed
			}
			wire += l + 1
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.WriteString(escapeLabel(string(b[off+1 : off+1+l])))
			off += 1 + l
		}
	}
}

// escapeLabel escapes the dots and backslashes in one label.
func escapeLabel(l string) string {
	if !strings.ContainsAny(l, `.\`) {
		return l
	}
	var sb strings.Builder
	for i := 0; i < len(l); i++ {
		if l[i] == '.' || l[i] == '\\' {
			sb.WriteByte('\\')
		}
		sb.WriteByte(l[i])
	}
	return sb.String()
}

// splitName splits an escaped presentation name into its labels. Empty
// labels (a trailing dot) are dropped.
func splitName(name string) []string {
	var labels []string
	var cur []byte
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '\\' && i+1 < len(name):
			i++
			cur = append(cur, name[i])
		case c == '.':
			if len(cur) > 0 {
				labels = append(labels, string(cur))
			}
			cur = cur[:0]
		default:
			cur = append(cur, c)
		}
	}
	if len(cur) > 0 {
		labels = append(labels, string(cur))
	}
	return labels
}

func appendName(b []byte, name string) []byte {
	for _, label := range splitName(name) {
		if len(label) > 63 {
			continue
		}
		b = append(b, byte(len(label)))
		b = append(b, label...)
	}
	return append(b, 0)
}

// asciiLower lower-cases ASCII letters only: DNS names compare
// case-insensitively in ASCII (RFC 4343), and other bytes stay as they are.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func canonical(name string) string {
	return asciiLower(strings.TrimSuffix(name, "."))
}

// rr is a record to write.
type rr struct {
	name  string // escaped presentation form
	rtype uint16
	flush bool
	ttl   uint32
	rdata []byte
}

func (r rr) key() string {
	return asciiLower(r.name) + "\x00" + string([]byte{byte(r.rtype >> 8), byte(r.rtype)})
}

func appendRR(b []byte, r rr) []byte {
	b = appendName(b, r.name)
	b = binary.BigEndian.AppendUint16(b, r.rtype)
	cls := uint16(classIN)
	if r.flush {
		cls |= cacheFlush
	}
	b = binary.BigEndian.AppendUint16(b, cls)
	b = binary.BigEndian.AppendUint32(b, r.ttl)
	b = binary.BigEndian.AppendUint16(b, uint16(len(r.rdata)))
	return append(b, r.rdata...)
}

// buildMessage writes a message. Records that would push it past
// maxMessage are left out.
func buildMessage(id uint16, response bool, qs []question, sections ...[]rr) []byte {
	b, _ := buildLimited(maxMessage, id, response, qs, sections...)
	return b
}

// buildLimited writes a message of at most limit bytes and reports
// whether records were left out to keep it there.
func buildLimited(limit int, id uint16, response bool, qs []question, sections ...[]rr) (b []byte, cut bool) {
	b = make([]byte, 12, 512)
	binary.BigEndian.PutUint16(b, id)
	if response {
		b[2] = 0x84 // response, authoritative
	}
	binary.BigEndian.PutUint16(b[4:], uint16(len(qs)))
	for _, q := range qs {
		b = appendName(b, q.name)
		b = binary.BigEndian.AppendUint16(b, q.qtype)
		cls := uint16(classIN)
		if q.qu {
			cls |= unicastQ
		}
		b = binary.BigEndian.AppendUint16(b, cls)
	}
	for i, sect := range sections {
		if i > 2 {
			break
		}
		n := 0
		for _, r := range sect {
			nb := appendRR(b, r)
			if len(nb) > limit {
				cut = true
				continue
			}
			b = nb
			n++
		}
		binary.BigEndian.PutUint16(b[6+2*i:], uint16(n))
	}
	return b, cut
}

// buildPackets writes the questions and records as messages of at most
// maxPacket bytes each, so that nothing relies on IP fragmentation; a
// record too long for that goes in a message of its own, up to
// maxMessage. The questions go in the first message. For a query, every
// message but the last has the TC bit set, telling responders that more
// known answers follow (RFC 6762 7.2). The sections are answers,
// authority and additional records.
func buildPackets(id uint16, response bool, qs []question, sections ...[]rr) [][]byte {
	var out [][]byte
	var cur [3][]rr
	head := 12
	for _, q := range qs {
		head += len(appendName(nil, q.name)) + 4
	}
	size, empty := head, true
	flush := func() {
		if empty && len(out) > 0 {
			return
		}
		var mqs []question
		if len(out) == 0 {
			mqs = qs
		}
		out = append(out, buildMessage(id, response, mqs, cur[0], cur[1], cur[2]))
		cur = [3][]rr{}
		size, empty = 12, true
	}
	for i, sect := range sections {
		if i > 2 {
			break
		}
		for _, r := range sect {
			n := len(appendRR(nil, r))
			if size+n > maxPacket && !empty {
				flush()
			}
			if size+n > maxMessage {
				continue // too long even alone
			}
			cur[i] = append(cur[i], r)
			size += n
			empty = false
		}
	}
	if !empty || len(out) == 0 {
		flush()
	}
	if !response {
		for _, b := range out[:len(out)-1] {
			b[2] |= flagTC
		}
	}
	return out
}

func srvData(target string, port uint16) []byte {
	b := make([]byte, 6, 6+len(target)+2)
	binary.BigEndian.PutUint16(b[4:], port)
	return appendName(b, target)
}

// txtData encodes TXT strings; no strings is one empty string
// (RFC 6763 6.1).
func txtData(text []string) []byte {
	if len(text) == 0 {
		return []byte{0}
	}
	var b []byte
	for _, s := range text {
		b = append(b, byte(len(s)))
		b = append(b, s...)
	}
	return b
}

// sameRData reports whether a parsed record carries the same data as r,
// comparing names in rdata case-insensitively.
func sameRData(p record, r rr) bool {
	switch r.rtype {
	case typeSRV:
		return len(p.data) >= 6 && bytes.Equal(p.data[:6], r.rdata[:6]) && asciiLower(p.target) == asciiLower(targetOf(r))
	case typePTR:
		return asciiLower(p.target) == asciiLower(targetOf(r))
	}
	return bytes.Equal(p.data, r.rdata)
}

// targetOf decodes the name in the rdata of a PTR or SRV record built by
// this package.
func targetOf(r rr) string {
	d := r.rdata
	if r.rtype == typeSRV {
		if len(d) < 6 {
			return ""
		}
		d = d[6:]
	}
	n, _, _ := readName(d, 0)
	return n
}

// canonicalRData is a record's rdata with names uncompressed, for the
// probe tie-break of RFC 6762 8.2.
func canonicalRData(p record) []byte {
	switch p.rtype {
	case typeSRV:
		return srvDataFull(p.data[:6], p.target)
	case typePTR:
		return appendName(nil, p.target)
	}
	return p.data
}

func srvDataFull(head []byte, target string) []byte {
	return appendName(append([]byte(nil), head...), target)
}
