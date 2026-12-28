package update

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/crypto/minisign"
	"git.radon.win/radon/radgo/radlib/sys/elevate"
)

// memConn is the channel to a helper in this process: what crosses it is
// JSON, as it is with elevate.
type memConn struct {
	h      *updateHelper
	before func(cmd string)
	calls  []string
}

func (c *memConn) Call(ctx context.Context, cmd string, args, _ any, _ func(done, total int64)) error {
	c.calls = append(c.calls, cmd)
	if c.before != nil {
		c.before(cmd)
	}
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if len(b) > helperMessage-1024 {
		return elevate.ErrTooLarge
	}
	switch cmd {
	case cmdBegin:
		var a beginArgs
		if err := json.Unmarshal(b, &a); err != nil {
			return err
		}
		err = c.h.begin(a.Manifest, a.Signature)
	case cmdData:
		var a dataArgs
		if err := json.Unmarshal(b, &a); err != nil {
			return err
		}
		err = c.h.data(a.Data)
	case cmdFinish:
		err = c.h.finish(ctx)
	}
	if err != nil {
		return &elevate.RemoteError{Cmd: cmd, Msg: err.Error()}
	}
	return nil
}

func (c *memConn) Close() error {
	c.h.close()
	return nil
}

// elevatedSetup is setup for a program in a folder that refuses the user.
// The helper it starts is one of this process.
func elevatedSetup(t *testing.T, installed []byte) (*fixture, *memConn) {
	if runtime.GOOS == "windows" {
		p, err := createPrivate(filepath.Join(t.TempDir(), "try"))
		if err != nil {
			t.Skip("needs administrator rights: ", err) // the Windows tests look closer
		}
		p.Close()
	}
	f := setup(t, installed)
	f.u.Name, f.u.Elevate = "app", &ElevateOptions{}
	f.u.OS, f.u.Arch = runtime.GOOS, runtime.GOARCH
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	c := &memConn{}
	old := elevateSys
	t.Cleanup(func() { elevateSys = old })
	elevateSys.probe = func(name string) error {
		return &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	elevateSys.checkPath = func(string) error { return nil }
	elevateSys.self = func() (*os.File, string, error) {
		s, err := os.Open(f.target)
		return s, f.target, err
	}
	elevateSys.start = func(context.Context, *elevate.Options) (helperConn, error) {
		h, err := newUpdateHelper(f.u)
		if err != nil {
			return nil, err
		}
		c.h, c.calls = h, nil
		return c, nil
	}
	return f, c
}

func (f *fixture) asset(name string, content []byte) Asset {
	f.srv.put("/rel/"+name, content)
	return Asset{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: name, Size: int64(len(content)), SHA256: sum(content),
		FileSize: int64(len(content)), FileSHA256: sum(content)}
}

// onlyApp checks that nothing but the program is left in its folder and
// nothing at all in the temporary one.
func (f *fixture) onlyApp(t *testing.T) {
	t.Helper()
	for dir, want := range map[string]string{filepath.Dir(f.target): "app", os.TempDir(): ""} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			if runtime.GOOS == "windows" && want != "" && e.Name() == ".app.update-lock" {
				continue // stays there
			}
			if e.Name() != want {
				t.Errorf("left behind: %s", filepath.Join(dir, e.Name()))
			}
		}
	}
}

func TestElevatedInstall(t *testing.T) {
	v1, _ := binaries()
	v2 := bytes.Repeat([]byte("new version "), 250_000) // three pieces
	for _, compressed := range []bool{false, true} {
		f, c := elevatedSetup(t, v1)
		a := f.asset("app", v2)
		if compressed {
			var z bytes.Buffer
			w := gzip.NewWriter(&z)
			w.Write(v2)
			w.Close()
			a = f.asset("app.gz", z.Bytes())
			a.FileSize, a.FileSHA256 = int64(len(v2)), sum(v2)
		}
		f.publish(t, &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{a}})
		rel, err := f.u.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		c.before = func(cmd string) {
			if cmd != cmdFinish {
				return
			}
			// Not checked yet: nobody else may use it.
			fi, err := os.Stat(c.h.path)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
				t.Errorf("mode before the check: %v", fi.Mode())
			}
		}
		if err := rel.Install(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if want := []string{cmdBegin, cmdData, cmdData, cmdData, cmdFinish}; strings.Join(c.calls, " ") != strings.Join(want, " ") {
			t.Errorf("calls %q", c.calls)
		}
		b, err := os.ReadFile(f.target)
		if err != nil || !bytes.Equal(b, v2) {
			t.Fatalf("installed: %d bytes, %v", len(b), err)
		}
		if fi, _ := os.Stat(f.target); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o751 {
			t.Errorf("mode %v", fi.Mode())
		}
		f.onlyApp(t)
	}
}

