package build

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/redact"
)

// DefaultAppImageRuntimeURL is where [Builder.AppImage] downloads the
// AppImage type 2 runtime from when no RuntimeDir is given; %s is the
// architecture name (x86_64, aarch64, i686, armhf).
const DefaultAppImageRuntimeURL = "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-%s"

// maxRuntimeSize bounds a downloaded AppImage runtime (they are about
// 1 MB).
const maxRuntimeSize = 16 << 20

// appImageArch maps GOARCH to the architecture names AppImages use.
var appImageArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "386": "i686", "arm": "armhf"}

// targetsFor returns e's targets for goos, panicking if there are none:
// a packaging step for a platform the program is not built for is a
// mistake in build.go.
func targetsFor(e *Step, goos, what string) []Target {
	info := mustExe(e, what)
	var ts []Target
	for _, t := range info.targets {
		if t.OS == goos {
			ts = append(ts, t)
		}
	}
	if len(ts) == 0 {
		panic(fmt.Sprintf("build: %s needs %s built for %s", what, e.name, goos))
	}
	return ts
}

// appKey returns a cache key for an app description and options.
func appKey(v ...any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%#v", v)
	}
	return string(b)
}

func versioned(name, version string) string {
	if version == "" {
		return name
	}
	return name + "-" + version
}

// appCopy returns a copy of app with icons (if not nil) and the
// builder's version and source date filled in where app has none.
func (b *Builder) appCopy(app *pack.App, icons []string) pack.App {
	a := *app
	if icons != nil {
		a.Icons = append([]string(nil), icons...)
	}
	if a.Version == "" {
		a.Version = b.Version()
	}
	if a.ReleaseDate.IsZero() {
		a.ReleaseDate = b.SourceDate()
	}
	return a
}

// AppImageOptions configure [Builder.AppImage]. The zero value uses the
// app's icons and downloads the runtime once into the cache.
type AppImageOptions struct {
	// Icons replace App.Icons for the AppImage; nil keeps them. Linux
	// icon themes stop at 512 pixels.
	Icons []string
	// RuntimeDir is a directory holding the AppImage runtimes, named
	// runtime-x86_64, runtime-aarch64 and so on, for offline or pinned
	// builds. Empty means download each once from RuntimeURL into
	// CacheDir/appimage.
	RuntimeDir string
	// RuntimeURL is a fmt pattern for the download; empty means
	// DefaultAppImageRuntimeURL. It must be an https URL (http is
	// allowed for localhost only).
	RuntimeURL string
	// RuntimeSHA256 pins the runtimes: it maps an architecture name
	// (x86_64, aarch64, i686, armhf) to the lowercase hex SHA-256 of
	// its runtime file, and a runtime whose hash differs fails the
	// step, whether it was downloaded, already in the cache or found in
	// RuntimeDir. Without it a downloaded runtime is trusted on the
	// strength of TLS alone, and the default URL is a release that is
	// rebuilt in place; the runtime becomes the start of every AppImage
	// shipped, so release builds should pin it here or keep vetted
	// copies in RuntimeDir.
	RuntimeSHA256 map[string]string
	// UpdateInfo is embedded for AppImageUpdate (see pack.AppImageOptions).
	UpdateInfo string
}

// AppImage adds a step that writes an AppImage of exe for each Linux
// target it is built for, as OutDir/Name-Version-ARCH.AppImage (ARCH is
// x86_64, aarch64, i686 or armhf), with app/pack. app is copied when the
// step is made; an empty Version means [Builder.Version], and a Version
// with characters other than letters, digits and ". + -" makes Run fail
// when the step is to run. A zero
// ReleaseDate means [Builder.SourceDate], which also fixes the file
// times inside the image. The step depends on exe and is cacheable: it
// reruns when the binary, the icons or the app description change. It
// panics if exe is not an Exe step, if it has
// no Linux target, for an architecture AppImages do not support, and
// like [Builder.Step].
func (b *Builder) AppImage(name string, exe *Step, app *pack.App, opt *AppImageOptions) *Step {
	o := AppImageOptions{}
	if opt != nil {
		o = *opt
	}
	a := b.appCopy(app, o.Icons)
	targets := targetsFor(exe, "linux", "AppImage")
	out := map[Target]string{}
	for _, t := range targets {
		arch, ok := appImageArch[t.Arch]
		if !ok {
			panic(fmt.Sprintf("build: AppImage: no AppImage runtime for %s", t))
		}
		out[t] = filepath.Join(b.outDir, versioned(a.Name, a.Version)+"-"+arch+".AppImage")
	}
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		return forTargets(targets, func(t Target) error {
			rt, err := b.appImageRuntime(ctx, r, &o, appImageArch[t.Arch])
			if err != nil {
				return err
			}
			if err := os.MkdirAll(b.outDir, 0o755); err != nil {
				return err
			}
			a := a // per target: Executable differs
			a.Executable = exe.Binary(t)
			return a.AppImage(out[t], &pack.AppImageOptions{Runtime: rt, Executable: exe.Binary(t), UpdateInfo: o.UpdateInfo, ModTime: b.SourceDate()})
		})
	})
	s.DependOn(exe).Key(appKey(a, o))
	s.invalid = checkVersion(a.Version)
	s.Inputs(a.Icons...)
	if o.RuntimeDir != "" {
		s.Inputs(o.RuntimeDir)
	}
	for _, t := range targets {
		s.Outputs(out[t])
	}
	return s
}

