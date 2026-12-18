# Bug hunt 4: crypto/, auth/, encoding/ (AREA=crypto, worktree wt-crypto at main 99260141)

Timings were measured on a machine with a load average of about 38 (11 workers on 4 cores), so absolute times are inflated. The quadratic growth is what matters.

## CRYPTO-1: auth/jose: RSA JWKs have no maximum modulus size, so one Verify with an attacker-supplied "jwk" costs seconds of CPU

- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)

**What is wrong:** keyFromMembers (auth/jose/jwk.go:440, RSA case at :530-547) bounds the exponent but accepts a modulus of any length, and verifyBytes (auth/jose/sigalg.go:197, checkRSASize at :110) enforces only the 2048-bit minimum. RSA verification cost grows with the square of the modulus. crypto/cose bounds this deliberately (MaxRSABits = 16384, "keys often come from the other side"); jose does not.

**Trigger:** A JWS whose protected "jwk" header holds an RSA key with a 262144-bit modulus (a 100 KB token), verified with that header key, which is how DPoP proofs (RFC 9449) and ACME-style protocols use it. The same keys reach Verify through ParseKeySet and the KeySet that auth/oidc's RemoteKeySet fetches.

**Impact:** About 2.9 s of CPU per 100 KB token on this (heavily loaded) machine, growing quadratically: a 1 MB token is tens of seconds. That is an unauthenticated CPU DoS on any endpoint that verifies with a header key. e up to 2^31-1 multiplies the cost by about 3.

**Suggested fix:** Refuse RSA moduli over a maximum (16384 bits, as cose.MaxRSABits) in keyFromMembers, and add the same upper bound to checkRSASize so Go keys passed directly are covered too (signing, verifying, RSA key management in jwe.go).

**Evidence:** `auth/jose/zz_b4_crypto_test.go` (copied to repro-tests/auth/jose/zz_b4_crypto_test.go). `go test -count=1 -run TestB4 -v ./auth/jose`:

```
    zz_b4_crypto_test.go:32: 16384-bit modulus (token 6448 bytes): Verify took 18.368587ms, err jose: verification failed
    zz_b4_crypto_test.go:32: 65536-bit modulus (token 25563 bytes): Verify took 182.769007ms, err jose: verification failed
    zz_b4_crypto_test.go:32: 262144-bit modulus (token 102022 bytes): Verify took 2.899748688s, err jose: verification failed
    zz_b4_crypto_test.go:34: verifying one RS256 signature with a 262144-bit JWK modulus from a 102022-byte token took 2.899748688s
--- FAIL: TestB4HugeRSAModulusJWK (3.10s)
```

## CRYPTO-2: auth/webauthn: an attestation certificate with a huge RSA key costs seconds per registration (cose.VerifyWith has no RSA size cap)

- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)

**What is wrong:** cose.VerifyWith (crypto/cose/cose.go:372, RSA check at :414) enforces only a 2048-bit minimum. ParseKey caps COSE keys at MaxRSABits, but VerifyWith is also called with the public key of an x5c certificate the client sends: packed (auth/webauthn/attestation.go:152), android-key (:244) and tpm (:574). crypto/x509 parses certificates with any RSA size and does not check a certificate's own signature at parse time, so the attacker needs no private key for the modulus. The signature check runs before checkTrust, so AttestationRoots does not help.

**Trigger:** During any registration ceremony, send a packed attestationObject whose x5c leaf has a 262144-bit RSA key (alg RS256, any sig of the modulus length): a 66 KB attestationObject.

**Impact:** 3.8 s of CPU per registration request on this loaded machine, quadratic in the modulus. A client that can start registrations can tie up the RP's CPU.

**Suggested fix:** Bound the RSA modulus in cose.VerifyWith (reuse MaxRSABits, 16384), so every caller is covered. Optionally also refuse oversized certificate keys in stmtChain.

**Evidence:** `auth/webauthn/zz_b4_crypto_test.go` (copied to repro-tests/auth/webauthn/zz_b4_crypto_test.go). `go test -count=1 -run TestB4 -v ./auth/webauthn`:

