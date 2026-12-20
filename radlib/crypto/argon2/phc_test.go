package argon2

import (
	"bufio"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testdata/php-argon2.txt holds hashes from PHP's password_hash
// (libargon2) and libsodium; php-argon2.php regenerates it. Several have
// p > 1 and m not a multiple of 4p.
func TestPHPHashes(t *testing.T) {
	f, err := os.Open("testdata/php-argon2.txt")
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
		pwHex, h, _ := strings.Cut(line, " ")
		var pw []byte
		if pwHex != "-" {
			if pw, err = hex.DecodeString(pwHex); err != nil {
				t.Fatal(err)
			}
		}
		ok, err := Verify(pw, h)
		if !ok || err != nil {
			t.Errorf("%s %s: %v %v", pwHex, h, ok, err)
		}
		if ok, err := Verify(append(pw, 'x'), h); ok || err != nil {
			t.Errorf("%s+x %s: %v %v", pwHex, h, ok, err)
		}
		// Re-encoding the parsed hash gives the same string.
		d, _ := decode(h)
		if got := encode(d.mode, d.memory, d.time, d.threads, d.salt, d.key); got != h {
			t.Errorf("re-encoded %s as %s", h, got)
		}
		n++
	}
	if n < 40 {
		t.Fatalf("only %d hashes read", n)
	}
}

// Every type through Verify: the reference CLI vectors in vectors_test.go
// (password "password", salt "somesalt"), written as PHC strings.
func TestVerifyAllTypes(t *testing.T) {
	seen := map[int]bool{}
	for _, v := range testVectors {
		if v.memory > 1024 {
			continue
		}
		key, _ := hex.DecodeString(v.hash)
		h := encode(v.mode, v.memory, v.time, uint32(v.threads), []byte("somesalt"), key)
		ok, err := Verify([]byte("password"), h)
		if !ok || err != nil {
			t.Errorf("%s: %v %v", h, ok, err)
		}
		if ok, err := Verify([]byte("passwore"), h); ok || err != nil {
			t.Errorf("%s wrong password: %v %v", h, ok, err)
		}
		seen[v.mode] = true
	}
	if len(seen) != 3 {
		t.Fatalf("types covered: %v", seen)
	}
}

func TestHashRoundTrip(t *testing.T) {
	p := &Params{Time: 1, Memory: 64, Threads: 2}
	pw := []byte("correct horse battery staple")
	h, err := Hash(pw, p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=2$") {
		t.Fatalf("bad prefix: %s", h)
	}
	if ok, err := Verify(pw, h); !ok || err != nil {
		t.Fatalf("verify: %v %v", ok, err)
	}
	if ok, err := Verify([]byte("wrong"), h); ok || err != nil {
		t.Fatalf("wrong password: %v %v", ok, err)
	}
	h2, _ := Hash(pw, p)
	if h == h2 {
		t.Fatal("same salt twice")
	}
	d, _ := decode(h)
	if len(d.salt) != DefaultSaltLen || len(d.key) != DefaultKeyLen {
		t.Fatalf("salt %d key %d", len(d.salt), len(d.key))
	}
	if NeedsRehash(h, p) {
		t.Error("NeedsRehash with same params")
	}
	for _, q := range []*Params{nil, {Time: 2, Memory: 64, Threads: 2}, {Time: 1, Memory: 128, Threads: 2},
		{Time: 1, Memory: 64, Threads: 1}, {Time: 1, Memory: 64, Threads: 2, KeyLen: 16},
		{Time: 1, Memory: 64, Threads: 2, SaltLen: 32}} {
		if !NeedsRehash(h, q) {
			t.Errorf("NeedsRehash(%+v) = false", q)
		}
	}
	if !NeedsRehash("$argon2i$v=19$m=64,t=1,p=2$c29tZXNhbHQ$AAAAAAAA", p) || !NeedsRehash("junk", p) {
		t.Error("NeedsRehash false for argon2i or junk")
	}
}