// appImageRuntime returns the runtime's path for arch, downloading it
// into the cache when needed.
func (b *Builder) appImageRuntime(ctx context.Context, r *Run, o *AppImageOptions, arch string) (string, error) {
	name := "runtime-" + arch
	want := strings.ToLower(o.RuntimeSHA256[arch])
	pinned := func(p string) error {
		if want == "" {
			return nil
		}
		got, err := fileHash(p)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("AppImage runtime %s has SHA-256 %s, want %s", p, got, want)
		}
		return nil
	}
	if o.RuntimeDir != "" {
		p := filepath.Join(r.Path(o.RuntimeDir), name)
		if _, err := os.Stat(p); err != nil {
			return p, err
		}
		return p, pinned(p)
	}
	p := filepath.Join(b.cacheDir, "appimage", name)
	if _, err := os.Stat(p); err == nil {
		return p, pinned(p)
	}
	pattern := o.RuntimeURL
	if pattern == "" {
		pattern = DefaultAppImageRuntimeURL
	}
	url := fmt.Sprintf(pattern, arch)
	if err := secureURL(url); err != nil {
		return "", err
	}
	shown := redact.URL(url)
	r.Logf("downloading %s", shown)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := secureClient(http.DefaultClient).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: %s", shown, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRuntimeSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxRuntimeSize {
		return "", fmt.Errorf("downloading %s: larger than %d bytes", shown, maxRuntimeSize)
	}
	if len(data) < 11 || string(data[8:11]) != "AI\x02" {
		return "", fmt.Errorf("downloading %s: not an AppImage type 2 runtime", shown)
	}
	if want != "" {
		if got := hex.EncodeToString(sha256Sum(data)); got != want {
			return "", fmt.Errorf("downloading %s: SHA-256 is %s, want %s", shown, got, want)
		}
	}
	return p, writeAtomic(p, data, 0o755)
}

func sha256Sum(data []byte) []byte {
	h := sha256.Sum256(data)
	return h[:]
}

// secureClient returns a copy of c that also checks every redirect
// target with secureURL, so an https URL cannot be redirected to plain
// http (which would send the request, and any token, in the clear).
func secureClient(c *http.Client) *http.Client {
	cc := *c
	check := c.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := secureURL(req.URL.String()); err != nil {
			return fmt.Errorf("redirect: %w", err)
		}
		// A 301, 302 or 303 makes a GET of a POST: nothing would be
		// uploaded, and the GET's answer would pass for success.
		if req.Method != via[0].Method {
			return fmt.Errorf("redirect to %s turns %s into %s; use the server's and repository's current address", req.URL.Redacted(), via[0].Method, req.Method)
		}
		if check != nil {
			return check(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cc
}

// secureURL reports an error unless raw is an https URL, or an http URL
// to this machine (for tests and local mirrors). Tokens and downloaded
// programs must not cross the network in the clear.
func secureURL(raw string) error {
	u, err := redact.Parse(raw)
	if err != nil {
		return err
	}
	switch {
	case u.Scheme == "https" && u.Host != "":
		return nil
	case u.Scheme == "http":
		h := u.Hostname()
		if ip := net.ParseIP(h); h == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
	}
	return fmt.Errorf("%s: not an https URL", u.Redacted())
}

// writeAtomic writes data to a temporary file next to p and renames it,
// so concurrent writers and readers never see a partial file.
func writeAtomic(p string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), perm)
	}
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// FlatpakOptions configure [Builder.Flatpak]. The zero value packages
// the linux/amd64 build with pack's default runtime and permissions.
type FlatpakOptions struct {
	// Icons replace App.Icons; nil keeps them.
	Icons []string
	// Target is the build to package. Zero means linux/amd64.
	Target Target
	// Dir is where the manifest and its files go, relative to the
	// project root. Empty means OutDir/flatpak. The folder app in it is
	// replaced; Run fails if it has files that no Flatpak step wrote.
	Dir string
	// Runtime, RuntimeVersion and Permissions are passed to
	// pack.FlatpakOptions; empty means pack's defaults.
	Runtime, RuntimeVersion string
	Permissions             []string
}

