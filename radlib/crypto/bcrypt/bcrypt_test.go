package bcrypt

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
)

// Known hashes. The "U*U" set and the 8-bit set are the test vectors of
// Openwall's crypt_blowfish (wrapper.c, public domain), which match
// OpenBSD's; "allmine" and the 57-byte password are from
// golang.org/x/crypto/bcrypt's tests (BSD-3-Clause, see NOTICE). Each was
// also checked with PHP 8.3's crypt().
var vectors = []struct{ password, hash string }{
	{"U*U", "$2a$05$CCCCCCCCCCCCCCCCCCCCC.E5YPO9kmyuRGyh0XouQYb4YMJKvyOeW"},
	{"U*U*", "$2a$05$CCCCCCCCCCCCCCCCCCCCC.VGOzA784oUp/Z0DY336zx7pLYAy0lwK"},
	{"U*U*U", "$2a$05$CCCCCCCCCCCCCCCCCCCCC.Bw3BobdGs1SFsKsRLIx9rC4T.Q7DtEm"},
	{"", "$2a$05$CCCCCCCCCCCCCCCCCCCCC.7uG0VCzI2bS7j6ymqJi9CdcdxiRTWNy"},
	// The Openwall vector's password is 92 bytes; its first 72 give the
	// same hash, which is what any bcrypt computes.
	{"0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", "$2a$05$abcdefghijklmnopqrstuu5s2v8.iXieOjg/.AySBTTZIIVFJeBui"},
	{"\xa3", "$2y$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq"},
	{"\xa3", "$2b$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq"},
	{"\xff\xff\xa3", "$2y$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e"},
	{"\xff\xff\xa3", "$2b$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e"},
	{"\xff\xa334\xff\xff\xff\xa3345", "$2y$05$/OK.fbVrR/bpIqNJ5ianF.o./n25XVfn6oAPaUvHe.Csk4zRfsYPi"},
	{"allmine", "$2a$10$XajjQvNhvvRt5GSeFk1xFeyqRrsxkhBkUiQeg0dt.wU1qD4aFDcga"},
	{"012345678901234567890123456789012345678901234567890123456", "$2a$10$XajjQvNhvvRt5GSeFk1xFe5l47dONXg781AmZtd869sO8zfsHuw7C"},
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		if testing.Short() && v.hash[5] == '0' && v.hash[4] == '1' {
			continue
		}
		if err := CompareHashAndPassword([]byte(v.hash), []byte(v.password)); err != nil {
			t.Errorf("%q %s: %v", v.password, v.hash, err)
		}
		p, err := parse([]byte(v.hash))
		if err != nil {
			t.Fatal(err)
		}
		if got := generate([]byte(v.password), p.salt, p.cost, p.minor); string(got) != v.hash {
			t.Errorf("generate %q: got %s, want %s", v.password, got, v.hash)
		}
		if err := CompareHashAndPassword([]byte(v.hash), []byte(v.password+"x")); err != ErrMismatchedHashAndPassword && len(v.password) < MaxPasswordLen {
			t.Errorf("%q+x: got %v, want mismatch", v.password, err)
		}
	}
}

// testdata/php-crypt.txt holds hashes from PHP's crypt() (Openwall
// crypt_blowfish); php-crypt.php regenerates it.
func TestPHPCrypt(t *testing.T) {
	f, err := os.Open("testdata/php-crypt.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		pwHex, hash, _ := strings.Cut(line, " ")
		var pw []byte
		if pwHex != "-" {
			if pw, err = hex.DecodeString(pwHex); err != nil {
				t.Fatal(err)
			}
		}
		if err := CompareHashAndPassword([]byte(hash), pw); err != nil {
			t.Errorf("%s %s: %v", pwHex, hash, err)
		}
		n++
	}
	if n < 50 {
		t.Fatalf("only %d hashes read", n)
	}
}

