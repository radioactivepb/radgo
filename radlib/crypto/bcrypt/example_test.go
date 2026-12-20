package bcrypt_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/crypto/bcrypt"
)

func Example() {
	password := []byte("correct horse battery staple")
	// Use DefaultCost or higher in real code; MinCost keeps this fast.
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(hash), string(hash[:4]))

	fmt.Println(bcrypt.CompareHashAndPassword(hash, password))
	err = bcrypt.CompareHashAndPassword(hash, []byte("wrong"))
	fmt.Println(errors.Is(err, bcrypt.ErrMismatchedHashAndPassword))
	// Output:
	// 60 $2b$
	// <nil>
	// true
}

// A hash from PHP's password_hash ("$2y$") is read as is.
func ExampleCompareHashAndPassword() {
	hash := []byte("$2y$05$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq")
	fmt.Println(bcrypt.CompareHashAndPassword(hash, []byte("\xa3")))
	// Output: <nil>
}

// Hashes read from a database are untrusted: a cost above the limit is
// refused before any work is done.
func ExampleCompareHashAndPasswordWith() {
	hash := []byte("$2b$20$/OK.fbVrR/bpIqNJ5ianF.Sa7shbm4.OzKpvFnX1pQLmQW96oUlCq")
	err := bcrypt.CompareHashAndPassword(hash, []byte("x"))
	fmt.Println(errors.Is(err, bcrypt.ErrTooLarge))
	err = bcrypt.CompareHashAndPasswordWith(hash, []byte("x"), &bcrypt.CompareOptions{MaxCost: 12})
	fmt.Println(err)
	// Output:
	// true
	// bcrypt: cost above limit: cost 20, limit 12
}

func ExampleCost() {
	cost, err := bcrypt.Cost([]byte("$2a$10$XajjQvNhvvRt5GSeFk1xFeyqRrsxkhBkUiQeg0dt.wU1qD4aFDcga"))
	fmt.Println(cost, err)
	// Output: 10 <nil>
}

// Passwords over 72 bytes are an error, not silently shortened.
func ExampleGenerateFromPassword_tooLong() {
	_, err := bcrypt.GenerateFromPassword(make([]byte, 73), bcrypt.DefaultCost)
	fmt.Println(err)
	// Output: bcrypt: password length exceeds 72 bytes
}
