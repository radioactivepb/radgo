package doh

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/net/dnsmsg"
)

// answer builds a response to query q with the given resource records,
// each given as (type, ttl, rdata).
type rr struct {
	typ  uint16
	ttl  uint32
	data []byte
}

func answer(q []byte, rcode int, rrs ...rr) []byte {
	m, _ := dnsmsg.Parse(q)
	// Copy the header and question only.
	end := 12
	for q[end] != 0 {
		end += int(q[end]) + 1
	}
	end += 5
	r := append([]byte(nil), q[:end]...)
	r[2] |= 0x80
	r[3] = 0x80 | byte(rcode)
	binary.BigEndian.PutUint16(r[6:], uint16(len(rrs)))
	binary.BigEndian.PutUint16(r[8:], 0)
	binary.BigEndian.PutUint16(r[10:], 0)
	_ = m
	for _, x := range rrs {
		r = append(r, 0xc0, 12) // pointer to the question name
		r = binary.BigEndian.AppendUint16(r, x.typ)
		r = binary.BigEndian.AppendUint16(r, 1)
		r = binary.BigEndian.AppendUint32(r, x.ttl)
		r = binary.BigEndian.AppendUint16(r, uint16(len(x.data)))
		r = append(r, x.data...)
	}
	return r
}

// svcbData builds HTTPS rdata: priority 1, target ".", alpn h3,h2,
// port 8443, ipv4hint 192.0.2.1, ech "ECH".
func svcbData() []byte {
	d := []byte{0, 1, 0}
	d = append(d, 0, 1, 0, 6, 2, 'h', '3', 2, 'h', '2')
	d = append(d, 0, 3, 0, 2, 0x20, 0xfb)
	d = append(d, 0, 4, 0, 4, 192, 0, 2, 1)
	d = append(d, 0, 5, 0, 3, 'E', 'C', 'H')
	return d
}

type server struct {
	*httptest.Server
	queries atomic.Int32
	mu      sync.Mutex
	last    string // last question name
}

func newServer(t *testing.T) *server {
	s := &server{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.queries.Add(1)
		var q []byte
		var err error
		if r.Method == "GET" {
			q, err = base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		} else {
			if r.Header.Get("Content-Type") != mimeType {
				http.Error(w, "bad type", 415)
				return
			}
			q, err = io.ReadAll(r.Body)
		}
		if err != nil || r.Header.Get("Accept") != mimeType || binary.BigEndian.Uint16(q) != 0 && r.URL.Query().Get("allowid") == "" {
			http.Error(w, "bad query", 400)
			return
		}
		m, err := dnsmsg.Parse(q)
		if err != nil {
			http.Error(w, "bad message", 400)
			return
		}
		var resp []byte
		s.mu.Lock()
		s.last = m.Question
		s.mu.Unlock()
		switch {
		// Also nx.test with the host's search domains appended, which
		// Go's resolver tries next (on a Mac with "search attlocal.net",
		// say).
		case m.Question == "nx.test" || strings.HasPrefix(m.Question, "nx.test."):
			resp = answer(q, dnsmsg.RCodeNXDomain)
		case m.QType == dnsmsg.TypeA:
			resp = answer(q, 0, rr{dnsmsg.TypeA, 300, []byte{192, 0, 2, 10}})
		case m.QType == dnsmsg.TypeAAAA:
			resp = answer(q, 0, rr{dnsmsg.TypeAAAA, 60, net.ParseIP("2001:db8::10").To16()})
		case m.QType == dnsmsg.TypeHTTPS:
			resp = answer(q, 0, rr{dnsmsg.TypeHTTPS, 60, svcbData()})
		default:
			resp = answer(q, 0)
		}
		w.Header().Set("Content-Type", mimeType)
		w.Write(resp)
	}))
	s.Config.ErrorLog = log.New(io.Discard, "", 0) // handshakes cut short by Close
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func TestLookup(t *testing.T) {
	for _, post := range []bool{false, true} {
		s := newServer(t)
		r := &Resolver{URL: s.URL + "/dns-query", UsePOST: post, Client: s.Client()}
		ips, err := r.LookupIP(context.Background(), "www.example.test")
		if err != nil {
			t.Fatal(err)
		}
		if len(ips) != 2 || ips[0].String() != "2001:db8::10" || ips[1].String() != "192.0.2.10" {
			t.Fatalf("ips %v", ips)
		}
		// Cached.
		r.LookupIP(context.Background(), "www.example.test")
		if s.queries.Load() != 2 {
			t.Fatalf("queries %d", s.queries.Load())
		}
		_, err = r.LookupIP(context.Background(), "nx.test")
		var de *Error
		if !errors.As(err, &de) || !de.NotFound {
			t.Fatalf("nx: %v", err)
		}
		recs, err := r.LookupHTTPS(context.Background(), "www.example.test")
		if err != nil || len(recs) != 1 {
			t.Fatalf("https: %v %v", recs, err)
		}
		h := recs[0]
		if h.Priority != 1 || h.Target != "" || strings.Join(h.ALPN, ",") != "h3,h2" || h.Port != 8443 ||
			len(h.IPv4Hint) != 1 || h.IPv4Hint[0].String() != "192.0.2.1" || string(h.ECH) != "ECH" {
			t.Fatalf("svcb %+v", h)
		}
	}
}

