package bloburl

import (
	"io"
	"regexp"
	"testing"
)

func TestStore(t *testing.T) {
	var s Store
	u := s.Create("https://example.com", &Bytes{Data: []byte("hello"), MIMEType: "text/plain"})
	if !regexp.MustCompile(`^blob:https://example\.com/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(u) {
		t.Fatalf("url %q", u)
	}
	e, err := s.Resolve(u + "#frag")
	if err != nil || e.Blob.Type() != "text/plain" {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(SliceReader(e.Blob, Range{1, 4}))
	if string(b) != "ell" {
		t.Fatalf("slice %q", b)
	}
	if Origin(u) != "https://example.com" || Origin("blob:null/abc") != "null" || Origin("blob:file:///x") != "null" {
		t.Fatalf("origin %q", Origin(u))
	}
	s.Revoke(u, "https://evil.example")
	if _, err := s.Resolve(u); err != nil {
		t.Fatal("revoked by another origin")
	}
	s.Revoke(u, "https://example.com")
	if _, err := s.Resolve(u); err != ErrNotFound {
		t.Fatal("not revoked")
	}
	u2 := s.Create("null", &Bytes{})
	s.RevokeOrigin("null")
	if _, err := s.Resolve(u2); err != ErrNotFound {
		t.Fatal("RevokeOrigin")
	}
}
