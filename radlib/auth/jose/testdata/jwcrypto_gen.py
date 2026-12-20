# Generates jwcrypto.json: tokens made by jwcrypto (Python) for every
# algorithm pair this package supports. Go's TestJWCrypto checks them.
# With JOSE_CHECK=file it instead checks tokens Go wrote (see TestJWCryptoReverse).
# Run with a venv that has jwcrypto: python3 -I jwcrypto_gen.py > jwcrypto.json
import json, os, sys
from jwcrypto import jwk, jws, jwe

def keys():
    return {
        "rsa": jwk.JWK.generate(kty="RSA", size=2048),
        "p256": jwk.JWK.generate(kty="EC", crv="P-256"),
        "p384": jwk.JWK.generate(kty="EC", crv="P-384"),
        "p521": jwk.JWK.generate(kty="EC", crv="P-521"),
        "ed": jwk.JWK.generate(kty="OKP", crv="Ed25519"),
        "x25519": jwk.JWK.generate(kty="OKP", crv="X25519"),
        "oct16": jwk.JWK.generate(kty="oct", size=128),
        "oct24": jwk.JWK.generate(kty="oct", size=192),
        "oct32": jwk.JWK.generate(kty="oct", size=256),
        "oct64": jwk.JWK.generate(kty="oct", size=512),
        "oct48": jwk.JWK.generate(kty="oct", size=384),
        "pw": jwk.JWK.from_password("correct horse battery staple"),
    }

SIG = {"HS256": "oct64", "HS384": "oct64", "HS512": "oct64", "RS256": "rsa", "RS384": "rsa",
       "RS512": "rsa", "PS256": "rsa", "PS384": "rsa", "PS512": "rsa", "ES256": "p256",
       "ES384": "p384", "ES512": "p521", "EdDSA": "ed"}
KM = {"RSA1_5": "rsa", "RSA-OAEP": "rsa", "RSA-OAEP-256": "rsa", "A128KW": "oct16",
      "A192KW": "oct24", "A256KW": "oct32", "A128GCMKW": "oct16", "A192GCMKW": "oct24",
      "A256GCMKW": "oct32", "PBES2-HS256+A128KW": "pw", "PBES2-HS384+A192KW": "pw",
      "PBES2-HS512+A256KW": "pw"}
for c in ["p256", "p384", "p521", "x25519"]:
    for a in ["ECDH-ES", "ECDH-ES+A128KW", "ECDH-ES+A192KW", "ECDH-ES+A256KW"]:
        KM[a + "/" + c] = c
ENC = ["A128CBC-HS256", "A192CBC-HS384", "A256CBC-HS512", "A128GCM", "A192GCM", "A256GCM"]
DIRLEN = {"A128CBC-HS256": "oct32", "A192CBC-HS384": "oct48", "A256CBC-HS512": "oct64",
          "A128GCM": "oct16", "A192GCM": "oct24", "A256GCM": "oct32"}

def gen():
    ks = keys()
    out = {"keys": {n: json.loads(k.export()) for n, k in ks.items()}, "jws": [], "jwe": []}
    for alg, kn in SIG.items():
        payload = "payload for " + alg
        s = jws.JWS(payload.encode())
        s.add_signature(ks[kn], None, json.dumps({"alg": alg, "kid": kn}))
        out["jws"].append({"alg": alg, "key": kn, "payload": payload, "token": s.serialize(compact=True)})
    allowed = list(jwe.default_allowed_algs) + ["RSA1_5"]
    for name, kn in list(KM.items()) + [("dir/" + e, DIRLEN[e]) for e in ENC]:
        alg = name.split("/")[0]
        for enc in ENC:
            if alg == "dir" and not name.endswith(enc):
                continue
            pt = "plaintext for %s %s" % (name, enc)
            hdr = {"alg": alg, "enc": enc}
            if alg.startswith("PBES2"):
                hdr["p2c"] = 2000
            for zip_ in ([False, True] if enc == "A128GCM" else [False]):
                if zip_:
                    hdr["zip"] = "DEF"
                e = jwe.JWE(pt.encode(), json.dumps(hdr), algs=allowed)
                e.add_recipient(ks[kn])
                out["jwe"].append({"alg": alg, "enc": enc, "key": kn, "plaintext": pt, "token": e.serialize(compact=True)})
    json.dump(out, sys.stdout, indent=0)

def check(path):
    d = json.load(open(path))
    ks = {n: jwk.JWK(**k) for n, k in d["keys"].items()}
    bad = 0
    allowed = list(jwe.default_allowed_algs) + ["RSA1_5"]
    for t in d["jws"]:
        s = jws.JWS()
        s.deserialize(t["token"])
        try:
            s.verify(ks[t["key"]], alg=t["alg"])
            assert s.payload.decode() == t["payload"]
        except Exception as e:
            bad += 1
            print("JWS", t["alg"], e)
    for t in d["jwe"]:
        e = jwe.JWE(algs=allowed)
        try:
            e.deserialize(t["token"], key=ks[t["key"]])
            assert e.payload.decode() == t["plaintext"], e.payload
        except Exception as ex:
            bad += 1
            print("JWE", t["alg"], t["enc"], repr(ex))
    print("checked", len(d["jws"]) + len(d["jwe"]), "bad", bad)
    sys.exit(1 if bad else 0)

if os.environ.get("JOSE_CHECK"):
    check(os.environ["JOSE_CHECK"])
else:
    gen()