func TestCacheExpiry(t *testing.T) {
	s := newServer(t)
	now := time.Unix(1e9, 0)
	r := &Resolver{URL: s.URL, Client: s.Client(), Now: func() time.Time { return now }}
	r.Query(context.Background(), "a.test", dnsmsg.TypeAAAA)
	now = now.Add(59 * time.Second)
	r.Query(context.Background(), "a.test", dnsmsg.TypeAAAA)
	if s.queries.Load() != 1 {
		t.Fatal("cache miss before TTL")
	}
	now = now.Add(2 * time.Second)
	r.Query(context.Background(), "a.test", dnsmsg.TypeAAAA)
	if s.queries.Load() != 2 {
		t.Fatal("cache hit after TTL")
	}
}

func TestNetResolver(t *testing.T) {
	s := newServer(t)
	r := &Resolver{URL: s.URL, Client: s.Client()}
	nr := r.NetResolver()
	addrs, err := nr.LookupHost(context.Background(), "host.example.test")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(addrs, ",")
	if !strings.Contains(got, "192.0.2.10") || !strings.Contains(got, "2001:db8::10") {
		t.Fatalf("addrs %v", addrs)
	}
	if _, err := nr.LookupHost(context.Background(), "nx.test"); err == nil {
		t.Fatal("nx.test resolved")
	} else if de, ok := err.(*net.DNSError); !ok || !de.IsNotFound {
		t.Fatalf("nx error %#v", err)
	}
	// A dead server gives a temporary error, not a hang.
	bad := &Resolver{URL: "http://127.0.0.1:1/dns", Timeout: time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(5*time.Second, 20*time.Second))
	defer cancel()
	if _, err := bad.NetResolver().LookupHost(ctx, "x.test"); err == nil {
		t.Fatal("dead server resolved")
	}
}

func TestQueryEDNSPadding(t *testing.T) {
	q, err := dnsmsg.QueryEDNS(0, "example.com", dnsmsg.TypeA, 4096, 128)
	if err != nil || len(q)%128 != 0 {
		t.Fatalf("len %d %v", len(q), err)
	}
	if _, err := dnsmsg.Parse(q); err != nil {
		t.Fatal(err)
	}
}

// TestLive queries DOH_TEST_URL (for example https://cloudflare-dns.com/dns-query).
func TestLive(t *testing.T) {
	u := os.Getenv("DOH_TEST_URL")
	if u == "" {
		t.Skip("DOH_TEST_URL not set")
	}
	r := &Resolver{URL: u}
	ips, err := r.LookupIP(context.Background(), "example.com")
	if err != nil || len(ips) == 0 {
		t.Fatalf("%v %v", ips, err)
	}
	recs, err := r.LookupHTTPS(context.Background(), "cloudflare.com")
	t.Logf("example.com: %v; cloudflare.com HTTPS: %+v %v", ips, recs, err)
}

// A framed message shorter than a DNS header is dropped, not answered
// (and must not panic while building a SERVFAIL).
func TestStreamConnShortMessage(t *testing.T) {
	c := &streamConn{r: &Resolver{URL: "http://127.0.0.1:1/"}, ctx: context.Background()}
	if _, err := c.Write([]byte{0, 2, 0xab, 0xcd}); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 16)); n != 0 || err != io.EOF {
		t.Fatalf("Read = %d, %v", n, err)
	}
}

