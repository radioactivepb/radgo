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
// been written by an attacker, so Verify refuses memory over 1 GiB, more
// than 16 passes or more than 64 lanes before allocating anything
// (DefaultMaxMemory, DefaultMaxTime, DefaultMaxThreads); VerifyWith takes
// other limits. The hash is compared in constant time.
//
// For raw keys, IDKey (Argon2id) and Key (Argon2i) have the signatures and
// output of golang.org/x/crypto/argon2. They take the cost parameters as
// given, so bound them first if they come from outside.
//
// The default parameters (DefaultTime, DefaultMemory, DefaultThreads) are
// RFC 9106's second recommended option: 3 passes over 64 MiB in 4 lanes
// (about 0.35 s on the 4-core shared test machine; BenchmarkIDKeyT3M64MiBP4).
//
// Not supported: Argon2 version 1.0 (PHC strings without "v="), the
// secret key and associated data inputs (and the "keyid" and "data" PHC
// fields), and more than 255 lanes. Argon2d is only verified, never made,
// as RFC 9106 recommends Argon2id for passwords. Memory is held as one
// allocation, so on 32-bit platforms at most 2 GiB is possible.
//
// # Status
//
// Experimental: checked against the RFC 9106 test vectors, the reference
// argon2 CLI and PHP's libargon2 and libsodium, awaiting its review pass
// (radlib #341).
package argon2