func TestHashDefaults(t *testing.T) {
	if testing.Short() {
		t.Skip("64 MiB")
	}
	h, err := Hash([]byte("pw"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") || NeedsRehash(h, nil) {
		t.Fatalf("defaults: %s", h)
	}
	if ok, err := Verify([]byte("pw"), h); !ok || err != nil {
		t.Fatalf("verify: %v %v", ok, err)
	}
}

func TestHashBadParams(t *testing.T) {
	for _, p := range []*Params{
		{Memory: 31, Threads: 4},
		{Memory: 64, SaltLen: 7},
		{Memory: 64, KeyLen: 3},
		{Memory: 64, KeyLen: 600},
	} {
		if _, err := Hash(nil, p); err == nil {
			t.Errorf("%+v: no error", p)
		}
	}
}

// okHash is the argon2id m=64,t=1,p=1 CLI vector from vectors_test.go.
const okHash = "$argon2id$v=19$m=64,t=1,p=1$c29tZXNhbHQ$ZVrRXqxlLcWfcXCnMyv0m4Rpvh/bnCi7"

func TestBadEncodings(t *testing.T) {
	r := strings.NewReplacer
	tests := []struct {
		h    string
		want error
	}{
		{"", ErrInvalidHash},
		{okHash[1:], ErrInvalidHash},
		{r("argon2id", "argon2x").Replace(okHash), ErrInvalidHash},
		{r("argon2id", "scrypt").Replace(okHash), ErrInvalidHash},
		{r("v=19", "v=16").Replace(okHash), ErrUnsupported},
		{r("$v=19", "").Replace(okHash), ErrUnsupported},
		{r("v=19", "v=019").Replace(okHash), ErrInvalidHash},
		{r("v=19", "x=19").Replace(okHash), ErrInvalidHash},
		{r("p=1", "p=1,keyid=AAAA").Replace(okHash), ErrUnsupported},
		{r("p=1", "p=1,data=AAAA").Replace(okHash), ErrUnsupported},
		{r("p=1", "p=1,x=1").Replace(okHash), ErrInvalidHash},
		{r("m=64,t=1,p=1", "t=1,m=64,p=1").Replace(okHash), ErrInvalidHash},
		{r("m=64", "m=064").Replace(okHash), ErrInvalidHash},
		{r("m=64", "m=+64").Replace(okHash), ErrInvalidHash},
		{r("m=64", "m=").Replace(okHash), ErrInvalidHash},
		{r("m=64", "m=4294967296").Replace(okHash), ErrInvalidHash},
		{r("m=64", "m=7").Replace(okHash), ErrInvalidHash},
		{r("t=1", "t=0").Replace(okHash), ErrInvalidHash},
		{r("p=1", "p=0").Replace(okHash), ErrInvalidHash},
		{r("p=1", "p=16777216").Replace(okHash), ErrInvalidHash},
		{r("c29tZXNhbHQ", "c29tZXNhbHQ=").Replace(okHash), ErrInvalidHash},
		{r("c29tZXNhbHQ", "c29tZXNhbHR").Replace(okHash), ErrInvalidHash}, // non-canonical bits
		{r("c29tZXNhbHQ", "c29tZQ").Replace(okHash), ErrInvalidHash},      // 4-byte salt
		{r("c29tZXNhbHQ", "").Replace(okHash), ErrInvalidHash},
		{okHash[:strings.LastIndex(okHash, "$")+1] + "AAAA", ErrInvalidHash}, // 3-byte hash
		{okHash + "$", ErrInvalidHash},
		{r("c29tZXNh", "c29t\r\nZXNh").Replace(okHash), ErrInvalidHash},
		{okHash + strings.Repeat("A", MaxEncodedLen), ErrTooLarge},
		{r("m=64", "m=65537").Replace(okHash), ErrTooLarge},
		{r("t=1", "t=17").Replace(okHash), ErrTooLarge},
		{r("m=64,t=1,p=1", "m=1024,t=1,p=17").Replace(okHash), ErrTooLarge},
		// Each at its limit, but m×t over 64 MiB × 4 (review 1: 1 GiB ×
		// 16 passes × 64 lanes used to pass).
		{r("m=64,t=1", "m=65536,t=5").Replace(okHash), ErrTooLarge},
		{r("m=64,t=1", "m=16385,t=16").Replace(okHash), ErrTooLarge},
		{r("m=64,t=1,p=1", "m=1048576,t=16,p=64").Replace(okHash), ErrTooLarge},
		{r("m=64,t=1,p=1", "m=4294967295,t=4294967295,p=255").Replace(okHash), ErrTooLarge},
	}
	for _, tt := range tests {
		ok, err := Verify([]byte("password"), tt.h)
		if ok || !errors.Is(err, tt.want) {
			t.Errorf("%q: got %v %v, want %v", tt.h, ok, err, tt.want)
		}
	}
	if ok, err := Verify([]byte("password"), okHash); !ok || err != nil {
		t.Fatalf("okHash: %v %v", ok, err)
	}
	_, err := Verify(nil, r("v=19", "v=16").Replace(okHash))
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Error("ErrUnsupported does not match errors.ErrUnsupported")
	}
}

