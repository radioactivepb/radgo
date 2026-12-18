package age

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type ageCCTVVector struct {
	name       string
	expect     string
	payload    string // hex SHA-256
	fileKey    []byte
	identities []string
	passphrase []string
	armored    bool
	file       []byte
}

func ageLoadCCTV(t *testing.T, path string) ageCCTVVector {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	v := ageCCTVVector{name: filepath.Base(path)}
	compressed := false
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			t.Fatal("no end of vector header")
		}
		line := string(b[:i])
		b = b[i+1:]
		if line == "" {
			break
		}
		k, val, ok := strings.Cut(line, ": ")
		if !ok {
			t.Fatalf("bad vector line %q", line)
		}
		switch k {
		case "expect":
			v.expect = val
		case "payload":
			v.payload = val
		case "file key":
			v.fileKey, _ = hex.DecodeString(val)
		case "identity":
			v.identities = append(v.identities, val)
		case "passphrase":
			v.passphrase = append(v.passphrase, val)
		case "armored":
			v.armored = val == "yes"
		case "compressed":
			compressed = val == "zlib"
		}
	}
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		b, err = io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
	}
	v.file = b
	return v
}

// TestCCTV runs every C2SP age test vector (testdata/README) that uses
// X25519 or scrypt; post-quantum (mlkem768x25519) vectors are skipped.
func TestCCTV(t *testing.T) {
	paths, err := filepath.Glob("testdata/cctv/*")
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, path := range paths {
		if filepath.Base(path) == "LICENSE" {
			continue
		}
		v := ageLoadCCTV(t, path)
		t.Run(v.name, func(t *testing.T) {
			var ids []Identity
			for _, s := range v.identities {
				if strings.HasPrefix(s, "AGE-SECRET-KEY-PQ-") {
					t.Skip("post-quantum identities are not supported")
				}
				id, err := ParseX25519Identity(s)
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			for _, p := range v.passphrase {
				id, err := NewScryptIdentity(p)
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			if len(ids) == 0 {
				id, _ := GenerateX25519Identity()
				ids = append(ids, id)
			}
			ran++
			ageCheckCCTV(t, v, ids)
		})
	}
	if ran < 100 {
		t.Fatalf("only %d vectors ran", ran)
	}
}

func ageCheckCCTV(t *testing.T, v ageCCTVVector, ids []Identity) {
	r, err := Decrypt(bytes.NewReader(v.file), ids...)
	var out []byte
	if err == nil {
		out, err = io.ReadAll(r)
	}
	var want error
	switch v.expect {
	case "success":
	case "no match":
		want = ErrNoIdentityMatch
	case "HMAC failure":
		want = ErrHeaderMAC
	case "header failure":
		want = ErrInvalidHeader
	case "payload failure":
		want = ErrCorruptPayload
	case "armor failure":
		want = ErrInvalidArmor
	default:
		t.Fatalf("unknown expect %q", v.expect)
	}
	if want == nil && err != nil {
		t.Fatalf("got %v, want success", err)
	}
	if want == ErrInvalidArmor && errors.Is(err, ErrInvalidHeader) &&
		!bytes.HasPrefix(bytes.TrimLeft(v.file, " \t\r\n"), []byte("-----")) {
		// Decrypt reads input that does not start with "-----" as a
		// binary file, so armor with leading garbage is a header error.
		want = ErrInvalidHeader
	}
	if want != nil && !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	if v.payload != "" {
		sum := sha256.Sum256(out)
		if got := hex.EncodeToString(sum[:]); got != v.payload {
			t.Errorf("payload hash %s, want %s (%d bytes released)", got, v.payload, len(out))
		}
	}

	// Round trips the README allows: armor, header, and STREAM.
	file := v.file
	if v.armored && v.expect != "armor failure" {
		dec, err := io.ReadAll(&armorReader{r: bufio.NewReader(bytes.NewReader(file))})
		if err != nil {
			t.Fatalf("armor: %v", err)
		}
		var re bytes.Buffer
		a := NewArmorWriter(&re)
		a.Write(dec)
		a.Close()
		norm := strings.TrimSpace(strings.ReplaceAll(string(file), "\r\n", "\n"))
		if strings.TrimSpace(re.String()) != norm {
			t.Errorf("armor does not round-trip")
		}
		file = dec
	}
	if v.expect == "header failure" || v.expect == "armor failure" {
		return
	}
	br := bufio.NewReader(bytes.NewReader(file))
	h, err := parseHeader(br)
	if err != nil {
		t.Fatalf("header: %v", err)
	}
	var hdr bytes.Buffer
	hdr.WriteString(intro)
	for _, s := range h.stanzas {
		writeStanza(&hdr, s)
	}
	hdr.WriteString("---")
	if !bytes.Equal(hdr.Bytes(), h.macInput) {
		t.Errorf("header does not round-trip")
	}
	if v.expect != "success" {
		return
	}
	rest, _ := io.ReadAll(br)
	nonce, payload := rest[:nonceLen], rest[nonceLen:]
	plain, err := io.ReadAll(newStreamReader(payloadKey(v.fileKey, nonce), bytes.NewReader(payload)))
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	w := newStreamWriter(payloadKey(v.fileKey, nonce), &enc)
	w.Write(plain)
	w.Close()
	if !bytes.Equal(enc.Bytes(), payload) {
		t.Errorf("STREAM does not round-trip")
	}
}