```
    zz_b4_crypto_test.go:50: 16384-bit attestation key (attestationObject 4509 bytes): 12.812863ms, err webauthn: packed attestation: cose: signature verification failed
    zz_b4_crypto_test.go:50: 262144-bit attestation key (attestationObject 65950 bytes): 3.813450353s, err webauthn: packed attestation: cose: signature verification failed
    zz_b4_crypto_test.go:52: one registration with a 262144-bit attestation certificate key (65950-byte attestationObject) took 3.813450353s
--- FAIL: TestB4HugeRSAAttestationCert (3.83s)
```

## CRYPTO-3: crypto/ocsp: ParseResponseForCert runs each embedded responder certificate's signature check before checking the issuer signed it (CPU DoS)

- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)

**What is wrong:** When the issuer did not sign the response itself, ParseResponseForCert (crypto/ocsp/ocsp.go:211-257) loops over up to 8 certificates from the response and calls rc.CheckSignature(alg, TBS, sig) (:230) before rc.CheckSignatureFrom(issuer) (:233). The certificates and the signature are attacker-controlled, and crypto/x509 places no upper bound on their RSA key size. Each one with a huge modulus costs a full RSA verification, even though the issuer never signed it.

**Trigger:** Send an OCSP response with sigAlg sha256WithRSA, a signature the size of the modulus and 8 self-made certificates with 131072-bit RSA keys (each signed by a throwaway ECDSA key; no RSA private key needed): about 150 KB. The response comes from a stapled TLS handshake or an HTTP OCSP fetch, which an on-path attacker controls.

**Impact:** 6.3 s of CPU per response on this loaded machine, quadratic in the modulus (8 x 262144-bit keys would be about 4x more). Any TLS client or server that checks stapled or fetched OCSP responses with this package can be stalled.

