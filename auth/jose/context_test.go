package jose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// manySigJWS builds a JSON JWS with n HS256 signatures, none of which
// verifies with the key the tests use, so Verify would try every one.
func manySigJWS(t *testing.T, n int) *JWS {
	t.Helper()
	signers := make([]Signer, n)
	for i := range signers {
		signers[i] = Signer{Algorithm: HS256, Key: bytes.Repeat([]byte{byte(i + 1)}, 32)}
	}
	j, err := Sign([]byte("payload"), nil, signers...)
	if err != nil {
		t.Fatal(err)
	}
	b, err := j.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseJWS(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Signatures) != n {
		t.Fatalf("parsed %d signatures, want %d", len(p.Signatures), n)
	}
	return p
}

// TestVerifyMaxSignatures is issue #159: a JSON JWS with many signatures
// made Verify try every one of them, each with a key lookup and a MAC or
// public-key operation. Verify now refuses more than MaxSignatures
// (DefaultMaxSignatures when zero) before any key work.
func TestVerifyMaxSignatures(t *testing.T) {
	j := manySigJWS(t, 1000)
	calls := 0
	kf := KeyFunc(func(h *Header) (any, error) {
		calls++
		return []byte("a key none of the signers used!!"), nil
	})
	_, _, err := j.Verify(kf, &VerifyOptions{Algorithms: []string{HS256}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("1000 signatures: err = %v, want ErrTooLarge", err)
	}
	if calls != 0 {
		t.Fatalf("key function called %d times before the cap was checked", calls)
	}

	// At the default cap the signatures are tried; the last one verifies.
	signers := make([]Signer, DefaultMaxSignatures)
	for i := range signers {
		signers[i] = Signer{Algorithm: HS256, Key: bytes.Repeat([]byte{byte(i + 1)}, 32)}
	}
	good := signers[len(signers)-1].Key
	ok, err := Sign([]byte("payload"), nil, signers...)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		max  int
		sigs int
		ok   bool
	}{
		{0, DefaultMaxSignatures, true},
		{DefaultMaxSignatures - 1, DefaultMaxSignatures, false},
		{-1, DefaultMaxSignatures, true},
	} {
		_, _, err := ok.Verify(good, &VerifyOptions{Algorithms: []string{HS256}, MaxSignatures: tc.max})
		if tc.ok && err != nil {
			t.Errorf("MaxSignatures %d: %v", tc.max, err)
		}
		if !tc.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("MaxSignatures %d: err = %v, want ErrTooLarge", tc.max, err)
		}
	}
	// No limit lets the 1000-signature JWS through to the (failing) checks.
	if _, _, err := j.Verify(kf, &VerifyOptions{Algorithms: []string{HS256}, MaxSignatures: -1}); !errors.Is(err, ErrVerification) {
		t.Fatalf("no limit: err = %v, want ErrVerification", err)
	}
	if calls != 1000 {
		t.Fatalf("no limit: key function called %d times, want 1000", calls)
	}
}

func TestVerifyContext(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	tok, err := SignCompact([]byte("hi"), HS256, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")
	kfc := KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		if c.Value(ctxKey{}) != "v" {
			return nil, errors.New("wrong context")
		}
		return key, nil
	})
	p, _, err := VerifyCompactContext(ctx, tok, kfc, HS256)
	if err != nil || string(p) != "hi" {
		t.Fatalf("VerifyCompactContext = %q, %v", p, err)
	}
	// Verify passes context.Background() to a KeyFuncContext.
	bg := KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		if c != context.Background() {
			return nil, errors.New("not Background")
		}
		return key, nil
	})
	if _, _, err := VerifyCompact(tok, bg, HS256); err != nil {
		t.Fatalf("VerifyCompact with KeyFuncContext: %v", err)
	}
	// An unnamed function literal of the same shape works too.
	lit := func(c context.Context, h *Header) (any, error) { return key, nil }
	if _, _, err := VerifyCompact(tok, lit, HS256); err != nil {
		t.Fatalf("func literal: %v", err)
	}

	// A cancelled context stops before any key work.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	_, _, err = VerifyCompactContext(cctx, tok, KeyFuncContext(func(context.Context, *Header) (any, error) {
		called = true
		return key, nil
	}), HS256)
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("cancelled: err = %v, key func called %v", err, called)
	}

	// A key function that cancels mid-call: the remaining signatures are
	// not tried and the error wraps the context's.
	j := manySigJWS(t, 4)
	mctx, mcancel := context.WithCancel(context.Background())
	defer mcancel()
	calls := 0
	_, _, err = j.VerifyContext(mctx, KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		calls++
		mcancel()
		return nil, c.Err()
	}), &VerifyOptions{Algorithms: []string{HS256}})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("mid-call cancel: err = %v, calls = %d", err, calls)
	}
}

