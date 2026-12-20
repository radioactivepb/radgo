package jose

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Tokens from jwcrypto 1.6.3 (testdata/jwcrypto_gen.py).
type jwcryptoData struct {
	Keys map[string]json.RawMessage `json:"keys"`
	JWS  []struct {
		Alg     string `json:"alg"`
		Key     string `json:"key"`
		Payload string `json:"payload"`
		Token   string `json:"token"`
	} `json:"jws"`
	JWE []struct {
		Alg       string `json:"alg"`
		Enc       string `json:"enc"`
		Key       string `json:"key"`
		Plaintext string `json:"plaintext"`
		Token     string `json:"token"`
	} `json:"jwe"`
}

func loadJWCrypto(t *testing.T) (*jwcryptoData, map[string]*Key) {
	var d jwcryptoData
	if err := json.Unmarshal(readTestdata(t, "jwcrypto.json"), &d); err != nil {
		t.Fatal(err)
	}
	keys := map[string]*Key{}
	for n, raw := range d.Keys {
		k, err := ParseKey(raw)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		keys[n] = k
	}
	return &d, keys
}

func TestJWCrypto(t *testing.T) {
	d, keys := loadJWCrypto(t)
	for _, v := range d.JWS {
		vk := keys[v.Key]
		if vk.Type() != "oct" {
			vk = vk.Public()
		}
		p, _, err := VerifyCompact(v.Token, vk, v.Alg)
		if err != nil || string(p) != v.Payload {
			t.Errorf("JWS %s: %v", v.Alg, err)
		}
	}
	for _, v := range d.JWE {
		var k any = keys[v.Key]
		if v.Key == "pw" {
			k = keys[v.Key].Key // the password bytes
		}
		pt, _, err := DecryptCompact(v.Token, k, &DecryptOptions{KeyAlgorithms: []string{v.Alg}})
		if err != nil || string(pt) != v.Plaintext {
			t.Errorf("JWE %s %s: %v", v.Alg, v.Enc, err)
		}
	}
}

// TestJWCryptoReverse has jwcrypto check tokens made here. Set JOSE_PY to a
// python3 with jwcrypto installed.
func TestJWCryptoReverse(t *testing.T) {
	py := os.Getenv("JOSE_PY")
	if py == "" {
		t.Skip("JOSE_PY not set")
	}
	d, keys := loadJWCrypto(t)
	out := jwcryptoData{Keys: d.Keys}
	for _, v := range d.JWS {
		tok, err := SignCompact([]byte(v.Payload), v.Alg, keys[v.Key], nil)
		if err != nil {
			t.Fatal(err)
		}
		v.Token = tok
		out.JWS = append(out.JWS, v)
	}
	for _, v := range d.JWE {
		var k any = keys[v.Key].Public()
		if keys[v.Key].Type() == "oct" {
			k = keys[v.Key].Key
		}
		j, err := Encrypt([]byte(v.Plaintext), &EncryptOptions{Encryption: v.Enc, Compress: v.Enc == A128GCM}, Recipient{Algorithm: v.Alg, Key: k, PBES2Count: 2000})
		if err != nil {
			t.Fatalf("%s %s: %v", v.Alg, v.Enc, err)
		}
		v.Token, _ = j.Compact()
		out.JWE = append(out.JWE, v)
	}
	f := filepath.Join(t.TempDir(), "go.json")
	b, _ := json.Marshal(out)
	os.WriteFile(f, b, 0o600)
	cmd := exec.Command(py, "-I", "testdata/jwcrypto_gen.py")
	cmd.Env = append(os.Environ(), "JOSE_CHECK="+f)
	res, err := cmd.CombinedOutput()
	t.Logf("%s", res)
	if err != nil {
		t.Fatal(err)
	}
}
