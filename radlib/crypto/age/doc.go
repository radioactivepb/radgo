// Package age encrypts and decrypts files in the age v1 format
// (C2SP age, https://age-encryption.org/v1), readable and writable by the
// age and rage tools: to X25519 public keys ("age1...") or with a
// passphrase (scrypt), in binary or ASCII-armored form.
//
// The payload is streamed in 64 KiB ChaCha20-Poly1305 chunks, so files
// of any size are encrypted and decrypted in constant memory, and the
// reader Decrypt returns only ever yields authenticated plaintext.
//
// # Quick start
//
//	identity, err := age.GenerateX25519Identity() // save identity.String()
//	recipient := identity.Recipient()             // share recipient.String()
//
//	w, err := age.Encrypt(file, recipient)
//	_, err = w.Write(data)
//	err = w.Close() // writes the last chunk; does not close file
//
//	r, err := age.Decrypt(file, identity) // armored files are detected
//	data, err := io.ReadAll(r)
//
// For a passphrase use NewScryptRecipient and NewScryptIdentity; for the
// text form, Encrypt into NewArmorWriter. ParseIdentities and
// ParseRecipients read age-keygen key files.
//
// Recipients and identities are safe for concurrent use, except for
// SetWorkFactor and SetMaxWorkFactor. Use a writer or a reader from one
// goroutine.
//
// # Limits
//
// Decrypt reads headers up to MaxHeaderSize and refuses scrypt work
// factors over DefaultMaxWorkFactor (ScryptIdentity.SetMaxWorkFactor),
// with errors wrapping ErrTooLarge. Decrypting with work factor N needs
// 2^(N+10) bytes of memory: 256 MiB at the default 18, 1 GiB at 20 (the
// default limit on 64-bit systems; 18 on 32-bit ones), so a hostile
// file can make Decrypt allocate that much. Errors wrap ErrInvalidHeader,
// ErrHeaderMAC, ErrNoIdentityMatch, ErrCorruptPayload or ErrInvalidArmor,
// matching the failure kinds of the age test vectors.
//
// Not supported: post-quantum (mlkem768x25519) and SSH recipients, and
// age plugins (custom Recipient and Identity types can add stanza types).
// scrypt work factors 21 and 22, which the age tool accepts, are refused
// because they need 2 GiB or more of memory.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// It passes all 128 X25519, scrypt, armor, header and STREAM
// vectors of the C2SP CCTV age test suite (testdata/README; the 19
// post-quantum vectors are skipped), and files were exchanged both ways
// with age 1.1.1 on Linux (X25519, scrypt, armored and binary, empty,
// one-chunk and multi-chunk). Pure Go; the tests also run on GitHub's
// Windows and macOS machines, without the exchange with age.
package age