func TestDecryptContext(t *testing.T) {
	key := make([]byte, 16)
	j, err := Encrypt([]byte("secret"), &EncryptOptions{Encryption: A128GCM}, Recipient{Algorithm: A128KW, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := j.Compact()
	if err != nil {
		t.Fatal(err)
	}
	opts := &DecryptOptions{KeyAlgorithms: []string{A128KW}}
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "v")
	kfc := KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		if c.Value(ctxKey{}) != "v" {
			return nil, errors.New("wrong context")
		}
		return key, nil
	})
	pt, _, err := DecryptCompactContext(ctx, tok, kfc, opts)
	if err != nil || string(pt) != "secret" {
		t.Fatalf("DecryptCompactContext = %q, %v", pt, err)
	}
	if pt, _, err := DecryptCompact(tok, KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		if c != context.Background() {
			return nil, errors.New("not Background")
		}
		return key, nil
	}), opts); err != nil || string(pt) != "secret" {
		t.Fatalf("DecryptCompact with KeyFuncContext = %q, %v", pt, err)
	}

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := j.DecryptContext(cctx, key, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: err = %v", err)
	}

	// Several recipients: cancelling inside the key function for the
	// first stops the loop.
	rs := make([]Recipient, 4)
	for i := range rs {
		rs[i] = Recipient{Algorithm: A128KW, Key: bytes.Repeat([]byte{byte(i + 1)}, 16), Header: &Header{KeyID: fmt.Sprint(i)}}
	}
	mj, err := Encrypt([]byte("secret"), &EncryptOptions{Encryption: A128GCM}, rs...)
	if err != nil {
		t.Fatal(err)
	}
	mctx, mcancel := context.WithCancel(context.Background())
	defer mcancel()
	calls := 0
	_, _, err = mj.DecryptContext(mctx, KeyFuncContext(func(c context.Context, h *Header) (any, error) {
		calls++
		mcancel()
		return nil, c.Err()
	}), opts)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("mid-call cancel: err = %v, calls = %d", err, calls)
	}
}

