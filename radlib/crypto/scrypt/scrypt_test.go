package scrypt

import (
	"encoding/hex"
	"os/exec"
	"strings"
	"testing"
)

// RFC 7914 section 12 vectors (the largest, N = 1<<20, is skipped in
// short mode).
var vectors = []struct {
	pass, salt string
	N, r, p    int
	want       string
}{
	{"", "", 16, 1, 1, "77d6576238657b203b19ca42c18a0497f16b4844e3074ae8dfdffa3fede21442fcd0069ded0948f8326a753a0fc81f17e8d3e0fb2e0d3628cf35e20c38d18906"},
	{"password", "NaCl", 1024, 8, 16, "fdbabe1c9d3472007856e7190d01e9fe7c6ad7cbc8237830e77376634b3731622eaf30d92e22a3886ff109279d9830dac727afb94a83ee6d8360cbdfa2cc0640"},
	{"pleaseletmein", "SodiumChloride", 16384, 8, 1, "7023bdcb3afd7348461c06cd81fd38ebfda8fbba904f8e3ea9b543f6545da1f2d5432955613f0fcf62d49705242a9af9e61e85dc0d651e40dfcf017b45575887"},
	{"pleaseletmein", "SodiumChloride", 1048576, 8, 1, "2101cb9b6a511aaeaddbbe09cf70f881ec568d574a2ffd4dabe5ee9820adaa478e56fd8f4ba5d09ffa1c6d927c40f4c337304049e8a952fbcbf45c6fa77a41a4"},
}

func TestRFC7914(t *testing.T) {
	for _, v := range vectors {
		if v.N > 1<<16 && testing.Short() {
			continue
		}
		got, err := Key([]byte(v.pass), []byte(v.salt), v.N, v.r, v.p, 64)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(got) != v.want {
			t.Errorf("N=%d: got %x", v.N, got)
		}
	}
}

func TestOpenSSL(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	out, err := exec.Command(py, "-c", `
import hashlib
for N,r,p,n in [(2,1,1,1),(4,2,3,33),(256,3,2,100),(1024,1,1,64),(64,16,1,7)]:
    print(N,r,p,n,hashlib.scrypt(b"pw\x00x", salt=b"salty salt", n=N, r=r, p=p, dklen=n).hex())
`).Output()
	if err != nil {
		t.Skip(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var N, r, p, n int
		var want string
		f := strings.Fields(l)
		N, r, p, n, want = atoi(f[0]), atoi(f[1]), atoi(f[2]), atoi(f[3]), f[4]
		got, err := Key([]byte("pw\x00x"), []byte("salty salt"), N, r, p, n)
		if err != nil || hex.EncodeToString(got) != want {
			t.Errorf("%s: got %x, %v", l, got, err)
		}
	}
}

func atoi(s string) (n int) {
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return
}

func TestBadParams(t *testing.T) {
	for _, c := range [][3]int{{0, 8, 1}, {3, 8, 1}, {1, 8, 1}, {16, 0, 1}, {16, 8, 0}, {16, 1 << 20, 1 << 12}} {
		if _, err := Key(nil, nil, c[0], c[1], c[2], 32); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
}