**Suggested fix:** Check rc.CheckSignatureFrom(issuer) first (cheap: the issuer's key is trusted), and only then try rc as the signer of the response. Optionally also skip certificates whose RSA key is over 16384 bits.

**Evidence:** `crypto/ocsp/zz_b4_crypto_test.go` (copied to repro-tests/crypto/ocsp/zz_b4_crypto_test.go). `go test -count=1 -run TestB4 -v ./crypto/ocsp`:

```
    zz_b4_crypto_test.go:69: 149371-byte response with 8 131072-bit responder certificates: 6.254497762s, err ocsp: bad signature: x509: signature algorithm specifies an RSA public key, but have public key of type *ecdsa.PublicKey
    zz_b4_crypto_test.go:71: parsing one 149371-byte OCSP response took 6.254497762s
--- FAIL: TestB4HugeRSAResponderCerts (6.27s)
```

## CRYPTO-4: encoding/plist: Marshal(XML) silently replaces control characters and invalid UTF-8 in strings and keys with U+FFFD

- Severity: low
- Labels: bug
- Status: CONFIRMED (test)

**What is wrong:** writeXML (encoding/plist/xml.go:41 for strings, :94 for dict keys) escapes text with xml.EscapeText (escape, :31). EscapeText writes U+FFFD for any character XML 1.0 cannot hold (C0 controls other than tab, LF and CR, and invalid UTF-8) and returns no error, so Marshal succeeds and the value reads back changed. Two keys that differ only in such a character ("a\x01", "a\x02") both become "a\uFFFD", so a key is silently lost. The binary format keeps these strings, and Marshal's doc lists the XML limits it reports (dates outside 0000-9999) but not this one.

**Trigger:** plist.Marshal(map[string]any{"k": "a\x01b"}, plist.XML), then Unmarshal.

**Impact:** Silent data change (and silent key loss) on a Marshal/Unmarshal round trip, with no error.

**Suggested fix:** Return an error from Marshal(XML) for strings and keys that hold characters XML 1.0 cannot represent (as is done for out-of-range dates), and document it next to the date limit.

**Evidence:** `encoding/plist/zz_b4_crypto_test.go` (copied to repro-tests/encoding/plist/zz_b4_crypto_test.go). `go test -count=1 -run TestB4 -v ./encoding/plist`:

```
    zz_b4_crypto_test.go:34: "a\x01b" (key=false): Marshal(XML) succeeded but reads back as map["k":"a�b"]
    zz_b4_crypto_test.go:34: "a\x01b" (key=true): Marshal(XML) succeeded but reads back as map["a�b":"v"]
    zz_b4_crypto_test.go:34: "bad\xffutf8" (key=false): Marshal(XML) succeeded but reads back as map["k":"bad�utf8"]
    zz_b4_crypto_test.go:34: "nul\x00" (key=false): Marshal(XML) succeeded but reads back as map["k":"nul�"]
    ... (8 failures in all)
--- FAIL: TestB4XMLStringSilentlyChanged (0.00s)
```

## Hunt 3 fix check

Each hunt 3 repro test was copied into its package in the worktree and run with `go test -count=1 -run TestBughunt ./<pkg>`:

- encoding/cbor (#251, StringMaps rescan): PASS
- encoding/ini (#252 quote quadratic, Marshal invalid UTF-8, multi-line trailing blank): PASS
- encoding/sqlite (shared overflow amplification): PASS. The helper names had to be renamed because main's shared_cells_test.go now defines bhRecordText/bhSharedOverflowDB.
- encoding/toml (deep header keys): PASS
- encoding/yaml ("<<" key round trip): PASS
- crypto/ocsp (#250, stale response accepted): FAILS by design. #250 was closed with a documentation fix: ParseResponseForCert's doc and the package example now say the caller must check ThisUpdate/NextUpdate, and #297 (open idea) proposes a CheckFresh helper. This is a documented choice, not a regression.

Near misses checked: toml `[[deep.aot]]` headers followed by many keys, repeated deep `[[...]]` headers and deep inline tables (all linear). The ini stripComment fix covers single and double quotes (linear). A randomized yaml Marshal/Unmarshal round trip of keys and values built from about 80 special tokens ("<<", "~", ".nan", "0o17", NEL, U+2028, BOM, controls, "---" and so on) found no failures in 20,000 cases.

## Suspected (not filed)

- crypto/pkcs12: the iteration budget undercounts legacy 3DES decryption. kdf (pkcs12.go:670) runs one hash chain per 20 bytes of SHA-1 output, so a 24-byte 3DES key costs 2 chains plus 1 for the IV (3 x iterations), while decode/pbeCost charges 2. A file can do about 1.5x the documented MaxTotalIterations of work. Low impact.
- auth/oauth2 device.go:59-62: expires_in and interval come from JSON floats and are converted with time.Duration(x)*time.Second without range checks, so a huge expires_in wraps to a past Expiry and DeviceAccessToken reports expired_token at once. The server is the trusted AS, so this was not filed.
- encoding/plist: an XML `<dict>` whose only key is CF$UID with a non-negative integer reads back as a UID, so Marshal(XML) of map{"CF$UID": 5} round-trips as UID(5). This matches CoreFoundation and was not filed.

## Coverage

Read closely: auth/jose sigalg.go, jws.go, header.go, jwe.go (content/key algorithms, Decrypt, unwrapCEK, parse), keys.go (AES-KW, ECDH), jwk.go keyFromMembers (RSA); auth/jwt jwt.go; auth/webauthn webauthn.go, authdata.go, attestation.go; auth/oidc Verify/HalfHash; auth/oauth2 ParseRedirect, loopback.go, device.go; crypto/cose; crypto/minisign verify/key parsing; crypto/pkcs12 decode/budget/kdf/decrypt; crypto/pkcs8 DecryptPKCS8; crypto/ocsp signature path; encoding/cbor decode.go (wellFormed, any, array/map/struct decoding, time); encoding/plist xml.go and binary.go decoder; encoding/ini ini.go; encoding/vcard encode.go and decode.go line/param handling.
Timing probes: yaml (20 hostile shapes at 0.1 to 6.4 MB: all linear) and toml (deep-header variants).
Not reached: encoding/sqlite (beyond the hunt 3 check), encoding/desktopentry, encoding/urilist, encoding/toml encode, encoding/cbor encode/stream, crypto/scrypt, blake2b, md4, chacha20poly1305 (differential-tested in hunt 3).
Fuzzing: short runs were started but were not practical at this load (plist FuzzUnmarshal made 7 execs in 45 s), so they were stopped.

Model: Opus 5.5 (claude-opus-5-5).