// A user who says no can try again without another download.
func TestElevatedCancelled(t *testing.T) {
	v1, v2 := binaries()
	f, _ := elevatedSetup(t, v1)
	f.publish(t, &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", v2)}})
	start := elevateSys.start
	elevateSys.start = func(context.Context, *elevate.Options) (helperConn, error) { return nil, elevate.ErrCancelled }
	var saved State
	ch := NewChecker(f.u, State{}, func(s State) error { saved = s; return nil })
	rel, err := ch.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Install(context.Background(), rel, nil); !errors.Is(err, elevate.ErrCancelled) {
		t.Fatalf("Install: %v", err)
	}
	if saved.Trial.Version != "" {
		t.Errorf("trial after a refusal: %+v", saved.Trial)
	}
	if b, _ := os.ReadFile(f.target); !bytes.Equal(b, v1) {
		t.Error("the program changed")
	}
	elevateSys.start = start
	if err := ch.Apply(rel); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.target); !bytes.Equal(b, v2) {
		t.Error("not installed")
	}
	if saved.Trial.Version != "1.1.0" || saved.Trial.PreviousSHA256 != "" {
		t.Errorf("trial: %+v", saved.Trial)
	}
	f.onlyApp(t)
	if f.srv.hit("/rel/app") != 1 {
		t.Error("downloaded twice")
	}
	// The new version starts and says that it is healthy.
	f.u.Version = "1.1.0"
	next := NewChecker(f.u, saved, func(s State) error { saved = s; return nil })
	if err := errors.Join(next.Start(), next.Healthy()); err != nil || saved.Trial.Version != "" {
		t.Errorf("Start, Healthy: %v, %+v", err, saved.Trial)
	}
}

