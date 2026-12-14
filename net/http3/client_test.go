package http3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/net/quic"
)

// TestLive runs against an HTTP/3 server named by H3_TEST_ADDR.
func TestLive(t *testing.T) {
	addr := os.Getenv("H3_TEST_ADDR")
	if addr == "" {
		t.Skip("H3_TEST_ADDR not set")
	}
	runLive(t, addr)
}

// TestLiveLossy relays through a proxy that drops and delays datagrams.
func TestLiveLossy(t *testing.T) {
	addr := os.Getenv("H3_TEST_ADDR")
	if addr == "" {
		t.Skip("H3_TEST_ADDR not set")
	}
	runLive(t, lossyRelay(t, addr, lossRate()))
}

func lossyRelay(t *testing.T, target string, drop float64) string {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	up, err := net.Dial("udp", target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); up.Close() })
	var client net.Addr
	var mu sync.Mutex
	rng := rand.New(rand.NewPCG(1, 2))
	pass := func() (bool, time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		return rng.Float64() >= drop, time.Duration(rng.IntN(jitter()+1)) * time.Millisecond
	}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, a, err := ln.ReadFrom(buf)
			if err != nil {
				return
			}
			mu.Lock()
			client = a
			mu.Unlock()
			if ok, d := pass(); ok {
				p := append([]byte(nil), buf[:n]...)
				time.AfterFunc(d, func() { up.Write(p) })
			}
		}
	}()
	go func() {
		buf := make([]byte, 65536)
		for {
			n, err := up.Read(buf)
			if err != nil {
				return
			}
			mu.Lock()
			a := client
			mu.Unlock()
			if ok, d := pass(); ok && a != nil {
				p := append([]byte(nil), buf[:n]...)
				time.AfterFunc(d, func() { ln.WriteTo(p, a) })
			}
		}
	}()
	return ln.LocalAddr().String()
}

func runLive(t *testing.T, addr string) {
	pc, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(60*time.Second, 240*time.Second))
	defer cancel()
	qc, err := quic.Dial(ctx, pc, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h3"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := NewClientConn(ctx, qc)
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	do := func(method, path string, body io.Reader) (*Response, []byte) {
		fields := []HeaderField{{Name: ":method", Value: method}, {Name: ":scheme", Value: "https"},
			{Name: ":authority", Value: "localhost"}, {Name: ":path", Value: path}, {Name: "x-test", Value: "1"}}
		resp, err := cc.RoundTrip(ctx, &Request{Fields: fields, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, b
	}
	resp, b := do("GET", "/hello", nil)
	t.Logf("status %d fields %v\n%s", resp.Status, resp.Fields, b)
	if resp.Status != 200 || !strings.Contains(string(b), "GET /hello HTTP/3") {
		t.Fatal("bad response")
	}
	start := time.Now()
	_, b = do("GET", "/big", nil)
	t.Logf("big: %d bytes in %v sha %x", len(b), time.Since(start), sha256.Sum256(b))
	want := make([]byte, 5<<20)
	for i := range want {
		want[i] = byte(i * 7)
	}
	if !bytes.Equal(b, want) {
		t.Fatal("big body mismatch")
	}
	up := bytes.Repeat([]byte("abcdefgh"), 300000)
	start = time.Now()
	_, b = do("POST", "/up", bytes.NewReader(up))
	t.Logf("upload: %d bytes in %v", len(up), time.Since(start))
	if !strings.Contains(string(b), "body=2400000 abcdefgh") {
		t.Fatalf("upload: %s", b)
	}
}

func lossRate() float64 {
	if v, err := strconv.ParseFloat(os.Getenv("H3_TEST_LOSS"), 64); err == nil {
		return v
	}
	return 0.05
}

func jitter() int {
	v, _ := strconv.Atoi(os.Getenv("H3_TEST_JITTER"))
	return v
}
