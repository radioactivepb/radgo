package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// A hashed known_hosts entry must match a host name written in any case,
// as a plain entry does, so that a wrong key is a mismatch, not unknown (#229).
func TestHashedKnownHostsCase(t *testing.T) {
	good, _, _ := ed25519.GenerateKey(rand.Reader)
	evil, _, _ := ed25519.GenerateKey(rand.Reader)
	gk, _ := NewPublicKey(good)
	ek, _ := NewPublicKey(evil)
	salt := []byte("0123456789abcdefghij")
	hashed := func(host string) string {
		m := hmac.New(sha1.New, salt)
		m.Write([]byte(host))
		return "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(m.Sum(nil))
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	hf := filepath.Join(dir, "hashed")
	if err := os.WriteFile(plain, []byte(KnownHostsLine("example.com", 22, gk)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := hashed("example.com") + " " + MarshalAuthorizedKey(gk) + "\n" +
		hashed("[example.org]:2222") + " " + MarshalAuthorizedKey(gk) + "\n"
	if err := os.WriteFile(hf, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	pk, err := LoadKnownHosts(plain)
	if err != nil {
		t.Fatal(err)
	}
	hk, err := LoadKnownHosts(hf)
	if err != nil {
		t.Fatal(err)
	}
	var mm *KeyMismatchError
	if err := pk.Check("Example.COM", 22, ek); !errors.As(err, &mm) {
		t.Fatalf("plain: %v", err)
	}
	for _, tc := range []struct {
		host string
		port int
	}{{"Example.COM", 22}, {"example.com", 22}, {"EXAMPLE.org", 2222}} {
		if err := hk.Check(tc.host, tc.port, ek); !errors.As(err, &mm) {
			t.Errorf("hashed %s:%d, wrong key: got %v (%T), want *KeyMismatchError", tc.host, tc.port, err, err)
		}
		if err := hk.Check(tc.host, tc.port, gk); err != nil {
			t.Errorf("hashed %s:%d, right key: %v", tc.host, tc.port, err)
		}
		if n := len(hk.Keys(tc.host, tc.port)); n != 1 {
			t.Errorf("Keys(%s, %d) = %d keys, want 1", tc.host, tc.port, n)
		}
	}
}

// A Write whose length is a multiple of 2^32 must not truncate the chunk
// size to 0 and loop sending empty CHANNEL_DATA (#235). The window is 16
// bytes, so a correct Write sends those 16 bytes (the only memory behind the
// slice) and then waits for the window until ctx is cancelled.
func TestWriteLengthMultipleOf4GiB(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("64-bit only")
	}
	if testutil.RaceEnabled {
		t.Skip("checkptr (on with -race) refuses the oversized unsafe.Slice")
	}
	c1, c2 := net.Pipe()
	defer c2.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		var b [4096]byte
		for reads := 0; ; reads++ {
			if _, err := c2.Read(b[:]); err != nil {
				return
			}
			cancel()
			if reads > 100 { // the bug: an endless stream of empty packets
				c1.Close()
			}
		}
	}()
	cl := &Client{t: &transport{conn: c1, wc: plainCipher{}}, chans: map[uint32]*Channel{}}
	ch := &Channel{c: cl, rwin: 16, rmax: 1 << 15, opened: true}
	ch.cond = sync.NewCond(&ch.mu)
	small := make([]byte, 16)
	size := uint64(1) << 32
	huge := unsafe.Slice(&small[0], size) // only huge[:16] is ever read
	n, err := ch.WriteContext(ctx, huge)
	if n != 16 || !errors.Is(err, context.Canceled) {
		t.Errorf("WriteContext = %d, %v; want 16, context.Canceled", n, err)
	}
}
