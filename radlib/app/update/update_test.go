package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/compress/zstd"
	"git.radon.win/radon/radgo/radlib/crypto/minisign"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type server struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	hits  map[string]int
}

func newServer(t *testing.T) *server {
	s := &server{files: map[string][]byte{}, hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b, ok := s.files[r.URL.Path]
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) put(path string, b []byte) {
	s.mu.Lock()
	s.files[path] = b
	s.mu.Unlock()
}

func (s *server) hit(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func binaries() (v1, v2 []byte) {
	r := rand.New(rand.NewSource(7))
	v1 = make([]byte, 200000)
	r.Read(v1)
	v2 = append([]byte(nil), v1...)
	for i := 0; i < 30; i++ {
		v2[r.Intn(len(v2))] ^= 0x55
	}
	v2 = append(v2, []byte("new feature")...)
	return
}

type fixture struct {
	srv    *server
	key    *minisign.PrivateKey
	target string
	u      *Updater
}

func setup(t *testing.T, installed []byte) *fixture {
	key, _ := minisign.GenerateKey(nil)
	f := &fixture{srv: newServer(t), key: key, target: filepath.Join(t.TempDir(), "app")}
	if installed != nil {
		if err := os.WriteFile(f.target, installed, 0o751); err != nil {
			t.Fatal(err)
		}
		// Both install paths must preserve 0751 even when the test
		// process has a restrictive umask.
		if runtime.GOOS != "windows" {
			if err := os.Chmod(f.target, 0o751); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.u = &Updater{
		ManifestURL: f.srv.URL + "/rel/latest.json",
		PublicKey:   string(key.Public().Marshal()),
		Version:     "1.0.0",
		Target:      f.target,
		OS:          "linux",
		Arch:        "amd64",
	}
	return f
}

func (f *fixture) publish(t *testing.T, m *Manifest) {
	b, sig, err := SignManifest(m, f.key)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.put("/rel/latest.json", b)
	f.srv.put("/rel/latest.json.minisig", sig)
}

func TestUpToDate(t *testing.T) {
	f := setup(t, []byte("x"))
	f.publish(t, &Manifest{Version: "v1.0.0"})
	if r, err := f.u.Check(context.Background()); r != nil || err != nil {
		t.Fatalf("got %v, %v", r, err)
	}
	f.publish(t, &Manifest{Version: "1.1.0-beta.1"})
	if r, err := f.u.Check(context.Background()); r != nil || err != nil {
		t.Fatalf("prerelease offered: %v, %v", r, err)
	}
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "darwin", URL: "x", Size: 1, SHA256: sum(nil)}}})
	if _, err := f.u.Check(context.Background()); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("no asset: %v", err)
	}
}

func TestFullAndCompressed(t *testing.T) {
	v1, v2 := binaries()
	for _, comp := range []string{"raw", "gzip", "zstd"} {
		f := setup(t, v1)
		dl := v2
		a := Asset{OS: "linux", Arch: "amd64", URL: "app-1.1.0"}
		switch comp {
		case "gzip":
			var b bytes.Buffer
			zw := gzip.NewWriter(&b)
			zw.Write(v2)
			zw.Close()
			dl = b.Bytes()
		case "zstd":
			dl, _ = zstd.Encode(v2, nil)
		}
		if comp != "raw" {
			a.FileSize, a.FileSHA256 = int64(len(v2)), sum(v2)
		}
		a.Size, a.SHA256 = int64(len(dl)), sum(dl)
		f.srv.put("/rel/app-1.1.0", dl)
		f.publish(t, &Manifest{Version: "1.1.0", Notes: "notes", Assets: []Asset{a}})
		r, err := f.u.Check(context.Background())
		if err != nil || r == nil || r.Notes != "notes" || !strings.Contains(r.Comment, "version:1.1.0") {
			t.Fatalf("%s: Check: %v %v", comp, r, err)
		}
		var last int64
		if err := r.Install(context.Background(), func(d, total int64) { last = d }); err != nil {
			t.Fatalf("%s: Install: %v", comp, err)
		}
		got, _ := os.ReadFile(f.target)
		if !bytes.Equal(got, v2) || last != int64(len(dl)) {
			t.Fatalf("%s: wrong content (progress %d)", comp, last)
		}
		if st, _ := os.Stat(f.target); runtime.GOOS != "windows" && st.Mode().Perm() != 0o751 { // Windows has no Unix modes
			t.Fatalf("%s: mode %v", comp, st.Mode())
		}
		if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
			t.Fatalf("%s: leftover files: %v", comp, ents)
		}
	}
}

