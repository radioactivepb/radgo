package jose

import "testing"

func FuzzParseKey(f *testing.F) {
	f.Add([]byte(`{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"}`))
	f.Add([]byte(`{"kty":"oct","k":"AAAA","key_ops":["sign"]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		k, err := ParseKey(b)
		if err != nil {
			return
		}
		if _, err := k.MarshalJSON(); err != nil {
			t.Fatal(err)
		}
		k.Thumbprint(0)
	})
}

func FuzzParseJWS(f *testing.F) {
	f.Add([]byte("eyJhbGciOiJFZERTQSJ9.RXhhbXBsZSBvZiBFZDI1NTE5IHNpZ25pbmc.hgyY0il_MGCjP0JzlnLWG1PPOt7-09PGcvMg3AIbQR6dWbhijcNR4ki4iylGjg5BhVsPt9g7sVvpAr_MuM0KAg"))
	f.Add([]byte(`{"payload":"$.02","protected":"eyJhbGciOiJIUzI1NiIsImI2NCI6ZmFsc2UsImNyaXQiOlsiYjY0Il19","signature":"A"}`))
	key := make([]byte, 64)
	f.Fuzz(func(t *testing.T, b []byte) {
		j, err := ParseJWS(b)
		if err != nil {
			return
		}
		j.Verify(key, &VerifyOptions{Algorithms: []string{HS256, HS512}})
		j.MarshalJSON()
		j.Compact()
	})
}

func FuzzParseJWE(f *testing.F) {
	f.Add([]byte("eyJhbGciOiJBMTI4S1ciLCJlbmMiOiJBMTI4R0NNIn0.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA.AAAAAAAAAAAAAAAA.AA.AAAAAAAAAAAAAAAAAAAAAA"))
	f.Add([]byte(`{"protected":"eyJlbmMiOiJBMTI4R0NNIn0","recipients":[{"header":{"alg":"A128KW"},"encrypted_key":"AA"}],"iv":"AA","ciphertext":"AA","tag":"AA"}`))
	key := make([]byte, 16)
	f.Fuzz(func(t *testing.T, b []byte) {
		j, err := ParseJWE(b)
		if err != nil {
			return
		}
		j.Decrypt(key, &DecryptOptions{KeyAlgorithms: []string{A128KW, Direct, A128GCMKW}})
		j.MarshalJSON()
	})
}
