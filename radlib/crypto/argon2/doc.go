// Package argon2 implements the Argon2 memory-hard password hash and key
// derivation function, version 1.3 (RFC 9106), and its PHC string format
// for storing password hashes.
//
// For passwords, use Hash and Verify. Hash makes an Argon2id hash with a
// random salt and returns it as a PHC string, the format of the reference
// implementation (libargon2), libsodium's crypto_pwhash_str and PHP's
// password_hash:
//
//	encoded, err := argon2.Hash(password, nil) // nil: RFC 9106 defaults
//	if err != nil {
//		return err
//	}
//	// store encoded; later:
//	ok, err := argon2.Verify(attempt, encoded)
//	if err != nil {
//		return err // malformed, unsupported or over the limits
//	}
//	if ok && argon2.NeedsRehash(encoded, nil) {
//		encoded, err = argon2.Hash(attempt, nil) // upgrade the stored hash
//	}
//
// Verify reads "$argon2id$", "$argon2i$" and "$argon2d$" hashes with
// "v=19". Its cost parameters come from the stored string, which may have
// been written by an attacker, so Verify refuses memory over 64 MiB, more
// than 16 passes, more than 16 lanes, or memory times passes over 64 MiB
// × 4 before allocating anything (DefaultMaxMemory, DefaultMaxTime,
// DefaultMaxThreads, DefaultMaxWork); VerifyWith takes other limits. The hash is compared in constant time.
//
// For raw keys, IDKey (Argon2id) and Key (Argon2i) have the signatures and
// output of golang.org/x/crypto/argon2. They take the cost parameters as
// given, so bound them first if they come from outside.
//
// The default parameters (DefaultTime, DefaultMemory, DefaultThreads) are
// RFC 9106's second recommended option: 3 passes over 64 MiB in 4 lanes
// (about 0.35 s on the 4-core shared test machine; BenchmarkIDKeyT3M64MiBP4).
//
// # Limits
//
// The work Verify does is set by the stored hash. At the default limits a
// hostile hash can cost at most 64 MiB of memory and 64 MiB × 4 passes of
// work, about 1 s of CPU on the 4-core shared test machine (it fills
// about 200 MB/s on one core; more lanes spread the same work over more
// cores), per call. Hash and IDKey take the caller's own parameters and
// are not limited beyond what fits in memory.
//
//   - DefaultMaxMemory: m at most 65,536 KiB (64 MiB).
//   - DefaultMaxWork: m×t at most 262,144 KiB × passes (64 MiB × 4).
//     The lanes share the memory, so p does not multiply the work.
//   - DefaultMaxTime: t at most 16 passes (with less memory).
//   - DefaultMaxThreads: p at most 16 lanes (one goroutine each).
//   - MaxEncodedLen: the encoded hash at most 1024 bytes, so salt and
//     hash together at most 512 bytes.
//
// Over a limit is an error wrapping ErrTooLarge, returned before memory
// is allocated. An application that knows the parameters it writes
// should verify with VerifyWith and those parameters as the limits (see
// Example (PasswordDatabase)), so a changed database row cannot make a
// login cost more than a normal one. Raise the limits there before
// raising the parameters Hash uses. The defaults admit Hash's own
// defaults, PHP's password_hash defaults (64 MiB, t=4, p=1) and
// libsodium's interactive limits (64 MiB, t=2); libsodium's moderate
// (256 MiB) and sensitive (1 GiB) hashes need VerifyWith with MaxMemory
// and MaxWork raised.
//
// Not supported: Argon2 version 1.0 (PHC strings without "v="), the
// secret key and associated data inputs (and the "keyid" and "data" PHC
// fields), and more than 255 lanes. Argon2d is only verified, never made,
// as RFC 9106 recommends Argon2id for passwords. Memory is held as one
// allocation, so on 32-bit platforms at most 2 GiB is possible.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Checked against the RFC 9106 test
// vectors, the reference argon2 CLI and PHP's libargon2 and libsodium.
package argon2
