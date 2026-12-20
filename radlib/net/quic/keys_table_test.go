package quic

import (
	"bytes"
	"crypto/tls"
	"testing"
)

func TestSuiteParams(t *testing.T) {
	tests := []struct {
		name    string
		suite   uint16
		keyLen  int
		hashLen int
		wantErr bool
	}{
		{"aes128", tls.TLS_AES_128_GCM_SHA256, 16, 32, false},
		{"aes256", tls.TLS_AES_256_GCM_SHA384, 32, 48, false},
		{"chacha", tls.TLS_CHACHA20_POLY1305_SHA256, 32, 32, false},
		{"unsupported", tls.TLS_RSA_WITH_AES_128_CBC_SHA, 0, 0, true},
		{"zero", 0, 0, 0, true},
	}
	for _, tc := range tests {
		h, klen, err := suiteParams(tc.suite)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
			continue
		}
		if tc.wantErr {
			if h != nil || klen != 0 {
				t.Errorf("%s: want zero results on error", tc.name)
			}
			continue
		}
		if klen != tc.keyLen || h().Size() != tc.hashLen {
			t.Errorf("%s: keyLen=%d hash=%d, want %d %d", tc.name, klen, h().Size(), tc.keyLen, tc.hashLen)
		}
	}
}

func TestNewKeysSealOpen(t *testing.T) {
	tests := []struct {
		name   string
		suite  uint16
		secret int
	}{
		{"aes128", tls.TLS_AES_128_GCM_SHA256, 32},
		{"aes256", tls.TLS_AES_256_GCM_SHA384, 48},
		{"chacha", tls.TLS_CHACHA20_POLY1305_SHA256, 32},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			k, err := newKeys(tc.suite, bytes.Repeat([]byte{1}, tc.secret))
			if err != nil {
				t.Fatal(err)
			}
			nonce := make([]byte, k.aead.NonceSize())
			ct := k.aead.Seal(nil, nonce, []byte("hello"), []byte("ad"))
			pt, err := k.aead.Open(nil, nonce, ct, []byte("ad"))
			if err != nil || string(pt) != "hello" {
				t.Fatalf("round trip = %q, %v", pt, err)
			}
			if _, err := k.aead.Open(nil, nonce, ct, []byte("other")); err == nil {
				t.Error("open with wrong associated data succeeded")
			}
			sample := bytes.Repeat([]byte{9}, 16)
			if m := k.hp(sample); m == [5]byte{} {
				t.Error("header protection mask is all zero")
			}
		})
	}
	if _, err := newKeys(0, []byte("s")); err == nil {
		t.Error("newKeys with unsupported suite: want error")
	}
}

func TestSpaceFor(t *testing.T) {
	c := &Conn{}
	for i := range c.spaces {
		c.spaces[i] = &pnSpace{}
	}
	tests := []struct {
		name  string
		level tls.QUICEncryptionLevel
		want  *pnSpace
	}{
		{"initial", tls.QUICEncryptionLevelInitial, c.spaces[spaceInitial]},
		{"handshake", tls.QUICEncryptionLevelHandshake, c.spaces[spaceHandshake]},
		{"application", tls.QUICEncryptionLevelApplication, c.spaces[spaceApp]},
		{"early data has no space", tls.QUICEncryptionLevelEarly, nil},
		{"invalid", tls.QUICEncryptionLevel(99), nil},
	}
	for _, tc := range tests {
		if got := c.spaceFor(tc.level); got != tc.want {
			t.Errorf("%s: spaceFor = %p, want %p", tc.name, got, tc.want)
		}
	}
}
