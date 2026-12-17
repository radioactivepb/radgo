package argon2_test

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/v2/crypto/argon2"
)

func Example() {
	password := []byte("correct horse battery staple")
	// nil means the RFC 9106 defaults (64 MiB, 3 passes, 4 lanes); small
	// parameters keep this example fast.
	params := &argon2.Params{Memory: 1024, Time: 1, Threads: 1}
	encoded, err := argon2.Hash(password, params)
	if err != nil {
		panic(err)
	}
	fmt.Println(strings.Join(strings.Split(encoded, "$")[:4], "$"))

	ok, err := argon2.Verify(password, encoded)
	fmt.Println(ok, err)
	ok, err = argon2.Verify([]byte("wrong"), encoded)
	fmt.Println(ok, err)
	// Output:
	// $argon2id$v=19$m=1024,t=1,p=1
	// true <nil>
	// false <nil>
}

// A hash from PHP's password_hash or libsodium verifies as is.
func ExampleVerify() {
	encoded := "$argon2id$v=19$m=182,t=2,p=1$SjlLWGp3N24xeWRRUEJGZw$3Du8a+Wxba2SXVx+DQ3N8tO4ezObwPIboHYQo60WeNo"
	password := []byte("\x65\x23\x17\x02\x1a\x84\x44\xb5\xc0\x6c\xf3\xa8\x13\x3c\x91\x5f\x66\x53\x9a\x40\x9e\xe0\x12\x94\x3c\x87\x35\x52\xf1")
	fmt.Println(argon2.Verify(password, encoded))
	// Output: true <nil>
}

// A stored hash that asks for too much memory is refused before any is
// allocated; VerifyWith raises the limit for hashes you made yourself.
func ExampleVerifyWith() {
	encoded := "$argon2id$v=19$m=4194304,t=1,p=4$c29tZXNhbHQ$ZVrRXqxlLcWfcXCnMyv0m4Rpvh/bnCi7"
	_, err := argon2.Verify([]byte("password"), encoded)
	fmt.Println(errors.Is(err, argon2.ErrTooLarge))
	fmt.Println(err)
	// Output:
	// true
	// argon2: hash parameters above limit: m=4194304 KiB, limit 1048576
}

func ExampleNeedsRehash() {
	old := "$argon2i$v=19$m=4096,t=3,p=1$c29tZXNhbHQ$ZVrRXqxlLcWfcXCnMyv0m4Rpvh/bnCi7"
	fmt.Println(argon2.NeedsRehash(old, nil))
	// Output: true
}

func ExampleIDKey() {
	// Derive a 32-byte key; the salt must be random and stored with it.
	salt := []byte("use crypto/rand for a real salt!")
	key := argon2.IDKey([]byte("password"), salt, 1, 64*1024, 4, 32)
	fmt.Println(len(key))
	// Output: 32
}