func TestHTTPRefused(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", mimeType)
		w.Write(answer(mustQuery(t, r), 0, rr{dnsmsg.TypeA, 300, []byte{192, 0, 2, 10}}))
	}))
	defer plain.Close()
	r := &Resolver{URL: plain.URL}
	if _, err := r.Query(context.Background(), "a.test", dnsmsg.TypeA); err == nil || !strings.Contains(err.Error(), "needs https") {
		t.Fatalf("http URL: %v", err)
	}
	for _, u := range []string{"ftp://x/", "x.test/dns", "HTTPS://"} {
		r := &Resolver{URL: u, Timeout: time.Second}
		if _, err := r.Query(context.Background(), "a.test", dnsmsg.TypeA); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
	r = &Resolver{URL: plain.URL, AllowHTTP: true}
	if _, err := r.Query(context.Background(), "a.test", dnsmsg.TypeA); err != nil {
		t.Fatalf("AllowHTTP: %v", err)
	}
}

func mustQuery(t *testing.T, r *http.Request) []byte {
	q, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
	if err != nil {
		t.Error(err)
	}
	return q
}

func TestIDNName(t *testing.T) {
	s := newServer(t)
	r := &Resolver{URL: s.URL, Client: s.Client()}
	for name, want := range map[string]string{
		"Bücher.test.":  "xn--bcher-kva.test",
		"ＥＸＡＭＰＬＥ.テスト":   "example.xn--zckzah",
		"_dmarc.a.test": "_dmarc.a.test",
	} {
		if _, err := r.Query(context.Background(), name, dnsmsg.TypeA); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.mu.Lock()
		got := s.last
		s.mu.Unlock()
		if got != want {
			t.Errorf("%s sent as %q, want %q", name, got, want)
		}
	}
	if _, err := r.Query(context.Background(), "a­%b.test", dnsmsg.TypeA); err == nil {
		t.Error("invalid name accepted")
	}
}

// Cached answers are not shared: changing one result leaves the next intact.
func TestCacheNotShared(t *testing.T) {
	s := newServer(t)
	r := &Resolver{URL: s.URL, Client: s.Client()}
	m1, err := r.Query(context.Background(), "a.test", dnsmsg.TypeA)
	if err != nil {
		t.Fatal(err)
	}
	m1.Answers[0].Data[0] = 0
	m1.Answers = nil
	m2, err := r.Query(context.Background(), "a.test", dnsmsg.TypeA)
	if err != nil {
		t.Fatal(err)
	}
	if s.queries.Load() != 1 || len(m2.Answers) != 1 || m2.Answers[0].Data[0] != 192 {
		t.Fatalf("queries %d, answers %+v", s.queries.Load(), m2.Answers)
	}
}

// TestExchangeTooLong: a body longer than 65535 bytes is not a DNS
// message. It used to be cut at 65536 bytes and returned, and
// NetResolver then framed it with a length of 0.
func TestExchangeTooLong(t *testing.T) {
	for _, n := range []int{65535 - 30, 65536 - 30, 100000} {
		var calls atomic.Int32
		resp := append(fuzzAnswers(0), make([]byte, n)...)
		r := fuzzResolver(resp, &calls)
		q, _ := dnsmsg.Query(0x1234, "example.test", dnsmsg.TypeA)
		got, err := r.Exchange(context.Background(), q)
		// The fake server inserts the 18-byte question: 65535-30 is exactly
		// the largest message.
		if total := len(resp) + 18; total > 65535 {
			if err == nil {
				t.Fatalf("%d-byte response accepted as %d bytes", total, len(got))
			}
		} else if err != nil || len(got) != total {
			t.Fatalf("%d-byte response: %d bytes, %v", total, len(got), err)
		}
		c := &streamConn{r: r, ctx: context.Background()}
		c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...))
		out, _ := io.ReadAll(c)
		if len(out) < 14 || int(binary.BigEndian.Uint16(out)) != len(out)-2 {
			t.Fatalf("%d-byte reply framed as %d", len(out)-2, binary.BigEndian.Uint16(out))
		}
	}
}

// LookupIP of an internationalized name must match the answers, which are
// for the A-label that was sent (bug hunt 2 C3).
func TestLookupIPIDN(t *testing.T) {
	s := newServer(t)
	r := &Resolver{URL: s.URL, Client: s.Client()}
	for _, h := range []string{"xn--bcher-kva.test", "bücher.test", "Bücher.test."} {
		ips, err := r.LookupIP(context.Background(), h)
		if err != nil || len(ips) != 2 {
			t.Errorf("LookupIP(%q) = %v, %v; want the AAAA and A answers", h, ips, err)
		}
	}
	if _, err := r.LookupIP(context.Background(), "a­%b.test"); err == nil {
		t.Error("invalid name accepted")
	}
}
