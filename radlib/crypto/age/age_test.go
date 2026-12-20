package age

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The CCTV vectors' identity; ageTestPub is what age-keygen -y (age
// 1.1.1) prints for it.
const (
	ageTestSecret = "AGE-SECRET-KEY-1EGTZVFFV20835NWYV6270LXYVK2VKNX2MMDKWYKLMGR48UAWX40Q2P2LM0"
	ageTestPub    = "age1xmwwc06ly3ee5rytxm9mflaz2u56jjj36s0mypdrwsvlul66mv4q47ryef"
)

func ageEncrypt(t testing.TB, plain []byte, armor bool, rs ...Recipient) []byte {
	t.Helper()
	var buf bytes.Buffer
	var dst io.Writer = &buf
	var a io.WriteCloser
	if armor {
		a = NewArmorWriter(&buf)
		dst = a
	}
	w, err := Encrypt(dst, rs...)
	if err != nil {
		t.Fatal(err)
	}
	// Uneven writes cross chunk boundaries.
	for p := plain; len(p) > 0; {
		n := min(len(p), 1+rand.IntN(70000))
		if _, err := w.Write(p[:n]); err != nil {
			t.Fatal(err)
		}
		p = p[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("Write after Close succeeded")
	}
	if a != nil {
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func ageDecrypt(file []byte, ids ...Identity) ([]byte, error) {
	r, err := Decrypt(bytes.NewReader(file), ids...)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestAgeKeyStrings(t *testing.T) {
	id, err := ParseX25519Identity(ageTestSecret)
	if err != nil {
		t.Fatal(err)
	}
	if id.String() != ageTestSecret {
		t.Errorf("identity String = %s", id)
	}
	if got := id.Recipient().String(); got != ageTestPub {
		t.Errorf("recipient = %s, want %s", got, ageTestPub)
	}
	r, err := ParseX25519Recipient(ageTestPub)
	if err != nil || r.String() != ageTestPub {
		t.Fatalf("ParseX25519Recipient: %v %v", r, err)
	}
	gen, _ := GenerateX25519Identity()
	if back, err := ParseX25519Identity(gen.String()); err != nil || back.String() != gen.String() {
		t.Errorf("generated identity does not round-trip: %v", err)
	}
	bad := []string{
		"", "age1", strings.ToUpper(ageTestPub), ageTestPub[:len(ageTestPub)-1] + "q",
		ageTestSecret, // a secret key is not a recipient
		"age1" + strings.Repeat("q", 60),
	}
	for _, s := range bad {
		if _, err := ParseX25519Recipient(s); err == nil {
			t.Errorf("ParseX25519Recipient(%q) succeeded", s)
		}
	}
	for _, s := range []string{strings.ToLower(ageTestSecret), ageTestPub, "AGE-SECRET-KEY-PQ-1QQQQQQ"} {
		if _, err := ParseX25519Identity(s); err == nil {
			t.Errorf("ParseX25519Identity(%q) succeeded", s)
		}
	}
}

func TestAgeRoundTrip(t *testing.T) {
	id1, _ := GenerateX25519Identity()
	id2, _ := GenerateX25519Identity()
	other, _ := GenerateX25519Identity()
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 2 * chunkSize, 3*chunkSize + 17} {
		plain := make([]byte, size)
		for i := range plain {
			plain[i] = byte(i * 7)
		}
		for _, armor := range []bool{false, true} {
			file := ageEncrypt(t, plain, armor, id1.Recipient(), id2.Recipient())
			for _, id := range []*X25519Identity{id1, id2} {
				got, err := ageDecrypt(file, other, id)
				if err != nil || !bytes.Equal(got, plain) {
					t.Fatalf("size %d armor %v: %v", size, armor, err)
				}
			}
			if _, err := ageDecrypt(file, other); !errors.Is(err, ErrNoIdentityMatch) {
				t.Errorf("wrong identity: %v", err)
			}
		}
	}
}

func TestAgeArmorFormat(t *testing.T) {
	id, _ := GenerateX25519Identity()
	file := ageEncrypt(t, make([]byte, 1000), true, id.Recipient())
	lines := strings.Split(strings.TrimSuffix(string(file), "\n"), "\n")
	if lines[0] != armorHeader || lines[len(lines)-1] != armorFooter {
		t.Fatalf("bad armor frame: %q ... %q", lines[0], lines[len(lines)-1])
	}
	body := lines[1 : len(lines)-1]
	for i, l := range body {
		if len(l) != columns && i != len(body)-1 || len(l) > columns {
			t.Errorf("line %d is %d columns", i, len(l))
		}
	}
	// Whitespace around and CRLF line ends are accepted.
	crlf := "\r\n \t" + strings.ReplaceAll(string(file), "\n", "\r\n") + "\n\n "
	if _, err := ageDecrypt([]byte(crlf), id); err != nil {
		t.Errorf("CRLF armor: %v", err)
	}
	// An empty armor writer still writes a frame.
	var buf bytes.Buffer
	a := NewArmorWriter(&buf)
	a.Close()
	if buf.String() != armorHeader+"\n"+armorFooter+"\n" {
		t.Errorf("empty armor = %q", buf.String())
	}
}

func TestAgeScrypt(t *testing.T) {
	r, err := NewScryptRecipient("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(10)
	file := ageEncrypt(t, []byte("secret"), false, r)

	id, _ := NewScryptIdentity("hunter2")
	if got, err := ageDecrypt(file, id); err != nil || string(got) != "secret" {
		t.Fatalf("decrypt: %q %v", got, err)
	}
	wrong, _ := NewScryptIdentity("hunter3")
	if _, err := ageDecrypt(file, wrong); !errors.Is(err, ErrNoIdentityMatch) {
		t.Errorf("wrong passphrase: %v", err)
	}
	x, _ := GenerateX25519Identity()
	if _, err := ageDecrypt(file, x); !errors.Is(err, ErrNoIdentityMatch) {
		t.Errorf("X25519 identity on scrypt file: %v", err)
	}
	id.SetMaxWorkFactor(9)
	if _, err := ageDecrypt(file, id); !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrInvalidHeader) {
		t.Errorf("over max work factor: %v", err)
	}
	if _, err := Encrypt(io.Discard, r, x.Recipient()); err == nil {
		t.Error("scrypt with another recipient succeeded")
	}
	if _, err := NewScryptRecipient(""); err == nil {
		t.Error("empty passphrase accepted")
	}
	defer func() {
		if recover() == nil {
			t.Error("SetWorkFactor(21) did not panic")
		}
	}()
	r.SetWorkFactor(21)
}

func TestAgeCorruption(t *testing.T) {
	id, _ := GenerateX25519Identity()
	plain := make([]byte, 2*chunkSize+5)
	file := ageEncrypt(t, plain, false, id.Recipient())
	hdrEnd := bytes.Index(file, []byte("\n--- ")) + 5 + 43 + 1

	for _, cut := range []int{hdrEnd + nonceLen, hdrEnd + nonceLen + 10, len(file) - 1, len(file) - 6} {
		if _, err := ageDecrypt(file[:cut], id); !errors.Is(err, ErrCorruptPayload) {
			t.Errorf("truncated at %d: %v", cut, err)
		}
	}
	if _, err := ageDecrypt(file[:hdrEnd+3], id); !errors.Is(err, ErrInvalidHeader) {
		t.Errorf("missing nonce: %v", err)
	}
	if _, err := ageDecrypt(append(bytes.Clone(file), 0), id); !errors.Is(err, ErrCorruptPayload) {
		t.Errorf("trailing byte: %v", err)
	}
	flip := bytes.Clone(file)
	flip[len(flip)-20] ^= 1
	got, err := ageDecrypt(flip, id)
	if !errors.Is(err, ErrCorruptPayload) || len(got) != 2*chunkSize {
		t.Errorf("flipped last chunk: %d bytes, %v", len(got), err)
	}
	extra := bytes.Replace(file, []byte("-> X25519 "), []byte("-> X25519 extra "), 1)
	if _, err := ageDecrypt(extra, id); !errors.Is(err, ErrInvalidHeader) {
		t.Errorf("extra argument: %v", err)
	}
	// Adding a stanza breaks the header MAC.
	grease := bytes.Clone(file)
	j := bytes.Index(grease, []byte("\n-> X25519")) + 1
	grease = append(grease[:j:j], append([]byte("-> grease x\n\n"), grease[j:]...)...)
	if _, err := ageDecrypt(grease, id); !errors.Is(err, ErrHeaderMAC) {
		t.Errorf("added stanza: %v", err)
	}
}

func TestAgeHeaderLimit(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(intro)
	for b.Len() <= MaxHeaderSize {
		b.WriteString("-> grease " + strings.Repeat("a", 200) + "\n\n")
	}
	id, _ := GenerateX25519Identity()
	if _, err := Decrypt(&b, id); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge header: %v", err)
	}
	long := intro + "-> " + strings.Repeat("a", MaxHeaderSize)
	if _, err := Decrypt(strings.NewReader(long), id); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge line: %v", err)
	}
}

func TestAgeKeyFiles(t *testing.T) {
	ids, err := ParseIdentities(strings.NewReader("# comment\n\n  " + ageTestSecret + "  \r\n"))
	if err != nil || len(ids) != 1 {
		t.Fatalf("ParseIdentities: %v", err)
	}
	rs, err := ParseRecipients(strings.NewReader("# alice\n" + ageTestPub + "\n"))
	if err != nil || len(rs) != 1 {
		t.Fatalf("ParseRecipients: %v", err)
	}
	for _, in := range []string{"", "# only a comment\n", "ssh-ed25519 AAAA\n", ageTestPub + "\n"} {
		if _, err := ParseIdentities(strings.NewReader(in)); err == nil {
			t.Errorf("ParseIdentities(%q) succeeded", in)
		}
	}
	if _, err := ParseRecipients(strings.NewReader(ageTestSecret)); err == nil {
		t.Error("ParseRecipients took a secret key")
	}
	big := strings.Repeat("#"+strings.Repeat("x", 99)+"\n", MaxKeyFileSize/100+1) + ageTestSecret
	if _, err := ParseIdentities(strings.NewReader(big)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big key file: %v", err)
	}
}

// FuzzAgeDecrypt feeds files to Decrypt with the CCTV vectors' X25519
// identity and a passphrase, starting from the vectors themselves.
func FuzzAgeDecrypt(f *testing.F) {
	paths, _ := filepath.Glob("testdata/cctv/*")
	for _, p := range paths {
		b, _ := os.ReadFile(p)
		if i := bytes.Index(b, []byte("\n\n")); i >= 0 && !bytes.Contains(b[:i], []byte("compressed:")) {
			f.Add(b[i+2:])
		}
	}
	x, err := ParseX25519Identity(ageTestSecret)
	if err != nil {
		f.Fatal(err)
	}
	s, _ := NewScryptIdentity("password")
	s.SetMaxWorkFactor(4) // keep each input fast
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := Decrypt(bytes.NewReader(data), x, s)
		if err != nil {
			return
		}
		io.Copy(io.Discard, r)
	})
}

