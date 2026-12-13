package jose

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// countPBES2 replaces the PBES2 derivation used by Decrypt with one that
// only counts its calls and the iterations asked for, so the tests do
// not depend on timing. The fake key never unwraps, so every PBES2
// recipient fails as it would with a wrong password.
func countPBES2(t *testing.T) (calls, iters *int) {
	t.Helper()
	calls, iters = new(int), new(int)
	old := pbes2Derive
	pbes2Derive = func(alg string, ka keyAlg, password, salt []byte, count int) ([]byte, error) {
		*calls++
		*iters += count
		return make([]byte, ka.kwBytes), nil
	}
	t.Cleanup(func() { pbes2Derive = old })
	return calls, iters
}

// hostilePBES2 builds, by hand as an attacker would, a JSON JWE with n
// PBES2 recipients, each asking for p2c iterations.
func hostilePBES2(t *testing.T, n, p2c int) *JWE {
	t.Helper()
	type rec struct {
		Header       map[string]any `json:"header"`
		EncryptedKey string         `json:"encrypted_key"`
	}
	recs := make([]rec, n)
	for i := range recs {
		recs[i] = rec{
			Header:       map[string]any{"alg": PBES2_HS256_A128, "p2s": b64Encode(bytes.Repeat([]byte{byte(i)}, 16)), "p2c": p2c},
			EncryptedKey: b64Encode(make([]byte, 24)),
		}
	}
	doc, err := json.Marshal(map[string]any{
		"protected":  b64Encode([]byte(`{"enc":"A128GCM"}`)),
		"recipients": recs,
		"iv":         b64Encode(make([]byte, 12)),
		"ciphertext": b64Encode([]byte("x")),
		"tag":        b64Encode(make([]byte, 16)),
	})
	if err != nil {
		t.Fatal(err)
	}
	j, err := ParseJWE(doc)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// TestPBES2DefaultBudget is issue #114: with default options, a JSON JWE
// with many PBES2 recipients made Decrypt run PBKDF2 once per recipient
// before anything was authenticated. With default options the total is
// now DefaultMaxPBES2Total (two derivations at DefaultMaxPBES2Count),
// and a token with more than DefaultMaxRecipients recipients is refused
// before any key work.
func TestPBES2DefaultBudget(t *testing.T) {
	calls, iters := countPBES2(t)
	opts := &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}}

	j := hostilePBES2(t, 16, DefaultMaxPBES2Count)
	_, _, err := j.Decrypt("wrong", opts)
	if err == nil {
		t.Fatal("hostile token decrypted")
	}
	if *calls > 2 || *iters > 2*DefaultMaxPBES2Count {
		t.Errorf("16 recipients at p2c %d: %d derivations, %d iterations; want at most 2 and %d",
			DefaultMaxPBES2Count, *calls, *iters, 2*DefaultMaxPBES2Count)
	}
	if !strings.Contains(err.Error(), "PBES2") {
		t.Errorf("error %q does not name the PBES2 budget", err)
	}

	*calls, *iters = 0, 0
	j = hostilePBES2(t, 17, 1000)
	if _, _, err := j.Decrypt("wrong", opts); err == nil || !strings.Contains(err.Error(), "recipients") {
		t.Errorf("17 recipients: %v, want a recipient-count error", err)
	}
	if *calls != 0 {
		t.Errorf("17 recipients: %d derivations before the refusal, want 0", *calls)
	}
}