// Flatpak adds a step that writes a flatpak-builder manifest for one
// Linux build of exe, as Dir/ID.json with the files it installs under
// Dir/app (see pack.App.Flatpak). Building the Flatpak itself is left to
// flatpak-builder. app is copied and completed as for [Builder.AppImage]
// when the step is made; the step depends
// on exe and is cacheable like [Builder.AppImage]. It panics if exe is
// not built for the target, and like [Builder.Step].
func (b *Builder) Flatpak(name string, exe *Step, app *pack.App, opt *FlatpakOptions) *Step {
	o := FlatpakOptions{}
	if opt != nil {
		o = *opt
	}
	if o.Target == (Target{}) {
		o.Target = Target{OS: "linux", Arch: "amd64"}
	}
	if exe.Binary(o.Target) == "" {
		panic(fmt.Sprintf("build: Flatpak needs %s built for %s", exe.name, o.Target))
	}
	a := b.appCopy(app, o.Icons)
	a.Executable = exe.Binary(o.Target)
	dir := b.abs(o.Dir, filepath.Join(b.outDir, "flatpak"))
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		_, err := a.Flatpak(dir, &pack.FlatpakOptions{
			Executable: a.Executable, Runtime: o.Runtime, RuntimeVersion: o.RuntimeVersion, Permissions: o.Permissions,
		})
		return err
	})
	s.DependOn(exe).Key(appKey(a, o)).Inputs(a.Icons...)
	s.Outputs(filepath.Join(dir, a.ID+".json"), filepath.Join(dir, "app"))
	return s
}

// MacAppOptions configure [Builder.MacApp]. The zero value uses the
// app's icons.
type MacAppOptions struct {
	// Icons replace App.Icons; nil keeps them. .icns sizes are 16, 32,
	// 64, 128, 256, 512 and 1024 pixels.
	Icons []string
}

// MacApp adds a step that writes OutDir/Name.app from exe's darwin
// builds: one build is used as is, several (amd64 and arm64) are merged
// into a universal binary first (pack.Universal). The bundle is ad-hoc
// signed by the Go linker, which runs locally; Developer ID signing and
// notarization need Apple's tools on a Mac, after this step. app is
// copied and completed as for [Builder.AppImage] when the step is made;
// the step depends on exe and is
// cacheable like [Builder.AppImage]. It panics if exe has no darwin
// target, and like [Builder.Step].
func (b *Builder) MacApp(name string, exe *Step, app *pack.App, opt *MacAppOptions) *Step {
	o := MacAppOptions{}
	if opt != nil {
		o = *opt
	}
	a := b.appCopy(app, o.Icons)
	targets := targetsFor(exe, "darwin", "MacApp")
	work := filepath.Join(b.cacheDir, "macapp", name)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		if err := os.MkdirAll(work, 0o755); err != nil {
			return err
		}
		a := a
		// The bundle names its executable after the file.
		a.Executable = filepath.Join(work, a.Name)
		var thin []string
		for _, t := range targets {
			thin = append(thin, exe.Binary(t))
		}
		var err error
		if len(thin) == 1 {
			err = copyFile(a.Executable, thin[0], 0o755)
		} else {
			err = pack.Universal(a.Executable, thin...)
		}
		if err != nil {
			return err
		}
		_, err = a.Bundle(b.outDir)
		return err
	})
	s.DependOn(exe).Key(appKey(a, o)).Inputs(a.Icons...)
	s.Outputs(filepath.Join(b.outDir, a.Name+".app"))
	return s
}