// FuzzAgeArmor checks that the armor reader decodes what the writer
// writes, and never fails without ErrInvalidArmor on other input.
func FuzzAgeArmor(f *testing.F) {
	f.Add([]byte("hello"), []byte(armorHeader+"\naGVsbG8=\n"+armorFooter+"\n"))
	f.Fuzz(func(t *testing.T, data, armored []byte) {
		var buf bytes.Buffer
		a := NewArmorWriter(&buf)
		a.Write(data)
		a.Close()
		got, err := io.ReadAll(&armorReader{r: newAgeBufReader(&buf)})
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("round trip: %v", err)
		}
		if _, err := io.ReadAll(&armorReader{r: newAgeBufReader(bytes.NewReader(armored))}); err != nil && !errors.Is(err, ErrInvalidArmor) {
			t.Fatalf("error %v does not wrap ErrInvalidArmor", err)
		}
	})
}

func newAgeBufReader(r io.Reader) *bufio.Reader { return bufio.NewReader(r) }

func TestAgeScryptWorkFactorArg(t *testing.T) {
	id, _ := NewScryptIdentity("hunter2")
	salt := b64.EncodeToString(make([]byte, 16))
	body := make([]byte, fileKeyLen+16)
	for w, tooLarge := range map[string]bool{
		"21": true, "100": true, "99999999999999999999": true,
		"": false, "0": false, "07": false, "1x": false, "-1": false, "+5": false,
	} {
		_, err := id.Unwrap([]*Stanza{{Type: "scrypt", Args: []string{salt, w}, Body: body}})
		if !errors.Is(err, ErrInvalidHeader) || errors.Is(err, ErrTooLarge) != tooLarge {
			t.Errorf("work factor %q: %v (want ErrTooLarge %v)", w, err, tooLarge)
		}
	}
	want := 20
	if strconv.IntSize == 32 {
		want = 18
	}
	if DefaultMaxWorkFactor != want {
		t.Errorf("DefaultMaxWorkFactor = %d on %d-bit, want %d", DefaultMaxWorkFactor, strconv.IntSize, want)
	}
}

// Go's base64 decoder skips '\r', which the format forbids inside a
// stanza body or the MAC.
func TestAgeHeaderCRInBase64(t *testing.T) {
	x, _ := GenerateX25519Identity()
	file := ageEncrypt(t, []byte("secret"), false, x.Recipient())
	if _, err := ageDecrypt(file, x); err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(file), "\n")
	for i, prefix := range map[int]string{2: "", 3: "--- "} {
		if !strings.HasPrefix(lines[i], prefix) || len(lines[i]) < len(prefix)+10 {
			t.Fatalf("line %d is %q", i, lines[i])
		}
		bad := slices.Clone(lines)
		at := len(prefix) + 5
		bad[i] = bad[i][:at] + "\r" + bad[i][at:]
		if _, err := ageDecrypt([]byte(strings.Join(bad, "")), x); !errors.Is(err, ErrInvalidHeader) {
			t.Errorf("CR in line %d: %v, want ErrInvalidHeader", i, err)
		}
	}
}