// TestPBES2TotalOption checks MaxPBES2Total and how its zero value
// follows MaxPBES2Count (DECISIONS.md, the 2026-12-09 ~10:40 AM CT limits
// line: zero means the default, negative means no limit).
func TestPBES2TotalOption(t *testing.T) {
	calls, iters := countPBES2(t)
	j := hostilePBES2(t, 10, 1000)
	for _, tc := range []struct {
		count, total int
		want         int // derivations run
	}{
		{0, 0, 10},      // 10*1000 is under DefaultMaxPBES2Total
		{0, 3500, 3},    // explicit total
		{0, 1000, 1},    // exactly one fits
		{0, 999, 0},     // not even one
		{0, -1, 10},     // no total
		{1500, 0, 3},    // zero total = 2*MaxPBES2Count = 3000
		{-1, 0, 10},     // no per-derivation cap and zero total: no total
		{-1, 2000, 2},   // an explicit total still applies
		{1000, 1000, 1}, // both positive
	} {
		*calls, *iters = 0, 0
		_, _, err := j.Decrypt("wrong", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}, MaxPBES2Count: tc.count, MaxPBES2Total: tc.total})
		if err == nil {
			t.Fatalf("%+v: hostile token decrypted", tc)
		}
		if *calls != tc.want {
			t.Errorf("MaxPBES2Count %d, MaxPBES2Total %d: %d derivations, want %d (%v)", tc.count, tc.total, *calls, tc.want, err)
		}
		if spent := tc.want < 10; spent != strings.Contains(err.Error(), "over the limit") {
			t.Errorf("MaxPBES2Count %d, MaxPBES2Total %d: error %q", tc.count, tc.total, err)
		}
	}
}

// TestMaxRecipientsOption: zero is DefaultMaxRecipients, a positive value
// is the cap, a negative value is no cap.
func TestMaxRecipientsOption(t *testing.T) {
	calls, _ := countPBES2(t)
	for _, tc := range []struct {
		n, max  int
		refused bool
	}{
		{DefaultMaxRecipients, 0, false},
		{DefaultMaxRecipients + 1, 0, true},
		{3, 2, true},
		{3, 3, false},
		{100, -1, false},
	} {
		*calls = 0
		j := hostilePBES2(t, tc.n, 1)
		_, _, err := j.Decrypt("wrong", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}, MaxRecipients: tc.max})
		refused := err != nil && strings.Contains(err.Error(), "recipients, more than")
		if refused != tc.refused || (refused && *calls != 0) || (!refused && *calls != tc.n) {
			t.Errorf("%d recipients, MaxRecipients %d: %v after %d derivations", tc.n, tc.max, err, *calls)
		}
	}
}

// TestPBES2BudgetNormalTokens: ordinary multi-recipient tokens still
// decrypt with default options, Decrypt stops at the first recipient
// that opens the token, and a spent PBES2 budget does not stop a later
// non-PBES2 recipient from opening it.
func TestPBES2BudgetNormalTokens(t *testing.T) {
	kw := bytes.Repeat([]byte{7}, 16)
	j, err := Encrypt([]byte("hello"), &EncryptOptions{Encryption: A128GCM},
		Recipient{Algorithm: PBES2_HS256_A128, Key: "alice", PBES2Count: 1000},
		Recipient{Algorithm: A128KW, Key: bytes.Repeat([]byte{1}, 16)},
		Recipient{Algorithm: PBES2_HS512_A256, Key: "bob", PBES2Count: 2000},
		Recipient{Algorithm: PBES2_HS256_A128, Key: "carol", PBES2Count: 1000},
		Recipient{Algorithm: A128KW, Key: kw},
	)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := j.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if j, err = ParseJWE(doc); err != nil {
		t.Fatal(err)
	}
	pbes := []string{PBES2_HS256_A128, PBES2_HS512_A256}
	for _, pw := range []string{"alice", "bob", "carol"} {
		pt, _, err := j.Decrypt(pw, &DecryptOptions{KeyAlgorithms: pbes})
		if err != nil || string(pt) != "hello" {
			t.Errorf("%s: %q, %v", pw, pt, err)
		}
	}
	// The PBES2 recipients use kw as a password and fail; a total that
	// fits only the first leaves the second and third untried, and the
	// last recipient (A128KW) still opens the token.
	all := append([]string{A128KW}, pbes...)
	if pt, _, err := j.Decrypt(kw, &DecryptOptions{KeyAlgorithms: all, MaxPBES2Total: 1000}); err != nil || string(pt) != "hello" {
		t.Errorf("A128KW after a spent PBES2 budget: %q, %v", pt, err)
	}

	calls, _ := countPBES2(t)
	if _, _, err := j.Decrypt("dave", &DecryptOptions{KeyAlgorithms: pbes, MaxPBES2Total: 2500}); err == nil || !strings.Contains(err.Error(), "over the limit of 2500") {
		t.Errorf("wrong password, spent budget: %v", err)
	}
	if *calls != 2 { // alice's 1000 fits, bob's 2000 does not and is skipped, carol's 1000 fits
		t.Errorf("wrong password, MaxPBES2Total 2500: %d derivations, want 2", *calls)
	}
}

