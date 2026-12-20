package jwt

import (
	"context"
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/auth/jose"
)

func TestParseContext(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	tok, err := Sign(Claims{Subject: "u1"}, jose.HS256, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")
	p := &Parser{Algorithms: []string{jose.HS256}, Key: jose.KeyFuncContext(func(c context.Context, h *jose.Header) (any, error) {
		if c.Value(ctxKey{}) != "v" {
			return nil, errors.New("wrong context")
		}
		return key, nil
	})}
	tk, err := p.ParseContext(ctx, tok, nil)
	if err != nil || tk.Claims.Subject != "u1" {
		t.Fatalf("ParseContext: %v", err)
	}
	// Parse passes context.Background().
	if _, err := p.Parse(tok, nil); err == nil {
		t.Fatal("Parse: key function saw the caller's context")
	}

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	p.Key = jose.KeyFuncContext(func(context.Context, *jose.Header) (any, error) {
		called = true
		return key, nil
	})
	if _, err := p.ParseContext(cctx, tok, nil); !errors.Is(err, context.Canceled) || called {
		t.Fatalf("cancelled: err = %v, key func called %v", err, called)
	}

	// Encrypted tokens: the decryption key lookup gets the context too.
	ek := make([]byte, 16)
	etok, err := SignAndEncrypt(Claims{Subject: "u2"}, jose.HS256, key, nil, EncryptOptions{Algorithm: jose.A128KW, Encryption: jose.A128GCM, Key: ek})
	if err != nil {
		t.Fatal(err)
	}
	p = &Parser{Algorithms: []string{jose.HS256}, Key: key, KeyAlgorithms: []string{jose.A128KW},
		DecryptionKey: jose.KeyFuncContext(func(c context.Context, h *jose.Header) (any, error) {
			if err := c.Err(); err != nil {
				return nil, err
			}
			return ek, nil
		})}
	if tk, err := p.ParseContext(context.Background(), etok, nil); err != nil || tk.Claims.Subject != "u2" {
		t.Fatalf("encrypted ParseContext: %v", err)
	}
	if _, err := p.ParseContext(cctx, etok, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("encrypted, cancelled: err = %v", err)
	}
}