// What the helper would refuse fails before a download and a prompt.
func TestElevatedRefusedEarly(t *testing.T) {
	v1, v2 := binaries()
	for name, c := range map[string]struct {
		change func(f *fixture, m *Manifest)
		want   string
	}{
		"no name":     {func(f *fixture, m *Manifest) { f.u.Name = "" }, "Updater.Name"},
		"archive":     {func(f *fixture, m *Manifest) { m.Assets[0].Archive = true }, "archive"},
		"other file":  {func(f *fixture, m *Manifest) { f.u.Target += "-other" }, "running program itself"},
		"pre-release": {func(f *fixture, m *Manifest) { m.Version, f.u.Prerelease = "1.1.0-rc.1", true }, "pre-release"},
		"odd version": {func(f *fixture, m *Manifest) { m.Version = "9.x" }, "no version"},
		"location": {func(f *fixture, m *Manifest) {
			elevateSys.checkPath = func(p string) error { return &elevate.PathError{Path: p, Reason: "writable by everyone"} }
		}, "writable by everyone"},
		"no file size":   {func(f *fixture, m *Manifest) { m.Assets[0].FileSize = 0 }, "file_size"},
		"no file sha256": {func(f *fixture, m *Manifest) { m.Assets[0].FileSHA256 = "" }, "file_sha256"},
		"other system": {func(f *fixture, m *Manifest) {
			o := m.Assets[0]
			o.OS, o.FileSHA256 = "beos", sum(v1)
			m.Assets, f.u.OS = append(m.Assets, o), "beos"
		}, "Updater.OS"},
	} {
		f, _ := elevatedSetup(t, v1)
		elevateSys.start = func(context.Context, *elevate.Options) (helperConn, error) {
			t.Errorf("%s: prompt", name)
			return nil, elevate.ErrDenied
		}
		m := &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", v2)}}
		c.change(f, m)
		f.publish(t, m)
		rel, err := f.u.Check(context.Background())
		if err != nil || rel == nil {
			t.Fatalf("%s: Check = %v, %v", name, rel, err)
		}
		if err := rel.Install(context.Background(), nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if f.srv.hit("/rel/app") != 0 {
			t.Errorf("%s: downloaded", name)
		}
		f.onlyApp(t)
	}

	// A legacy signature, which AllowLegacySignature lets Check take.
	f, _ := elevatedSetup(t, v1)
	elevateSys.start = nil
	f.u.AllowLegacySignature = true
	f.publish(t, &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", v2)}})
	body, _ := json.Marshal(&Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", v2)}})
	f.srv.put("/rel/latest.json", body)
	f.srv.put("/rel/latest.json.minisig", legacySign(f.key, body, "legacy"))
	rel, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := rel.Install(context.Background(), nil); !errors.Is(err, ErrSignature) {
		t.Errorf("legacy signature: %v", err)
	}
	f.onlyApp(t)

	// Compressed, and the manifest signs that as the program.
	f, _ = elevatedSetup(t, v1)
	elevateSys.start = nil
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(v2)
	w.Close()
	f.publish(t, &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", z.Bytes())}})
	if rel, err = f.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := rel.Install(context.Background(), nil); !errors.Is(err, ErrChecksum) {
		t.Errorf("compressed: %v", err)
	}
	f.onlyApp(t)
}

// Without Elevate, or where the user can write, nothing is different.
func TestElevateNotNeeded(t *testing.T) {
	v1, v2 := binaries()
	f, _ := elevatedSetup(t, v1)
	elevateSys.start = nil
	elevateSys.probe = func(string) error { return nil }
	f.publish(t, &Manifest{Name: "app", Version: "1.1.0", Assets: []Asset{f.asset("app", v2)}})
	rel, err := f.u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := rel.Install(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	f.onlyApp(t)
}

// hostile is a caller that says what it likes to the helper.
type hostile struct {
	*fixture
	h *updateHelper
}

func newHostile(t *testing.T, installed []byte) *hostile {
	f, _ := elevatedSetup(t, installed)
	h, err := newUpdateHelper(f.u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.close)
	return &hostile{f, h}
}

func (x *hostile) begin(t *testing.T, m *Manifest, key *minisign.PrivateKey) error {
	t.Helper()
	body, sig, err := SignManifest(m, key)
	if err != nil {
		t.Fatal(err)
	}
	return x.h.begin(body, sig)
}

func (x *hostile) manifest(version string, content []byte) *Manifest {
	return &Manifest{Name: "app", Version: version, Assets: []Asset{
		{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: "x", Size: int64(len(content)), SHA256: sum(content),
			FileSize: int64(len(content)), FileSHA256: sum(content)}}}
}

func TestHelperRefuses(t *testing.T) {
	v1, v2 := binaries()
	other, _ := minisign.GenerateKey(nil)
	for name, c := range map[string]struct {
		running string
		change  func(x *hostile, m *Manifest)
		key     *minisign.PrivateKey
		want    string
	}{
		"other key":           {key: other, want: "signature"},
		"other program":       {change: func(_ *hostile, m *Manifest) { m.Name = "tool" }, want: "different program"},
		"no program":          {change: func(_ *hostile, m *Manifest) { m.Name = "" }, want: "different program"},
		"older":               {change: func(_ *hostile, m *Manifest) { m.Version = "0.9.9" }, want: "not newer"},
		"equal":               {change: func(_ *hostile, m *Manifest) { m.Version = "v1.0" }, want: "not newer"},
		"its own pre-release": {running: "1.2.0", change: func(_ *hostile, m *Manifest) { m.Version = "1.2.0-rc1" }, want: "not newer"},
		"pre-release":         {change: func(_ *hostile, m *Manifest) { m.Version = "1.2.0-rc1" }, want: "pre-releases"},
		"no number":           {change: func(_ *hostile, m *Manifest) { m.Version = "latest" }, want: "no version"},
		"running no number":   {running: "devel", want: "version"},
		"no file size":        {change: func(_ *hostile, m *Manifest) { m.Assets[0].FileSize = 0 }, want: "file_size"},
		"no file sha256":      {change: func(_ *hostile, m *Manifest) { m.Assets[0].FileSHA256 = "" }, want: "file_sha256"},
		"huge number":         {change: func(_ *hostile, m *Manifest) { m.Version = "99999999999999999999.0.0" }, want: "no version"},
		"archive":             {change: func(_ *hostile, m *Manifest) { m.Assets[0].Archive = true }, want: "archive"},
		"other system":        {change: func(_ *hostile, m *Manifest) { m.Assets[0].OS = "beos" }, want: ErrNoAsset.Error()},
		"location": {change: func(*hostile, *Manifest) {
			elevateSys.checkPath = func(p string) error { return &elevate.PathError{Path: p, Reason: "owned by uid 1000"} }
		}, want: "owned by uid 1000"},
		"replaced program": {change: func(x *hostile, _ *Manifest) {
			x.h.self.Close() // Windows would not let it be replaced
			old := x.target + ".was"
			os.Rename(x.target, old)
			os.WriteFile(x.target, v2, 0o755)
			x.h.self, _ = os.Open(old)
		}, want: "replaced"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newHostile(t, v1)
			if c.running != "" {
				x.h.u.Version = c.running
			}
			m := x.manifest("1.1.0", v2)
			if c.change != nil {
				c.change(x, m)
			}
			key := x.key
			if c.key != nil {
				key = c.key
			}
			err := x.begin(t, m, key)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("begin: %v", err)
			}
			// No second try, and nothing to write to.
			if err := x.begin(t, x.manifest("1.1.0", v2), x.key); err != errHelperOrder {
				t.Errorf("second begin: %v", err)
			}
			if err := x.h.data(v2); err != errHelperOrder {
				t.Errorf("data: %v", err)
			}
			if err := x.h.finish(context.Background()); err != errHelperOrder {
				t.Errorf("finish: %v", err)
			}
		})
	}
}

func TestHelperPrerelease(t *testing.T) {
	v1, v2 := binaries()
	x := newHostile(t, v1)
	x.h.u.Elevate = &ElevateOptions{Prerelease: true}
	if err := x.begin(t, x.manifest("1.1.0-rc.1", v2), x.key); err != nil {
		t.Error(err)
	}
	x = newHostile(t, v1)
	x.h.u.Version = "1.1.0-rc.1" // runs one already
	if err := x.begin(t, x.manifest("1.1.0-rc.2", v2), x.key); err != nil {
		t.Error(err)
	}
}

func TestHelperContent(t *testing.T) {
	v1, v2 := binaries()
	changed := bytes.Clone(v2)
	changed[len(changed)/2] ^= 1
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for name, send := range map[string]func(h *updateHelper) error{
		"too short": func(h *updateHelper) error {
			return errors.Join(h.data(v2[:len(v2)-1]), h.finish(context.Background()))
		},
		"too long": func(h *updateHelper) error {
			return errors.Join(h.data(v2), h.data([]byte{0}))
		},
		"empty piece": func(h *updateHelper) error { return h.data(nil) },
		"changed":     func(h *updateHelper) error { return errors.Join(h.data(changed), h.finish(context.Background())) },
		"caller gone": func(h *updateHelper) error { return errors.Join(h.data(v2), h.finish(gone)) },
		"broken off": func(h *updateHelper) error {
			err := h.data(v2[:10])
			h.close()
			return errors.Join(err, errors.New("broken off"))
		},
	} {
		x := newHostile(t, v1)
		if err := x.begin(t, x.manifest("1.1.0", v2), x.key); err != nil {
			t.Fatalf("%s: begin: %v", name, err)
		}
		if err := send(x.h); err == nil {
			t.Errorf("%s: no error", name)
		}
		if err := x.h.data(v2); err != errHelperOrder {
			t.Errorf("%s: data afterwards: %v", name, err)
		}
		if b, err := os.ReadFile(x.target); err != nil || !bytes.Equal(b, v1) {
			t.Errorf("%s: the program changed (%v)", name, err)
		}
		x.h.close()
		x.onlyApp(t)
	}
}

// Two helpers: the second is refused while the first is at work, and one
// that started before an update cannot put an older version over it.
func TestHelperTwo(t *testing.T) {
	v1, v2 := binaries()
	v3 := append(bytes.Clone(v2), "three"...)
	x := newHostile(t, v1)
	late, err := newUpdateHelper(x.u)
	if err != nil {
		t.Fatal(err)
	}
	defer late.close()
	// A file left by a helper that was killed.
	left := tempName(x.target, helperNewTag)
	if err := os.WriteFile(left, v1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.begin(t, x.manifest("1.3.0", v3), x.key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(left); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the left file: %v", err)
	}
	second, err := newUpdateHelper(x.u)
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	body, sig, _ := SignManifest(x.manifest("1.2.0", v2), x.key)
	if err := second.begin(body, sig); err == nil || !strings.Contains(err.Error(), "another update") {
		t.Errorf("second helper: %v", err)
	}
	if runtime.GOOS == "windows" {
		late.self.Close() // open here, it would keep the file in its place
		second.self.Close()
	}
	if err := errors.Join(x.h.data(v3), x.h.finish(context.Background())); err != nil {
		t.Fatal(err)
	}
	x.h.close()
	if runtime.GOOS != "windows" {
		if err := late.begin(body, sig); err == nil || !strings.Contains(err.Error(), "replaced") {
			t.Errorf("late helper: %v", err)
		}
		late.close()
	}
	if b, _ := os.ReadFile(x.target); !bytes.Equal(b, v3) {
		t.Error("not version 3")
	}
	x.onlyApp(t)
}

// What the helper removes before it begins: its own files, no link's
// target, and not what the program stages when root runs it.
func TestHelperLeftovers(t *testing.T) {
	v1, v2 := binaries()
	x := newHostile(t, v1)
	out := t.TempDir()
	keep := []string{filepath.Join(out, "file"), tempName(x.target, "new"), tempName(x.target, asideTag), x.target + ".admin-new-000000000000"}
	for _, p := range keep {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gone := []string{tempName(x.target, helperNewTag), tempName(x.target, helperOldTag)}
	if err := os.WriteFile(gone[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, gone[1]); err != nil {
		gone = gone[:1] // Windows may not allow it
	}
	if err := x.begin(t, x.manifest("1.1.0", v2), x.key); err != nil {
		t.Fatal(err)
	}
	for _, p := range keep {
		if _, err := os.Lstat(p); err != nil {
			t.Error(err)
		}
	}
	for _, p := range gone {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("left: %s (%v)", p, err)
		}
	}
}

// The swap that moves the program aside, as on Windows: the new one is
// opened to others only in its place, and the old one is back when any
// step fails.
func TestHelperSwapAside(t *testing.T) {
	v1, v2 := binaries()
	aside := replaceAside
	t.Cleanup(func() { replaceAside = aside })
	for _, fail := range []string{"", "publish", "rename"} {
		x := newHostile(t, v1)
		replaceAside = true
		if err := errors.Join(x.begin(t, x.manifest("1.1.0", v2), x.key), x.h.data(v2)); err != nil {
			t.Fatal(err)
		}
		published := false
		elevateSys.publish = func(name string) error {
			b, err := os.ReadFile(name)
			published = name == x.target && bytes.Equal(b, v2) && err == nil
			if fail == "publish" {
				return errors.New("no publish")
			}
			return nil
		}
		if fail == "rename" {
			// The file has gone; Unix lets go of an open one.
			if err := os.Remove(x.h.path); err != nil {
				t.Skip(err)
			}
		}
		err := x.h.finish(context.Background())
		x.h.close()
		want := v2
		if fail != "" {
			want = v1
		}
		if (err != nil) != (fail != "") || published != (fail != "rename") {
			t.Errorf("%q: %v, published %v", fail, err, published)
		}
		if b, err := os.ReadFile(x.target); err != nil || !bytes.Equal(b, want) {
			t.Errorf("%q: wrong program installed (%v)", fail, err)
		}
		x.onlyApp(t)
	}
}

func TestServeHelperNames(t *testing.T) {
	v1, _ := binaries()
	f, _ := elevatedSetup(t, v1)
	err := f.u.ServeHelper(context.Background(), &elevate.Server{Commands: map[string]elevate.Handler{"radgo.x": nil}})
	if err == nil || !strings.Contains(err.Error(), "taken") {
		t.Errorf("taken name: %v", err)
	}
	f.u.Name = ""
	if err := f.u.ServeHelper(context.Background(), nil); err == nil {
		t.Error("no Name: no error")
	}
}

func TestPackaged(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux paths")
	}
	for p, want := range map[string]bool{
		"/usr/bin/pad": true, "/usr/lib/pad/pad": true, "/nix/store/x/bin/pad": true, "/bin/pad": true,
		"/usr/local/bin/pad": false, "/opt/pad/pad": false, "/usrlocal/pad": false,
	} {
		if packaged(p) != want {
			t.Errorf("packaged(%q) = %v", p, !want)
		}
	}
}

// FuzzHelper: whatever a caller sends before a valid signature, nothing is
// written.
func FuzzHelper(f *testing.F) {
	key, _ := minisign.GenerateKey(nil)
	body, sig, _ := SignManifest(&Manifest{Name: "app", Version: "2.0.0"}, key)
	f.Add(body, sig, []byte("x"))
	f.Add([]byte("{}"), sig, []byte{})
	dir := f.TempDir()
	target := filepath.Join(dir, "app")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		f.Fatal(err)
	}
	old := elevateSys
	f.Cleanup(func() { elevateSys = old })
	elevateSys.checkPath = func(string) error { return nil }
	elevateSys.self = func() (*os.File, string, error) {
		s, err := os.Open(target)
		return s, target, err
	}
	u := &Updater{Name: "app", Version: "1.0.0", PublicKey: string(key.Public().Marshal())}
	f.Fuzz(func(t *testing.T, body, sig, data []byte) {
		h, err := newUpdateHelper(u)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.begin(body, sig); err == nil {
			t.Error("begin: no error")
		}
		if h.data(data) == nil || h.finish(context.Background()) == nil {
			t.Error("the session went on")
		}
		h.close()
		if ents, _ := os.ReadDir(dir); len(ents) != 1 {
			t.Errorf("%d files", len(ents))
		}
	})
}