// TestPBES2BudgetStopsAtFirstSuccess: Decrypt derives no more keys once a
// recipient has opened the token.
func TestPBES2BudgetStopsAtFirstSuccess(t *testing.T) {
	recs := make([]Recipient, 5)
	for i := range recs {
		recs[i] = Recipient{Algorithm: PBES2_HS256_A128, Key: "pw", PBES2Count: 1000}
	}
	j, err := Encrypt([]byte("hi"), &EncryptOptions{Encryption: A128GCM}, recs...)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	old := pbes2Derive
	pbes2Derive = func(alg string, ka keyAlg, password, salt []byte, count int) ([]byte, error) {
		n++
		return pbes2Key(alg, ka, password, salt, count)
	}
	defer func() { pbes2Derive = old }()
	if pt, _, err := j.Decrypt("pw", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}}); err != nil || string(pt) != "hi" || n != 1 {
		t.Errorf("%q, %v after %d derivations; want 1", pt, err, n)
	}
}

// TestPBES2BudgetDefaultCounts decrypts a real token with two recipients
// at DefaultPBES2Count, the count Encrypt uses, with default options: it
// must fit the default total even when the password matches the last one.
func TestPBES2BudgetDefaultCounts(t *testing.T) {
	if testing.Short() {
		t.Skip("runs PBKDF2 at the default count")
	}
	j, err := Encrypt([]byte("hey"), &EncryptOptions{Encryption: A128GCM},
		Recipient{Algorithm: PBES2_HS256_A128, Key: "one"},
		Recipient{Algorithm: PBES2_HS256_A128, Key: "two"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if pt, _, err := j.Decrypt("two", &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}}); err != nil || string(pt) != "hey" {
		t.Errorf("%q, %v", pt, err)
	}
}

// TestPBES2LimitsErrTooLarge checks that every limit error from Decrypt
// matches ErrTooLarge: the recipient-count refusal, the spent PBES2
// total and a PBES2 count over MaxPBES2Count (#114 comment 4161).
func TestPBES2LimitsErrTooLarge(t *testing.T) {
	countPBES2(t)
	opts := &DecryptOptions{KeyAlgorithms: []string{PBES2_HS256_A128}}
	for _, tc := range []struct {
		name string
		j    *JWE
		opts *DecryptOptions
	}{
		{"recipients", hostilePBES2(t, DefaultMaxRecipients+1, 1000), opts},
		{"total", hostilePBES2(t, 3, 1000), &DecryptOptions{KeyAlgorithms: opts.KeyAlgorithms, MaxPBES2Total: 1500}},
		{"count", hostilePBES2(t, 1, 2000), &DecryptOptions{KeyAlgorithms: opts.KeyAlgorithms, MaxPBES2Count: 1000}},
	} {
		if _, _, err := tc.j.Decrypt("wrong", tc.opts); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v, want ErrTooLarge", tc.name, err)
		}
	}
	// A wrong password within every limit is not ErrTooLarge.
	if _, _, err := hostilePBES2(t, 2, 1000).Decrypt("wrong", opts); err == nil || errors.Is(err, ErrTooLarge) {
		t.Errorf("wrong password within the limits: %v", err)
	}
}