func TestPatches(t *testing.T) {
	v1, v2 := binaries()
	for _, format := range []string{Bsdiff, Zstd} {
		f := setup(t, v1)
		p, err := MakePatch(format, v1, v2)
		if err != nil {
			t.Fatal(err)
		}
		if len(p) > len(v2)/10 {
			t.Errorf("%s patch is %d bytes", format, len(p))
		}
		f.srv.put("/rel/full", v2)
		f.srv.put("/rel/patch", p)
		f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{
			OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2),
			Patches: []Patch{{From: "1.0.0", FromSHA256: sum(v1), Format: format, URL: "patch", Size: int64(len(p)), SHA256: sum(p)}},
		}}})
		r, err := f.u.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Install(context.Background(), nil); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		got, _ := os.ReadFile(f.target)
		if !bytes.Equal(got, v2) {
			t.Fatalf("%s: wrong content", format)
		}
		if f.srv.hit("/rel/full") != 0 || f.srv.hit("/rel/patch") != 1 {
			t.Fatalf("%s: patch not used", format)
		}
	}
	// The installed file differs from what the patch expects: full download.
	f := setup(t, append(v1, 'x'))
	p, _ := MakePatch(Bsdiff, v1, v2)
	f.srv.put("/rel/full", v2)
	f.srv.put("/rel/patch", p)
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{
		OS: "linux", URL: f.srv.URL + "/rel/full", Size: int64(len(v2)), SHA256: sum(v2),
		Patches: []Patch{{From: "1.0.0", FromSHA256: sum(v1), Format: Bsdiff, URL: "patch", Size: int64(len(p)), SHA256: sum(p)}},
	}}})
	r, _ := f.u.Check(context.Background())
	if err := r.Install(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, v2) || f.srv.hit("/rel/patch") != 0 {
		t.Fatal("fallback")
	}
}

// TestZstdCLIPatch applies a patch made by zstd --patch-from.
func TestZstdCLIPatch(t *testing.T) {
	zs, err := exec.LookPath("zstd")
	if err != nil {
		t.Skip("zstd not installed")
	}
	v1, v2 := binaries()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "v1"), v1, 0o644)
	os.WriteFile(filepath.Join(dir, "v2"), v2, 0o644)
	out := filepath.Join(dir, "p")
	if b, err := exec.Command(zs, "-q", "-19", "--patch-from="+filepath.Join(dir, "v1"), filepath.Join(dir, "v2"), "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	p, _ := os.ReadFile(out)
	got, err := zstd.DecodeDict(p, zstd.RawDict(v1))
	if err != nil || !bytes.Equal(got, v2) {
		t.Fatalf("CLI patch: %v", err)
	}
	ours, _ := MakePatch(Zstd, v1, v2)
	os.WriteFile(out, ours, 0o644)
	dec := filepath.Join(dir, "dec")
	if b, err := exec.Command(zs, "-q", "-d", "--patch-from="+filepath.Join(dir, "v1"), out, "-o", dec).CombinedOutput(); err != nil {
		t.Fatalf("zstd -d: %v %s", err, b)
	}
	if b, _ := os.ReadFile(dec); !bytes.Equal(b, v2) {
		t.Fatal("zstd CLI decoded our patch wrongly")
	}
}

func TestRejects(t *testing.T) {
	v1, v2 := binaries()
	f := setup(t, v1)
	m := &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}}
	f.publish(t, m)
	// tampered manifest
	b := f.srv.files["/rel/latest.json"]
	f.srv.put("/rel/latest.json", bytes.Replace(b, []byte("1.1.0"), []byte("1.2.0"), 1))
	if _, err := f.u.Check(context.Background()); !errors.Is(err, ErrSignature) {
		t.Fatalf("tampered: %v", err)
	}
	// signed by another key
	other, _ := minisign.GenerateKey(nil)
	b, sig, _ := SignManifest(m, other)
	f.srv.put("/rel/latest.json", b)
	f.srv.put("/rel/latest.json.minisig", sig)
	if _, err := f.u.Check(context.Background()); !errors.Is(err, ErrSignature) {
		t.Fatalf("other key: %v", err)
	}
	// key rotation: both keys trusted
	u2 := *f.u
	u2.PublicKey = f.u.PublicKey + "\n" + other.Public().String()
	if r, err := u2.Check(context.Background()); err != nil || r == nil {
		t.Fatalf("rotated key: %v", err)
	}
	// wrong download content
	f.publish(t, m)
	f.srv.put("/rel/full", append([]byte(nil), v1...))
	r, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Install(context.Background(), nil); !errors.Is(err, ErrChecksum) {
		t.Fatalf("bad download: %v", err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, v1) {
		t.Fatal("target changed after a failed download")
	}
	if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
	defer func(f func() bool) { inFlatpak = f }(inFlatpak)
	inFlatpak = func() bool { return true }
	if err := r.Install(context.Background(), nil); !errors.Is(err, ErrManaged) {
		t.Fatalf("flatpak: %v", err)
	}
}

