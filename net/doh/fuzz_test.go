package doh

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/net/dnsmsg"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fuzzResolver answers every query with the 12-byte header from resp,
// the query's own question, then the rest of resp. Answers can point at
// the question name with the pointer c00c.
func fuzzResolver(resp []byte, calls *atomic.Int32) *Resolver {
	return &Resolver{URL: "https://doh.test/dns-query", Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		q, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		if err != nil || len(q) < 12 {
			return nil, io.ErrUnexpectedEOF
		}
		end := 12
		for end < len(q) && q[end] != 0 {
			end += int(q[end]) + 1
		}
		end += 5
		var body []byte
		if len(resp) >= 12 && end <= len(q) {
			body = append(append([]byte(nil), resp[:12]...), q[12:end]...)
			binary.BigEndian.PutUint16(body[4:], 1)
			body = append(body, resp[12:]...)
		} else {
			body = append([]byte(nil), resp...)
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: r,
			Header: http.Header{"Content-Type": {mimeType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}}
}

// fuzzAnswers builds a response header and answer records (after the
// question) for fuzzResolver.
func fuzzAnswers(rcode int, rrs ...rr) []byte {
	b := []byte{0, 0, 0x81, 0x80 | byte(rcode), 0, 1, 0, byte(len(rrs)), 0, 0, 0, 0}
	for _, x := range rrs {
		b = append(b, 0xc0, 12)
		b = binary.BigEndian.AppendUint16(b, x.typ)
		b = binary.BigEndian.AppendUint16(b, 1)
		b = binary.BigEndian.AppendUint32(b, x.ttl)
		b = binary.BigEndian.AppendUint16(b, uint16(len(x.data)))
		b = append(b, x.data...)
	}
	return b
}

func fuzzDOHSeeds(f *testing.F) {
	alias := append([]byte{0, 0}, 5, 'o', 't', 'h', 'e', 'r', 4, 't', 'e', 's', 't', 0)
	cname := []byte{5, 'o', 't', 'h', 'e', 'r', 4, 't', 'e', 's', 't', 0}
	f.Add(fuzzAnswers(0, rr{dnsmsg.TypeHTTPS, 60, svcbData()}))
	f.Add(fuzzAnswers(0, rr{dnsmsg.TypeHTTPS, 60, alias}))
	f.Add(fuzzAnswers(0, rr{dnsmsg.TypeHTTPS, 60, svcbData()}, rr{dnsmsg.TypeHTTPS, 0, append([]byte{0, 0}, 0)}))
	f.Add(fuzzAnswers(0, rr{dnsmsg.TypeA, 300, []byte{192, 0, 2, 10}}, rr{dnsmsg.TypeAAAA, 60, net.ParseIP("2001:db8::10").To16()}))
	f.Add(fuzzAnswers(0, rr{dnsmsg.TypeCNAME, 300, cname}))
	f.Add(fuzzAnswers(dnsmsg.RCodeNXDomain))
	f.Add(fuzzAnswers(dnsmsg.RCodeServFail))
	f.Add([]byte{})
}

// FuzzLookup sends LookupHTTPS, LookupIP and Query through a server that
// answers with the fuzz input. Checked: no panic, the HTTPS alias chain
// costs at most 8 exchanges, returned HTTPS records are service-mode and
// sorted by priority, every address is one the answers hold, a cached
// answer equals the fresh one, and changing a result (its ECH config,
// say) never changes the next answer.
func FuzzLookup(f *testing.F) {
	fuzzDOHSeeds(f)
	f.Fuzz(func(t *testing.T, resp []byte) {
		var calls atomic.Int32
		now := time.Unix(1e9, 0)
		r := fuzzResolver(resp, &calls)
		r.Now = func() time.Time { return now }
		ctx := context.Background()

		svcb, err := r.LookupHTTPS(ctx, "example.test")
		if n := calls.Load(); n > 8 {
			t.Fatalf("LookupHTTPS made %d exchanges", n)
		}
		if err == nil {
			for i, s := range svcb {
				if s.Priority == 0 {
					t.Fatalf("alias-mode record returned: %+v", s)
				}
				if i > 0 && s.Priority < svcb[i-1].Priority {
					t.Fatalf("records not sorted by priority")
				}
			}
			again, err := r.LookupHTTPS(ctx, "example.test")
			if err != nil || !reflect.DeepEqual(again, svcb) {
				t.Fatalf("cached LookupHTTPS differs: %v\n%+v\n%+v", err, svcb, again)
			}
			for _, s := range again {
				for i := range s.ECH {
					s.ECH[i] ^= 0xff
				}
				for k := range s.Params {
					s.Params[k] = nil
				}
			}
			third, _ := r.LookupHTTPS(ctx, "example.test")
			if !reflect.DeepEqual(third, svcb) {
				t.Fatalf("changing a result changed the cache")
			}
		}

		ips, err := r.LookupIP(ctx, "example.test")
		if err == nil {
			if len(ips) == 0 {
				t.Fatal("LookupIP: no addresses and no error")
			}
			seen4 := false
			for _, ip := range ips {
				if ip.To4() != nil {
					seen4 = true
				} else if seen4 {
					t.Fatalf("IPv6 address after IPv4: %v", ips)
				}
				if !bytes.Contains(resp, ip.To16()) && !(ip.To4() != nil && bytes.Contains(resp, ip.To4())) {
					t.Fatalf("address %v is not in the response", ip)
				}
			}
		}

		m, err := r.Query(ctx, "Example.TEST.", dnsmsg.TypeA)
		if err != nil {
			return
		}
		if !m.Response || m.Truncate || !strings.EqualFold(strings.TrimSuffix(m.Question, "."), "example.test") || m.QType != dnsmsg.TypeA {
			t.Fatalf("Query accepted a response that does not match: %+v", m)
		}
		if ttl := ttlOf(m); ttl < 0 || ttl > 24*time.Hour {
			t.Fatalf("ttl %v", ttl)
		}
		before := calls.Load()
		m2, err := r.Query(ctx, "example.test", dnsmsg.TypeA)
		if err != nil || !reflect.DeepEqual(m, m2) {
			t.Fatalf("second Query differs: %v", err)
		}
		if ttlOf(m) > 0 && calls.Load() != before {
			t.Fatal("cacheable answer was not cached")
		}
	})
}

// FuzzStreamConn writes the input to the NetResolver connection as DNS
// over TCP. Every framed message of at least 12 bytes gets exactly one
// framed reply carrying the same ID, and partial input is kept for the
// next Write.
func FuzzStreamConn(f *testing.F) {
	q, _ := dnsmsg.Query(0x1234, "example.test", dnsmsg.TypeA)
	framed := binary.BigEndian.AppendUint16(nil, uint16(len(q)))
	framed = append(framed, q...)
	f.Add(framed, fuzzAnswers(0, rr{dnsmsg.TypeA, 300, []byte{192, 0, 2, 10}}), uint8(3))
	f.Add(append(append([]byte(nil), framed...), framed...), []byte{}, uint8(0))
	f.Add([]byte{0, 5, 1, 2, 3, 4, 5, 0, 12}, fuzzAnswers(2), uint8(1))
	f.Add([]byte{0, 12, 0xab, 0xcd, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}, fuzzAnswers(0), uint8(7))
	f.Fuzz(func(t *testing.T, in, resp []byte, split uint8) {
		var calls atomic.Int32
		c := &streamConn{r: fuzzResolver(resp, &calls), ctx: context.Background()}
		k := min(int(split), len(in))
		c.Write(in[:k])
		c.Write(in[k:])
		var ids []uint16
		for rest := in; len(rest) >= 2; {
			n := int(binary.BigEndian.Uint16(rest))
			if len(rest) < 2+n {
				break
			}
			if n >= 12 {
				ids = append(ids, binary.BigEndian.Uint16(rest[2:]))
			}
			rest = rest[2+n:]
		}
		out, _ := io.ReadAll(c)
		for i, id := range ids {
			if len(out) < 2 {
				t.Fatalf("reply %d of %d missing", i+1, len(ids))
			}
			n := int(binary.BigEndian.Uint16(out))
			if n < 12 || len(out) < 2+n {
				t.Fatalf("reply %d: %d bytes framed as %d", i+1, len(out)-2, n)
			}
			if got := binary.BigEndian.Uint16(out[2:]); got != id {
				t.Fatalf("reply %d: id %#x, want %#x", i+1, got, id)
			}
			out = out[2+n:]
		}
		if len(out) != 0 {
			t.Fatalf("%d bytes past the replies", len(out))
		}
	})
}
