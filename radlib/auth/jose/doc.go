// Package jose implements JSON Object Signing and Encryption: JSON Web Keys
// (RFC 7517, thumbprints from RFC 7638 and RFC 9278), JSON Web Signature
// (RFC 7515, unencoded payloads from RFC 7797), JSON Web Encryption
// (RFC 7516) and the algorithms of RFC 7518 and RFC 8037 that the Go
// standard library can back.
//
// Verification and decryption always take an explicit list of accepted
// algorithms, and a key is only used with algorithms that match its type,
// so "alg": "none" and algorithm-confusion tokens are rejected. Header
// objects with duplicate member names are rejected (RFC 7515 section 5.2).
//
// Supported algorithms:
//
//	JWS: HS256 HS384 HS512 RS256 RS384 RS512 PS256 PS384 PS512
//	     ES256 ES384 ES512 EdDSA (Ed25519) Ed25519
//	JWE key management: RSA1_5 (legacy; prefer RSA-OAEP) RSA-OAEP
//	     RSA-OAEP-256 RSA-OAEP-384 RSA-OAEP-512 A128KW A192KW A256KW dir
//	     ECDH-ES ECDH-ES+A128KW ECDH-ES+A192KW ECDH-ES+A256KW (P-256, P-384,
//	     P-521, X25519) A128GCMKW A192GCMKW A256GCMKW
//	     PBES2-HS256+A128KW PBES2-HS384+A192KW PBES2-HS512+A256KW
//	JWE content encryption: A128CBC-HS256 A192CBC-HS384 A256CBC-HS512
//	     A128GCM A192GCM A256GCM, with "zip": "DEF"
//
// # Limits on untrusted tokens
//
// Decrypt does key work before a token is authenticated, so anyone can
// send a token that makes it spend CPU. DecryptOptions bounds that work
// by default: MaxPBES2Count caps one PBKDF2 derivation, MaxPBES2Total caps
// the PBKDF2 iterations of the whole call, MaxRecipients caps how many
// recipients a JSON JWE may have (each one tried can cost an RSA or ECDH
// private-key operation and a pass over the ciphertext), and
// MaxCandidateKeys caps how many keys of a key set Decrypt tries for one
// recipient, which matters for a header with no "kid", where every key of
// the right type is a candidate. Zero means the default. A negative value
// removes a limit, which is safe only for tokens from trusted senders: a
// hostile JSON JWE can then keep Decrypt busy for minutes or hours, and
// one key derivation cannot be cancelled.
//
// Verify likewise refuses a JWS with more signatures than
// VerifyOptions.MaxSignatures (DefaultMaxSignatures when zero), before any
// key work, since each signature it tries can cost a key lookup and a
// public-key operation. For each signature it tries at most
// VerifyOptions.MaxCandidateKeys keys from a key set
// (DefaultMaxCandidateKeys when zero), which matters for a header with no
// "kid", where every key of the right type is a candidate. Over-limit
// errors wrap ErrTooLarge.
//
// # Contexts
//
// VerifyContext, DecryptContext, VerifyCompactContext and
// DecryptCompactContext take a context.Context: a KeyFuncContext key is
// called with it (for a JWKS fetch, for example), and the loop over
// signatures, recipients and candidate keys stops with an error wrapping
// ctx.Err() once it is done. Verify, Decrypt, VerifyCompact and
// DecryptCompact are the same calls with context.Background().
//
// ES256K, Ed448 and X448 are not supported: the standard library has no
// secp256k1 or Curve448.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package jose