func TestGenerate(t *testing.T) {
	pw := []byte("correct horse battery staple")
	h, err := GenerateFromPassword(pw, MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 60 || !bytes.HasPrefix(h, []byte("$2b$04$")) {
		t.Fatalf("bad hash %s", h)
	}
	if err := CompareHashAndPassword(h, pw); err != nil {
		t.Fatal(err)
	}
	if err := CompareHashAndPassword(h, []byte("Correct horse battery staple")); err != ErrMismatchedHashAndPassword {
		t.Fatalf("got %v", err)
	}
	h2, _ := GenerateFromPassword(pw, MinCost)
	if bytes.Equal(h, h2) {
		t.Fatal("same salt twice")
	}
	if c, err := Cost(h); c != MinCost || err != nil {
		t.Fatalf("Cost = %d, %v", c, err)
	}
	if !testing.Short() {
		h, _ = GenerateFromPassword(pw, 0)
		if c, _ := Cost(h); c != DefaultCost {
			t.Fatalf("cost 0 gave %d, want DefaultCost", c)
		}
	}
	if _, err := GenerateFromPassword(pw, 32); err != InvalidCostError(32) {
		t.Fatalf("cost 32: got %v", err)
	}
}

func TestPasswordTooLong(t *testing.T) {
	pw := bytes.Repeat([]byte("a"), 73)
	if _, err := GenerateFromPassword(pw, MinCost); err != ErrPasswordTooLong {
		t.Fatalf("generate: got %v", err)
	}
	if _, err := GenerateFromPassword(pw[:72], MinCost); err != nil {
		t.Fatalf("72 bytes: %v", err)
	}
	// A hash of the first 72 bytes made elsewhere does not let a longer
	// password in.
	h := generate(pw[:72], make([]byte, 16), MinCost, 'b')
	if err := CompareHashAndPassword(h, pw); err != ErrPasswordTooLong {
		t.Fatalf("compare: got %v", err)
	}
	if err := CompareHashAndPassword(h, pw[:72]); err != nil {
		t.Fatalf("compare 72: %v", err)
	}
}

const good = "$2b$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3e"

func TestBadHashes(t *testing.T) {
	tests := []struct {
		hash string
		want error
	}{
		{"", ErrHashTooShort},
		{"$2a$10$fooo", ErrHashTooShort},
		{good[:59], ErrHashTooShort},
		{good + "x", ErrMalformedHash},
		{"%" + good[1:], InvalidHashPrefixError('%')},
		{"$3" + good[2:], HashVersionTooNewError('3')},
		{"$2c" + good[3:], ErrMalformedHash},
		{"$2x" + good[3:], ErrUnsupported},
		{"$2$05$/OK.fbVrR/bpIqNJ5ianF.CE5elHaaO4EbggVDjb8P19RukzXSM3ex", ErrUnsupported},
		{"$2b$32" + good[6:], InvalidCostError(32)},
		{"$2b$03" + good[6:], InvalidCostError(3)},
		{"$2b$99" + good[6:], InvalidCostError(99)},
		{"$2b$-5" + good[6:], ErrMalformedHash},
		{"$2b$5$" + good[6:], ErrMalformedHash},
		{"$2b$05!" + good[7:], ErrMalformedHash},
		{good[:10] + "*" + good[11:], ErrMalformedHash},
		{good[:50] + "=" + good[51:], ErrMalformedHash},
		{good[:50] + "\r" + good[51:], ErrMalformedHash},
		{good[:10] + "\n" + good[11:], ErrMalformedHash},
		{"$2b$17" + good[6:], ErrTooLarge},
		{"$2b$31" + good[6:], ErrTooLarge},
	}
	for _, tt := range tests {
		err := CompareHashAndPassword([]byte(tt.hash), []byte("x"))
		if !errors.Is(err, tt.want) {
			t.Errorf("%q: got %v, want %v", tt.hash, err, tt.want)
		}
	}
	if !errors.Is(CompareHashAndPassword([]byte("$2x"+good[3:]), nil), errors.ErrUnsupported) {
		t.Error("ErrUnsupported does not match errors.ErrUnsupported")
	}
	if c, err := Cost([]byte("$2b$31" + good[6:])); c != 31 || err != nil {
		t.Errorf("Cost: %d %v", c, err)
	}
}

func TestMaxCostOption(t *testing.T) {
	h := []byte("$2b$06" + good[6:])
	if err := CompareHashAndPasswordWith(h, []byte("x"), &CompareOptions{MaxCost: 5}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	if err := CompareHashAndPasswordWith(h, []byte("x"), &CompareOptions{MaxCost: 6}); err != ErrMismatchedHashAndPassword {
		t.Fatalf("got %v", err)
	}
	if err := CompareHashAndPasswordWith([]byte("$2b$32"+good[6:]), []byte("x"), &CompareOptions{MaxCost: 99}); err != InvalidCostError(32) {
		t.Fatalf("got %v", err)
	}
}

// Comparing must not write into the caller's password slice (x/crypto
// issue golang/go#20425).
func TestNoSideEffects(t *testing.T) {
	src := []byte("passw0rd123456")
	_ = CompareHashAndPassword([]byte(good), src[:8])
	if string(src) != "passw0rd123456" {
		t.Fatalf("password buffer changed: %q", src)
	}
}

func BenchmarkCost10(b *testing.B) {
	h := []byte("$2a$10$XajjQvNhvvRt5GSeFk1xFeyqRrsxkhBkUiQeg0dt.wU1qD4aFDcga")
	for b.Loop() {
		_ = CompareHashAndPassword(h, []byte("allmine"))
	}
}

// Openwall crypt_blowfish (and so PHP and glibc's libxcrypt) computes
// "$2a$" differently from "$2b$" for a few 8-bit passwords, as a guard
// against its old sign-extension bug. This package follows OpenBSD and
// golang.org/x/crypto, where "$2a$" is "$2b$", so that one hash does not
// match. Pinned so a change here is deliberate.
func TestCryptBlowfish2aSafety(t *testing.T) {
	h := []byte("$2a$05$/OK.fbVrR/bpIqNJ5ianF.nqd1wy.pTMdcvrRWxyiGL2eMz.2a85.")
	if err := CompareHashAndPassword(h, []byte("\xff\xff\xa3")); err != ErrMismatchedHashAndPassword {
		t.Fatalf("got %v", err)
	}
}