// TestNilKeyFuncs: a typed nil key function is a "nil key" error, not a
// nil dereference.
func TestNilKeyFuncs(t *testing.T) {
	tok, err := SignCompact([]byte("hi"), HS256, bytes.Repeat([]byte{7}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, k := range map[string]any{
		"KeyFuncContext": KeyFuncContext(nil),
		"KeyFunc":        KeyFunc(nil),
		"ctx literal":    (func(context.Context, *Header) (any, error))(nil),
		"func literal":   (func(*Header) (any, error))(nil),
	} {
		_, _, err := VerifyCompact(tok, k, HS256)
		if err == nil || !strings.Contains(err.Error(), "nil key") {
			t.Errorf("%s: err = %v, want nil key error", name, err)
		}
	}
}

// TestVerifyContextCancelledBeforeKey pins the ctx check before each
// candidate key: the key function cancels and then returns the correct key,
// which must not complete the verification.
func TestVerifyContextCancelledBeforeKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	tok, err := SignCompact([]byte("hi"), HS256, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, _, err = VerifyCompactContext(ctx, tok, KeyFuncContext(func(context.Context, *Header) (any, error) {
		cancel()
		return key, nil
	}), HS256)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// TestVerifyMaxCandidateKeys is issue #200: with a *KeySet key and a
// header that has no "kid", every key of the right type is a candidate,
// so Verify caps how many it tries for one signature.
func TestVerifyMaxCandidateKeys(t *testing.T) {
	set := func(n int) (*KeySet, []byte) {
		s := &KeySet{}
		for i := 0; i < n; i++ {
			k, err := NewKey(bytes.Repeat([]byte{byte(i + 1)}, 32))
			if err != nil {
				t.Fatal(err)
			}
			k.KeyID = fmt.Sprint("k", i)
			s.Keys = append(s.Keys, k)
		}
		return s, s.Keys[n-1].Key.([]byte)
	}
	over, lastKey := set(DefaultMaxCandidateKeys + 1)
	noKid, err := SignCompact([]byte("hi"), HS256, lastKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	withKid, err := SignCompact([]byte("hi"), HS256, lastKey, &Header{KeyID: fmt.Sprint("k", DefaultMaxCandidateKeys)})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = VerifyCompact(noKid, over, HS256)
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "MaxCandidateKeys") {
		t.Fatalf("no kid, %d keys: err = %v, want ErrTooLarge naming MaxCandidateKeys", DefaultMaxCandidateKeys+1, err)
	}
	// The same set through a key function is capped too.
	kf := KeyFunc(func(*Header) (any, error) { return over, nil })
	if _, _, err := VerifyCompact(noKid, kf, HS256); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("key function returning the set: err = %v, want ErrTooLarge", err)
	}
	// A kid narrows the candidates to one.
	if _, _, err := VerifyCompact(withKid, over, HS256); err != nil {
		t.Fatalf("with kid: %v", err)
	}
	j, err := ParseJWS([]byte(noKid))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		max int
		ok  bool
	}{
		{0, false},
		{DefaultMaxCandidateKeys, false},
		{DefaultMaxCandidateKeys + 1, true},
		{-1, true},
	} {
		_, _, err := j.Verify(over, &VerifyOptions{Algorithms: []string{HS256}, MaxCandidateKeys: tc.max})
		if tc.ok && err != nil {
			t.Errorf("MaxCandidateKeys %d: %v", tc.max, err)
		}
		if !tc.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("MaxCandidateKeys %d: err = %v, want ErrTooLarge", tc.max, err)
		}
	}
	// At the default cap the keys are tried and the last one verifies.
	atCap, last := set(DefaultMaxCandidateKeys)
	tok, err := SignCompact([]byte("hi"), HS256, last, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyCompact(tok, atCap, HS256); err != nil {
		t.Fatalf("%d keys, no kid: %v", DefaultMaxCandidateKeys, err)
	}
}

// TestDecryptMaxCandidateKeys is issue #206: Decrypt goes through the same
// candidate-key lookup as Verify, and each candidate costs a private-key
// operation before the token is authenticated, so it gets the same cap.
func TestDecryptMaxCandidateKeys(t *testing.T) {
	set := func(n int, kid func(i int) string) *KeySet {
		s := &KeySet{}
		for i := 0; i < n; i++ {
			k, err := NewKey(bytes.Repeat([]byte{byte(i + 1)}, 16))
			if err != nil {
				t.Fatal(err)
			}
			k.KeyID = kid(i)
			s.Keys = append(s.Keys, k)
		}
		return s
	}
	distinct := func(i int) string { return fmt.Sprint("k", i) }
	n := DefaultMaxCandidateKeys + 1
	over := set(n, distinct)
	lastKey := over.Keys[n-1].Key.([]byte)
	opts := func(max int) *DecryptOptions {
		return &DecryptOptions{KeyAlgorithms: []string{A128KW}, MaxCandidateKeys: max}
	}
	noKid, err := EncryptCompact([]byte("secret"), A128KW, A128GCM, lastKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecryptCompact(noKid, over, opts(0)); !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "DecryptOptions.MaxCandidateKeys") {
		t.Fatalf("no kid, %d keys: err = %v, want ErrTooLarge naming DecryptOptions.MaxCandidateKeys", n, err)
	}
	// The same set through a key function is capped too.
	kf := KeyFunc(func(*Header) (any, error) { return over, nil })
	if _, _, err := DecryptCompact(noKid, kf, opts(0)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("key function returning the set: err = %v, want ErrTooLarge", err)
	}
	// A kid narrows the candidates to one.
	withKid, err := EncryptCompact([]byte("secret"), A128KW, A128GCM, lastKey, &Header{KeyID: fmt.Sprint("k", n-1)})
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := DecryptCompact(withKid, over, opts(0)); err != nil || string(pt) != "secret" {
		t.Fatalf("with kid: %q, %v", pt, err)
	}
	// Many keys sharing one kid are capped as well.
	same := set(n, func(int) string { return "dup" })
	dupKid, err := EncryptCompact([]byte("secret"), A128KW, A128GCM, lastKey, &Header{KeyID: "dup"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecryptCompact(dupKid, same, opts(0)); !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), `"kid" "dup"`) {
		t.Fatalf("%d keys with one kid: err = %v, want ErrTooLarge naming the kid", n, err)
	}
	for _, tc := range []struct {
		max int
		ok  bool
	}{
		{0, false},
		{DefaultMaxCandidateKeys, false},
		{n, true},
		{-1, true},
	} {
		pt, _, err := DecryptCompact(noKid, over, opts(tc.max))
		if tc.ok && (err != nil || string(pt) != "secret") {
			t.Errorf("MaxCandidateKeys %d: %q, %v", tc.max, pt, err)
		}
		if !tc.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("MaxCandidateKeys %d: err = %v, want ErrTooLarge", tc.max, err)
		}
	}
	// At the default cap the keys are tried and the last one opens it.
	atCap := set(DefaultMaxCandidateKeys, distinct)
	tok, err := EncryptCompact([]byte("secret"), A128KW, A128GCM, atCap.Keys[DefaultMaxCandidateKeys-1].Key.([]byte), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := DecryptCompact(tok, atCap, opts(0)); err != nil || string(pt) != "secret" {
		t.Fatalf("%d keys, no kid: %q, %v", DefaultMaxCandidateKeys, pt, err)
	}

	// A JSON JWE whose first recipient is over the cap (no kid) and whose
	// second names its key: the first is skipped, the second opens it.
	j, err := Encrypt([]byte("secret"), &EncryptOptions{Encryption: A128GCM},
		Recipient{Algorithm: A128KW, Key: make([]byte, 16), Header: &Header{}},
		Recipient{Algorithm: A128KW, Key: lastKey, Header: &Header{KeyID: fmt.Sprint("k", n-1)}})
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := j.Decrypt(over, opts(0)); err != nil || string(pt) != "secret" {
		t.Fatalf("capped recipient then a good one: %q, %v", pt, err)
	}
}