func TestVerifyOptions(t *testing.T) {
	h := "$argon2i$v=19$m=256,t=2,p=2$c29tZXNhbHQ$" + "x"
	h = strings.TrimSuffix(h, "x")
	key := deriveKey(argon2i, []byte("pw"), []byte("somesalt"), nil, nil, 2, 256, 2, 16)
	h += b64.EncodeToString(key)
	for _, tt := range []struct {
		opt  *VerifyOptions
		want error
	}{
		{nil, nil},
		{&VerifyOptions{MaxMemory: 255}, ErrTooLarge},
		{&VerifyOptions{MaxTime: 1}, ErrTooLarge},
		{&VerifyOptions{MaxThreads: 1}, ErrTooLarge},
		{&VerifyOptions{MaxWork: 511}, ErrTooLarge},
		{&VerifyOptions{MaxMemory: 256, MaxTime: 2, MaxThreads: 2, MaxWork: 512}, nil},
	} {
		ok, err := VerifyWith([]byte("pw"), h, tt.opt)
		if !errors.Is(err, tt.want) || ok != (tt.want == nil) {
			t.Errorf("%+v: %v %v", tt.opt, ok, err)
		}
	}
}

func TestKeyPanics(t *testing.T) {
	for _, f := range []func(){
		func() { IDKey(nil, nil, 0, 64, 1, 32) },
		func() { Key(nil, nil, 1, 64, 0, 32) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			f()
		}()
	}
	if k := IDKey(nil, nil, 1, 0, 1, 0); len(k) != 0 {
		t.Error("keyLen 0 gave bytes")
	}
	// m below 8p is raised to 8p, as in x/crypto.
	if a, b := IDKey([]byte("p"), []byte("saltsalt"), 1, 1, 2, 32), IDKey([]byte("p"), []byte("saltsalt"), 1, 16, 2, 32); string(a) == string(b) {
		t.Error("m=1 and m=16 should differ in H0")
	}
}

// Long tags use H' with several BLAKE2b blocks; check its length
// handling around the 64-byte boundary against the definition.
func TestHashPrimeLengths(t *testing.T) {
	for _, n := range []int{1, 4, 31, 32, 63, 64, 65, 95, 96, 97, 128, 1024, 1025} {
		out := make([]byte, n)
		hashPrime(out, []byte("input"))
		k := IDKey([]byte("pw"), []byte("saltsalt"), 1, 8, 1, uint32(n))
		if len(k) != n {
			t.Fatalf("len %d", len(k))
		}
		// A prefix of a longer H' is not the shorter H' (the length is hashed).
		if n > 1 {
			short := make([]byte, n-1)
			hashPrime(short, []byte("input"))
			if string(short) == string(out[:n-1]) {
				t.Errorf("H'(%d) is a prefix of H'(%d)", n-1, n)
			}
		}
	}
}

// On 32-bit platforms memory over 2 GiB cannot be one allocation: Verify
// must refuse it with ErrTooLarge whatever the limit, not overflow int.
func TestHugeMemory32(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skip("32-bit only")
	}
	h := strings.Replace(okHash, "m=64", "m=3145728", 1) // 3 GiB
	ok, err := VerifyWith([]byte("password"), h, &VerifyOptions{MaxMemory: math.MaxUint32})
	if ok || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v %v", ok, err)
	}
	if _, err := Hash(nil, &Params{Memory: 3 << 20}); err == nil {
		t.Fatal("Hash accepted 3 GiB on 32-bit")
	}
}

// The defaults admit Hash's own defaults and PHP's (64 MiB, t=4, p=1),
// and refuse a hash one pass over the work budget without doing any
// work.
func TestDefaultWorkBudget(t *testing.T) {
	salt := "$c29tZXNhbHQ$" + b64.EncodeToString(make([]byte, 32))
	for _, tt := range []struct {
		params string
		ok     bool
	}{
		{"m=65536,t=3,p=4", true},
		{"m=65536,t=4,p=1", true},
		{"m=32768,t=8,p=1", true},
		{"m=65536,t=5,p=1", false},
		{"m=32768,t=9,p=1", false},
		{"m=262144,t=3,p=1", false}, // libsodium moderate
	} {
		h := "$argon2id$v=19$" + tt.params + salt
		if !tt.ok {
			start := time.Now()
			_, err := Verify([]byte("pw"), h)
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("%s: %v, want ErrTooLarge", tt.params, err)
			}
			if d := time.Since(start); d > 50*time.Millisecond {
				t.Errorf("%s: refused after %v", tt.params, d)
			}
			continue
		}
		d, err := decode(h)
		if err != nil {
			t.Fatal(err)
		}
		if w := uint64(d.memory) * uint64(d.time); w > DefaultMaxWork || d.memory > DefaultMaxMemory || d.threads > DefaultMaxThreads {
			t.Errorf("%s: over the defaults", tt.params)
		}
	}
}
