package mdns

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("uses real multicast")
	}
	testutil.SkipIfNoLocalNetwork(t)
	r, err := NewResponder(nil)
	if err != nil {
		t.Skip("no multicast:", err)
	}
	defer r.Close()
	want := netip.MustParseAddr("192.0.2.33")
	r.Register("3f1c8d2a-1111-4222-8333-944445555666.local", want)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(4*time.Second, 16*time.Second))
	defer cancel()
	got, err := Resolve(ctx, "3F1C8D2A-1111-4222-8333-944445555666.local.", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %v", got)
	}
	r.Unregister("3f1c8d2a-1111-4222-8333-944445555666.local")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel2()
	if _, err := Resolve(ctx2, "3f1c8d2a-1111-4222-8333-944445555666.local", nil); err != ErrNotFound {
		t.Fatalf("unregistered name: %v", err)
	}
}

func TestIPv6Answer(t *testing.T) {
	r := &Responder{names: map[string][]netip.Addr{}}
	r.names["h.local"] = []netip.Addr{netip.MustParseAddr("fe80::1"), netip.MustParseAddr("10.0.0.1")}
	qs := []question{{name: "h.local", qtype: typeAAAA}}
	ans, extra := r.answerRecords(qs, nil)
	m, err := parse(legacyReply(7, qs, ans, extra))
	if err != nil || len(m.answers) != 1 || m.answers[0].rtype != typeAAAA || m.id != 7 {
		t.Fatalf("%+v %v", m, err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("\x00\x00\x84\x00\x00\x00\x00\x01\x00\x00\x00\x00\x01h\x05local\x00\x00\x01\x80\x01\x00\x00\x00\x78\x00\x04\x0a\x00\x00\x01"))
	f.Add([]byte("\x00\x00\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\xc0\x0c\x00\x01\x00\x01"))
	f.Fuzz(func(t *testing.T, b []byte) { parse(b) })
}
