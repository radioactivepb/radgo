package dnsmsg

import (
	"bytes"
	"encoding/binary"
	"net"
	"reflect"
	"strings"
	"testing"
)

// cvQuestion is the question section "x.test A IN"; a record name of
// {0xc0, 0x0c} points back at it.
var cvQuestion = []byte{1, 'x', 4, 't', 'e', 's', 't', 0, 0, 1, 0, 1}

// cvRR builds one record whose name points at the question.
func cvRR(typ uint16, ttl uint32, rdata []byte) []byte {
	b := []byte{0xc0, 0x0c}
	b = binary.BigEndian.AppendUint16(b, typ)
	b = binary.BigEndian.AppendUint16(b, 1)
	b = binary.BigEndian.AppendUint32(b, ttl)
	b = binary.BigEndian.AppendUint16(b, uint16(len(rdata)))
	return append(b, rdata...)
}

// cvMsg builds a response with the given flag bytes and sections.
func cvMsg(flags2, flags3 byte, answers, authority [][]byte) []byte {
	b := make([]byte, 12)
	b[0], b[1] = 0xab, 0xcd
	b[2], b[3] = flags2, flags3
	binary.BigEndian.PutUint16(b[4:], 1)
	binary.BigEndian.PutUint16(b[6:], uint16(len(answers)))
	binary.BigEndian.PutUint16(b[8:], uint16(len(authority)))
	b = append(b, cvQuestion...)
	for _, r := range answers {
		b = append(b, r...)
	}
	for _, r := range authority {
		b = append(b, r...)
	}
	return b
}

