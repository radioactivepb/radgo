package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/v2/crypto/minisign"
	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// A file swapped or edited after Download is refused by Apply, and the
// installed file is left alone.
func TestApplyReverifiesFile(t *testing.T) {
	v1, v2 := binaries()
	for _, change := range []string{"edit", "swap", "symlink", "remove"} {
		t.Run(change, func(t *testing.T) { applyChangedFile(t, v1, v2, change) })
	}
}

func applyChangedFile(t *testing.T, v1, v2 []byte, change string) {
	f := setup(t, v1)
	f.srv.put("/rel/full", v2)
	f.publish(t, &Manifest{Version: "1.1.0", Assets: []Asset{{OS: "linux", URL: "full", Size: int64(len(v2)), SHA256: sum(v2)}}})
	r, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	staged := r.Staged()
	evil := append([]byte("evil"), v2[4:]...)
	switch change {
	case "edit":
		fh, _ := os.OpenFile(staged, os.O_WRONLY, 0)
		fh.WriteAt([]byte("evil"), 0)
		fh.Close()
	case "swap":
		other := staged + ".x"
		os.WriteFile(other, evil, 0o755)
		if err := os.Rename(other, staged); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		other := filepath.Join(t.TempDir(), "evil")
		os.WriteFile(other, evil, 0o755)
		os.Remove(staged)
		if err := os.Symlink(other, staged); err != nil {
			t.Skip("no symlinks:", err)
		}
	case "remove":
		os.Remove(staged)
	}
	if err := r.Apply(); err == nil || (change != "remove" && !errors.Is(err, ErrChecksum)) {
		t.Fatalf("%s: Apply = %v, want ErrChecksum", change, err)
	}
	if got, _ := os.ReadFile(f.target); !bytes.Equal(got, v1) {
		t.Fatalf("%s: target replaced by a changed staged file", change)
	}
	if r.Staged() != "" {
		t.Fatalf("%s: refused update still staged", change)
	}
	if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
		t.Fatalf("%s: leftover files: %v", change, ents)
	}
}

// The same for a staged .app bundle: any change to the tree is refused.
func TestApplyReverifiesBundle(t *testing.T) {
	changes := map[string]func(dir string) error{
		"edit": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "Contents", "MacOS", "my"), []byte("evil"), 0o755)
		},
		"add": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "Contents", "MacOS", "extra"), []byte("x"), 0o755)
		},
		"chmod": func(dir string) error {
			return os.Chmod(filepath.Join(dir, "Contents", "Info.plist"), 0o777)
		},
		"relink": func(dir string) error {
			link := filepath.Join(dir, "Contents", "Current")
			os.Remove(link)
			return os.Symlink("/", link)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			if name == "chmod" && runtime.GOOS == "windows" {
				t.Skip("Windows keeps only a read-only bit")
			}
			applyChangedBundle(t, name, change)
		})
	}
	// Unchanged, it applies.
	f := bundleFixture(t)
	r, _ := f.u.Check(context.Background())
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(); err != nil {
		t.Fatal(err)
	}
}

func applyChangedBundle(t *testing.T, name string, change func(dir string) error) {
	f := bundleFixture(t)
	r, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Download(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := change(r.Staged()); err != nil {
		t.Skip(name, err)
	}
	if err := r.Apply(); !errors.Is(err, ErrChecksum) {
		t.Fatalf("%s: Apply = %v, want ErrChecksum", name, err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.target, "Contents", "MacOS", "my")); string(got) != "old" {
		t.Fatalf("%s: bundle replaced: %q", name, got)
	}
	if ents, _ := os.ReadDir(filepath.Dir(f.target)); len(ents) != 1 {
		t.Fatalf("%s: leftovers: %v", name, ents)
	}
}

// legacySign makes a minisign signature in the legacy (non-prehashed)
// form, as `minisign -S -l` writes.
func legacySign(k *minisign.PrivateKey, msg []byte, comment string) []byte {
	sig := ed25519.Sign(k.Key, msg)
	global := ed25519.Sign(k.Key, append(append([]byte(nil), sig...), comment...))
	b := append(append([]byte("Ed"), k.ID[:]...), sig...)
	return []byte("untrusted comment: legacy\n" + base64.StdEncoding.EncodeToString(b) + "\n" +
		"trusted comment: " + comment + "\n" + base64.StdEncoding.EncodeToString(global) + "\n")
}

func TestLegacySignature(t *testing.T) {
	_, v2 := binaries()
	f := setup(t, []byte("old"))
	f.srv.put("/rel/app", v2)
	m := &Manifest{Version: "2.0.0", Assets: []Asset{{OS: "linux", Arch: "amd64", URL: "app", Size: int64(len(v2)), SHA256: sum(v2)}}}
	body, _, err := SignManifest(m, f.key)
	if err != nil {
		t.Fatal(err)
	}
	sig := legacySign(f.key, body, "legacy")
	if _, err := f.key.Public().Verify(body, sig); err != nil {
		t.Fatalf("test signature does not verify: %v", err)
	}
	f.srv.put("/rel/latest.json", body)
	f.srv.put("/rel/latest.json.minisig", sig)
	if _, err := f.u.Check(context.Background()); !errors.Is(err, ErrSignature) {
		t.Fatalf("legacy signature accepted by default: %v", err)
	}
	f.u.AllowLegacySignature = true
	if r, err := f.u.Check(context.Background()); err != nil || r == nil || r.Comment != "legacy" {
		t.Fatalf("AllowLegacySignature: %v, %v", r, err)
	}
}

// bundleFixture installs an old My.app and publishes a new one as a
// .tar.gz archive.
func bundleFixture(t *testing.T) *fixture {
	testutil.NeedSymlinks(t) // the bundle holds a symlink
	f := setup(t, nil)
	f.target = filepath.Join(filepath.Dir(f.target), "My.app")
	f.u.Target = f.target
	os.MkdirAll(filepath.Join(f.target, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(f.target, "Contents", "MacOS", "my"), []byte("old"), 0o755)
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
	return f
}
