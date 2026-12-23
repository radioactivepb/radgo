// Package bcrypt implements the bcrypt password hash of Provos and
// Mazieres ("A Future-Adaptable Password Scheme", USENIX 1999), as in
// OpenBSD.
//
// The API matches golang.org/x/crypto/bcrypt: GenerateFromPassword makes
// a hash to store, CompareHashAndPassword checks a password against it,
// and Cost reads the cost from a hash. Hashes are written in the "$2b$"
// format; "$2a$", "$2b$" and "$2y$" hashes are read, and compute the
// same way, as in OpenBSD and x/crypto. "$2$" and "$2x$" hashes are
// refused with an error wrapping ErrUnsupported.
//
//	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
//	if err != nil {
//		return err
//	}
//	// store hash; later:
//	err = bcrypt.CompareHashAndPassword(hash, attempt)
//	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
//		// wrong password
//	}
//
// For new systems prefer crypto/argon2, which has no password length
// limit and is memory-hard; bcrypt is here for existing hashes and for
// systems that require it.
//
// # Differences from golang.org/x/crypto/bcrypt
//
// Error messages start with "bcrypt:", and:
//
//   - Passwords longer than 72 bytes (MaxPasswordLen) are refused with
//     ErrPasswordTooLong by CompareHashAndPassword too, not cut to 72
//     bytes. Hashes made elsewhere from longer passwords therefore never
//     match; ask such users to reset, or pre-hash consistently.
//   - A stored hash is untrusted: CompareHashAndPassword refuses a cost
//     above DefaultMaxCost (16) with an error wrapping ErrTooLarge, before
//     any work. CompareHashAndPasswordWith raises the limit.
//   - A hash must be exactly 60 bytes; trailing bytes give
//     ErrMalformedHash. "$2$" (no minor version) is refused, since the
//     original bcrypt left the key's NUL out and x/crypto's reading of it
//     is wrong.
//   - Openwall crypt_blowfish, used by PHP and libxcrypt, computes "$2a$"
//     differently for a few passwords with bytes 0x80 and above, as a
//     guard against its old "$2x$" bug; such hashes do not match here.
//     Its "$2y$" hashes always match.
//
// # Limits
//
// The work CompareHashAndPassword does is set by the cost in the stored
// hash: 2^cost key expansions. DefaultMaxCost (16) is about 5 s of CPU on
// the shared test machine; each step up doubles it. A cost from 4 to 31
// is valid (MinCost, MaxCost); a valid cost above the limit is an error
// wrapping ErrTooLarge, before any work. Passwords are at most 72 bytes
// (MaxPasswordLen), hashes exactly 60. An application that knows the
// cost it writes should compare with CompareHashAndPasswordWith and
// CompareOptions.MaxCost set to that cost. GenerateFromPassword takes the
// caller's own cost and is not limited beyond MaxCost.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against the OpenBSD/Openwall
// test vectors, golang.org/x/crypto's vectors and PHP's crypt().
package bcrypt