func copyFile(dst, src string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// ArchiveOptions configure [Builder.Archive]. The zero value archives
// the bare binaries, named with [Builder.Version] and stamped with
// [Builder.SourceDate].
type ArchiveOptions struct {
	// Version goes into the archive names. Empty means
	// [Builder.Version]. It may only hold letters, digits and ". + -"
	// (see [Builder.Version]); otherwise Run fails when the step is to
	// run.
	Version string
	// Files are added next to the binary (README, LICENSE), relative to
	// the project root; they are inputs of the step. In the archive the
	// binary always has mode 0755; a file here has 0755 if it is
	// executable on disk or starts with "#!" (a script), and 0644
	// otherwise, so archives built on Windows, which has no executable
	// bit, come out the same.
	Files []string
	// ModTime fixes every file time in the archives. Zero means
	// [Builder.SourceDate].
	ModTime time.Time
}

// Archive adds a step that writes one archive per target of exe:
// OutDir/NAME-VERSION-OS-ARCH.zip for Windows, .tar.gz otherwise, each
// holding a folder of the same name with the binary and Files. The step
// depends on exe and is cacheable. It panics like [Builder.Step].
func (b *Builder) Archive(name string, exe *Step, opt *ArchiveOptions) *Step {
	o := ArchiveOptions{}
	if opt != nil {
		o = *opt
		o.Files = append([]string(nil), o.Files...)
	}
	info := mustExe(exe, "Archive")
	if o.Version == "" {
		o.Version = b.Version()
	}
	base := func(t Target) string { return versioned(info.name, o.Version) + "-" + t.OS + "-" + t.Arch }
	path := func(t Target) string {
		if t.OS == "windows" {
			return filepath.Join(b.outDir, base(t)+".zip")
		}
		return filepath.Join(b.outDir, base(t)+".tar.gz")
	}
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		mtime := o.ModTime
		if mtime.IsZero() {
			mtime = b.SourceDate()
		}
		return forTargets(info.targets, func(t Target) error {
			files := []string{exe.Binary(t)}
			for _, f := range o.Files {
				files = append(files, r.Path(f))
			}
			return writeArchive(path(t), base(t), files, 1, mtime)
		})
	})
	s.DependOn(exe).Key(appKey(o)).Inputs(o.Files...)
	s.invalid = checkVersion(o.Version)
	for _, t := range info.targets {
		s.Outputs(path(t))
	}
	return s
}

// writeArchive writes files (flat, by base name) under folder into a
// zip or tar.gz at out, chosen by its extension. The first nexec files are
// programs; see archiveMode for the modes.
func writeArchive(out, folder string, files []string, nexec int, mtime time.Time) error {
	// Unpacking would leave one of two files of one name, which could
	// replace the program. Windows and macOS do not tell case apart.
	fold := filepath.Ext(out) == ".zip" || strings.Contains(filepath.Base(out), "-darwin-")
	seen := map[string]string{}
	for _, p := range files {
		n := filepath.Base(p)
		if fold {
			n = strings.ToLower(n)
		}
		if q, ok := seen[n]; ok && q != p {
			return fmt.Errorf("archive: %s and %s would both be %s", q, p, filepath.Base(p))
		}
		seen[n] = p
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after the rename
	var add func(name string, fi os.FileInfo, mode os.FileMode, r io.Reader) error
	var finish func() error
	if filepath.Ext(out) == ".zip" {
		zw := zip.NewWriter(f)
		add = func(name string, fi os.FileInfo, mode os.FileMode, r io.Reader) error {
			h, err := zip.FileInfoHeader(fi)
			if err != nil {
				return err
			}
			h.Name, h.Method = name, zip.Deflate
			h.SetMode(mode)
			if !mtime.IsZero() {
				h.Modified = mtime
			}
			w, err := zw.CreateHeader(h)
			if err == nil {
				_, err = io.Copy(w, r)
			}
			return err
		}
		finish = zw.Close
	} else {
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		add = func(name string, fi os.FileInfo, mode os.FileMode, r io.Reader) error {
			h, err := tar.FileInfoHeader(fi, "")
			if err != nil {
				return err
			}
			h.Name, h.Format = name, tar.FormatPAX
			h.Mode = int64(mode)
			h.Uid, h.Gid, h.Uname, h.Gname = 0, 0, "", ""
			h.AccessTime, h.ChangeTime = time.Time{}, time.Time{}
			if !mtime.IsZero() {
				h.ModTime = mtime
			}
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			_, err = io.Copy(tw, r)
			return err
		}
		finish = func() error { return errors.Join(tw.Close(), gz.Close()) }
	}
	for i, p := range files {
		if err := func() error {
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			fi, err := in.Stat()
			if err != nil {
				return err
			}
			if !fi.Mode().IsRegular() {
				return fmt.Errorf("archive: %s is not a regular file", p)
			}
			mode, err := archiveMode(in, fi, i < nexec)
			if err != nil {
				return err
			}
			return add(folder+"/"+filepath.Base(p), fi, mode, in)
		}(); err != nil {
			f.Close()
			return err
		}
	}
	err = finish()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), out)
	}
	return err
}

// archiveMode is the mode a file gets in an archive: 0755 for a program
// (exe) or a file that is executable on disk or starts with "#!", 0644 for
// anything else. It does not take the mode from disk as it is, because on
// Windows no file has an executable bit (os.Stat gives 0666), so a Linux
// or macOS binary archived there would not run once unpacked (#185), and
// on other systems the umask would leak into the archive. f is left at its
// start.
func archiveMode(f *os.File, fi os.FileInfo, exe bool) (os.FileMode, error) {
	if exe || fi.Mode().Perm()&0o111 != 0 {
		return 0o755, nil
	}
	var magic [2]byte
	n, _ := io.ReadFull(f, magic[:])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if n == 2 && string(magic[:]) == "#!" {
		return 0o755, nil
	}
	return 0o644, nil
}