func TestParseHeaderAndRecords(t *testing.T) {
	txt := []byte{3, 'a', 'b', 'c', 0, 2, 'h', 'i'}
	v6 := net.ParseIP("2001:db8::1")
	m, err := Parse(cvMsg(0x82, 0x03, [][]byte{
		cvRR(TypeA, 60, []byte{192, 0, 2, 1}),
		cvRR(TypeAAAA, 61, v6.To16()),
		cvRR(TypeTXT, 62, txt),
		cvRR(TypeA, 63, []byte{1, 2, 3}),    // wrong length: no IP
		cvRR(TypeAAAA, 64, []byte{1, 2, 3}), // wrong length: no IP
		cvRR(99, 65, []byte{9}),             // unknown type: Data only
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != 0xabcd || !m.Response || !m.Truncate || m.RCode != 3 || m.Question != "x.test" || m.QType != TypeA {
		t.Errorf("header: %+v", m)
	}
	if len(m.Answers) != 6 {
		t.Fatalf("%d answers", len(m.Answers))
	}
	a := m.Answers
	if a[0].Name != "x.test" || !a[0].IP.Equal(net.IPv4(192, 0, 2, 1)) || a[0].TTL != 60 || a[0].Class != 1 {
		t.Errorf("A: %+v", a[0])
	}
	if !a[1].IP.Equal(v6) {
		t.Errorf("AAAA: %+v", a[1])
	}
	if want := []string{"abc", "", "hi"}; !reflect.DeepEqual(a[2].TXT, want) {
		t.Errorf("TXT %q, want %q", a[2].TXT, want)
	}
	if a[3].IP != nil || a[4].IP != nil {
		t.Errorf("wrong-length address parsed: %v %v", a[3].IP, a[4].IP)
	}
	if a[5].Type != 99 || !bytes.Equal(a[5].Data, []byte{9}) {
		t.Errorf("unknown type: %+v", a[5])
	}
	// The parsed IP must not alias the message buffer.
	buf := cvMsg(0x80, 0, [][]byte{cvRR(TypeA, 1, []byte{10, 0, 0, 1})}, nil)
	m, err = Parse(buf)
	if err != nil {
		t.Fatal(err)
	}
	for i := range buf {
		buf[i] = 0
	}
	if !m.Answers[0].IP.Equal(net.IPv4(10, 0, 0, 1)) {
		t.Errorf("IP aliases the input: %v", m.Answers[0].IP)
	}
}

func TestParseErrors(t *testing.T) {
	good := cvMsg(0x80, 0, [][]byte{cvRR(TypeTXT, 1, []byte{2, 'h', 'i'})}, nil)
	for _, c := range []struct {
		name string
		msg  []byte
	}{
		{"empty", nil},
		{"short header", good[:11]},
		{"question name cut", good[:14]},
		{"question fields cut", good[:12+len(cvQuestion)-1]},
		{"record header cut", good[:12+len(cvQuestion)+2+9]},
		{"rdata cut", good[:len(good)-1]},
		{"txt string overruns rdata", cvMsg(0x80, 0, [][]byte{cvRR(TypeTXT, 1, []byte{5, 'h', 'i'})}, nil)},
		{"cname name cut", cvMsg(0x80, 0, [][]byte{cvRR(TypeCNAME, 1, []byte{3, 'a'})}, nil)},
		{"svcb too short", cvMsg(0x80, 0, [][]byte{cvRR(TypeHTTPS, 1, []byte{0, 1})}, nil)},
	} {
		if m, err := Parse(c.msg); err == nil {
			t.Errorf("%s: parsed without error: %+v", c.name, m)
		}
	}
}

func TestParseNegativeTTL(t *testing.T) {
	// SOA rdata: MNAME "ns", RNAME "h", then serial, refresh, retry,
	// expire, minimum.
	soa := func(min uint32) []byte {
		b := []byte{2, 'n', 's', 0, 1, 'h', 0}
		for _, v := range []uint32{1, 2, 3, 4, min} {
			b = binary.BigEndian.AppendUint32(b, v)
		}
		return b
	}
	for _, c := range []struct {
		name string
		auth [][]byte
		want uint32
	}{
		{"minimum below ttl", [][]byte{cvRR(TypeSOA, 300, soa(30))}, 30},
		{"ttl below minimum", [][]byte{cvRR(TypeSOA, 20, soa(30))}, 20},
		{"no soa", [][]byte{cvRR(TypeNS, 300, []byte{0})}, 0},
		{"soa after other record", [][]byte{cvRR(TypeNS, 300, []byte{0}), cvRR(TypeSOA, 300, soa(7))}, 7},
		{"soa rdata too short", [][]byte{cvRR(TypeSOA, 300, soa(30)[:10])}, 0},
	} {
		m, err := Parse(cvMsg(0x80, 3, nil, c.auth))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if m.NegativeTTL != c.want {
			t.Errorf("%s: NegativeTTL %d, want %d", c.name, m.NegativeTTL, c.want)
		}
	}
	// A damaged authority section never discards the answer.
	good := cvMsg(0x80, 0, [][]byte{cvRR(TypeA, 1, []byte{1, 2, 3, 4})}, [][]byte{cvRR(TypeSOA, 300, []byte{1})})
	for _, cut := range []int{1, 5, 11} {
		m, err := Parse(good[:len(good)-cut])
		if err != nil || len(m.Answers) != 1 {
			t.Errorf("cut %d: %v, %+v", cut, err, m)
		}
	}
}

func TestParseSVCB(t *testing.T) {
	param := func(key uint16, v ...byte) []byte {
		b := binary.BigEndian.AppendUint16(nil, key)
		b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
		return append(b, v...)
	}
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	target := []byte{3, 'c', 'd', 'n', 0}
	head := func(prio uint16, tgt []byte) []byte { return append(binary.BigEndian.AppendUint16(nil, prio), tgt...) }

	rdata := cat(head(1, target),
		param(SvcALPN, 2, 'h', '2', 2, 'h', '3'),
		param(SvcNoDefaultALPN),
		param(SvcPort, 0x01, 0xbb),
		param(SvcIPv4Hint, 192, 0, 2, 1, 192, 0, 2, 2),
		param(SvcECH, 7, 8, 9),
		param(SvcIPv6Hint, net.ParseIP("2001:db8::1").To16()...),
	)
	m, err := Parse(cvMsg(0x80, 0, [][]byte{cvRR(TypeHTTPS, 300, rdata)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	s := m.Answers[0].SVCB
	if s == nil {
		t.Fatal("no SVCB")
	}
	if s.Priority != 1 || s.Target != "cdn" || !s.NoDefaultALPN || s.Port != 443 {
		t.Errorf("scalars: %+v", s)
	}
	if !reflect.DeepEqual(s.ALPN, []string{"h2", "h3"}) {
		t.Errorf("ALPN %q", s.ALPN)
	}
	if len(s.IPv4Hint) != 2 || !s.IPv4Hint[1].Equal(net.IPv4(192, 0, 2, 2)) {
		t.Errorf("IPv4Hint %v", s.IPv4Hint)
	}
	if len(s.IPv6Hint) != 1 || !s.IPv6Hint[0].Equal(net.ParseIP("2001:db8::1")) {
		t.Errorf("IPv6Hint %v", s.IPv6Hint)
	}
	if !bytes.Equal(s.ECH, []byte{7, 8, 9}) || len(s.Params) != 6 {
		t.Errorf("ECH %v, Params %v", s.ECH, s.Params)
	}

	// Alias mode with the root as target (the owner name).
	m, err = Parse(cvMsg(0x80, 0, [][]byte{cvRR(TypeSVCB, 1, head(0, []byte{0}))}, nil))
	if err != nil || m.Answers[0].SVCB.Priority != 0 || m.Answers[0].SVCB.Target != "" {
		t.Errorf("alias: %v, %+v", err, m)
	}

	for _, c := range []struct {
		name  string
		rdata []byte
	}{
		{"param header cut", cat(head(1, target), []byte{0, 1, 0})},
		{"param value cut", cat(head(1, target), []byte{0, 1, 0, 5, 2})},
		{"alpn empty string", cat(head(1, target), param(SvcALPN, 0))},
		{"alpn overrun", cat(head(1, target), param(SvcALPN, 5, 'h'))},
		{"port length", cat(head(1, target), param(SvcPort, 1))},
		{"ipv4hint empty", cat(head(1, target), param(SvcIPv4Hint))},
		{"ipv4hint length", cat(head(1, target), param(SvcIPv4Hint, 1, 2, 3))},
		{"ipv6hint empty", cat(head(1, target), param(SvcIPv6Hint))},
		{"ipv6hint length", cat(head(1, target), param(SvcIPv6Hint, make([]byte, 15)...))},
		{"duplicate key", cat(head(1, target), param(SvcPort, 0, 1), param(SvcPort, 0, 2))},
		{"target cut", head(1, []byte{3, 'c'})},
	} {
		if _, err := Parse(cvMsg(0x80, 0, [][]byte{cvRR(TypeHTTPS, 1, c.rdata)}, nil)); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestQueryErrors(t *testing.T) {
	long := strings.Repeat("a", 64)
	for _, name := range []string{long + ".test", "a..b", strings.Repeat("abcdefghi.", 26)} {
		if _, err := Query(1, name, TypeA); err == nil {
			t.Errorf("Query(%.20q) accepted", name)
		}
	}
	// The root name, with or without the trailing dot, is one zero byte.
	for _, name := range []string{"", ".", "x.test."} {
		q, err := Query(1, name, TypeNS)
		if err != nil {
			t.Errorf("Query(%q): %v", name, err)
			continue
		}
		if q[12+len(q[12:])-5] != 0 {
			t.Errorf("Query(%q) = %x: name not terminated", name, q)
		}
	}
}

func TestQueryEDNS(t *testing.T) {
	plain, err := QueryEDNS(7, "example.com", TypeHTTPS, 1232, 0)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(plain[10:]) != 1 {
		t.Errorf("ARCOUNT %d", binary.BigEndian.Uint16(plain[10:]))
	}
	base, _ := Query(7, "example.com", TypeHTTPS)
	opt := plain[len(base):]
	// root name, TYPE OPT, class = UDP size, TTL 0, RDLEN 0.
	if want := []byte{0, 0, 41, 0x04, 0xd0, 0, 0, 0, 0, 0, 0}; !bytes.Equal(opt, want) {
		t.Errorf("OPT %x, want %x", opt, want)
	}
	for _, block := range []int{16, 64, 128, 1} {
		q, err := QueryEDNS(7, "example.com", TypeA, 4096, block)
		if err != nil {
			t.Fatal(err)
		}
		if len(q)%block != 0 {
			t.Errorf("block %d: length %d not a multiple", block, len(q))
		}
		m, err := Parse(q)
		if err != nil || m.Question != "example.com" {
			t.Errorf("block %d: query does not parse: %v %+v", block, err, m)
		}
	}
	if _, err := QueryEDNS(7, "a..b", TypeA, 512, 128); err == nil {
		t.Error("bad name accepted")
	}
}