func TestArchiveBundle(t *testing.T) {
	testutil.NeedSymlinks(t) // the bundle holds a symlink
	f := setup(t, nil)
	f.target = filepath.Join(filepath.Dir(f.target), "My.app")
	f.u.Target = f.target
	os.MkdirAll(filepath.Join(f.target, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(f.target, "Contents", "MacOS", "my"), []byte("old"), 0o755)
	os.WriteFile(filepath.Join(f.target, "Contents", "stale"), []byte("gone"), 0o644)

	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		tw.WriteHeader(h)
		tw.Write([]byte(body))
	}
	add(&tar.Header{Name: "My.app/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	add(&tar.Header{Name: "My.app/Contents/MacOS/my", Mode: 0o755}, "new")
	add(&tar.Header{Name: "My.app/Contents/Info.plist", Mode: 0o644}, "<plist/>")
	add(&tar.Header{Name: "My.app/Contents/Current", Typeflag: tar.TypeSymlink, Linkname: "MacOS"}, "")
	tw.Close()
	zw.Close()
	f.srv.put("/rel/My.tar.gz", b.Bytes())
	f.publish(t, &Manifest{Version: "2.0", Assets: []Asset{{OS: "linux", URL: "My.tar.gz", Size: int64(b.Len()), SHA256: sum(b.Bytes()), Archive: true}}})
	r, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Install(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.target, "Contents", "Current", "my")); string(got) != "new" {
		t.Fatalf("bundle not replaced: %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.target, "Contents", "stale")); err == nil {
		t.Fatal("old bundle contents survived")
	}
	if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
		t.Fatalf("leftovers: %v", ents)
	}
}

func TestStageThenApply(t *testing.T) {
	v1, v2 := binaries()
	f := setup(t, v1)
	f.srv.put("/rel/full", v2)
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
	r, _ := f.u.Check(context.Background())
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, v1) || r.Staged() == "" {
		t.Fatal("Download changed the target")
	}
	r.Discard()
	if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
		t.Fatal("Discard left files")
	}
	if err := r.Apply(); err == nil {
		t.Fatal("Apply with nothing staged")
	}
}

// A manifest signed by the right key but naming another program is
// refused when the Updater names its own.
func TestName(t *testing.T) {
	_, v2 := binaries()
	f := setup(t, []byte("old"))
	f.srv.put("/rel/app", v2)
	m := &Manifest{Name: "other", Version: "2.0.0", Assets: []Asset{{OS: "linux", Arch: "amd64", URL: "app", Size: int64(len(v2)), SHA256: sum(v2)}}}
	f.publish(t, m)
	if r, err := f.u.Check(context.Background()); err != nil || r == nil {
		t.Fatalf("no Name set: %v, %v", r, err)
	}
	f.u.Name = "app"
	if _, err := f.u.Check(context.Background()); !errors.Is(err, ErrName) {
		t.Fatalf("err = %v, want ErrName", err)
	}
	m.Name = "app"
	f.publish(t, m)
	if r, err := f.u.Check(context.Background()); err != nil || r == nil {
		t.Fatalf("matching Name: %v, %v", r, err)
	}
}

// A program built a few commits after a release is not offered that
// release again, and is not treated as a pre-release build.
func TestDescribeBuild(t *testing.T) {
	f := setup(t, []byte("x"))
	f.u.Version = "1.2.0-7-g1a2b3c4"
	asset := []Asset{{OS: "linux", URL: "x", Size: 1, SHA256: sum(nil)}}
	for _, c := range []struct {
		version string
		offered bool
	}{
		{"1.2.0", false},
		{"1.3.0-beta.1", false},
		{"1.2.0-3-g0000abc", false},
		{"1.2.0-9-g0000abc", true}, // a later build between tags
		{"1.2.1", true},
	} {
		f.publish(t, &Manifest{Version: c.version, Assets: asset})
		r, err := f.u.Check(context.Background())
		if err != nil || (r != nil) != c.offered {
			t.Errorf("running %s, published %s: got %v, %v; offered should be %v", f.u.Version, c.version, r, err, c.offered)
		}
	}
	// A release build is still not offered a build between tags unless
	// it asks for pre-releases.
	f.u.Version = "1.2.0"
	f.publish(t, &Manifest{Version: "1.2.0-9-g0000abc", Assets: asset})
	if r, err := f.u.Check(context.Background()); r != nil || err != nil {
		t.Errorf("release build offered a build between tags: %v, %v", r, err)
	}
}

// The error of a refused request holds the status code and Go's own words
// for it, not the server's.
func TestStatusTextIsNotTheServers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			bufio.NewReader(c).ReadString('\n')
			io.WriteString(c, "HTTP/1.1 404 \x1b[31mpay at example.invalid\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			c.Close()
		}
	}()
	f := setup(t, []byte("x"))
	f.u.ManifestURL = "http://" + ln.Addr().String() + "/latest.json"
	_, err = f.u.Check(context.Background())
	if err == nil || !strings.HasSuffix(err.Error(), ": 404 Not Found") {
		t.Fatalf("error %q, want one that ends in the code and Go's text", err)
	}
}
