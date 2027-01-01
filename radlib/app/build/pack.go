package build

import (
	"archive/tar"
	"archive/zip"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	slashpath "path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/internal/flatpakrt"
	"git.radon.win/radon/radgo/radlib/internal/redact"
)

// DefaultAppImageRuntimeURL is where [Builder.AppImage] downloads the
// AppImage type 2 runtime from when no RuntimeDir is given; %s is the
// architecture name (x86_64, aarch64, i686, armhf). It names one dated
// release, whose runtimes are checked against SHA-256 sums built into
// this package. A later version of this package may name a newer one.
func DefaultAppImageRuntimeURL() string {
	return "https://github.com/AppImage/type2-runtime/releases/download/" + runtimeRelease + "/runtime-%s"
}

// runtimeRelease is the type2-runtime release that
// DefaultAppImageRuntimeURL names, and runtimeSHA256 its files' sums.
const runtimeRelease = "20251108"

var runtimeSHA256 = map[string]string{
	"x86_64":  "2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d",
	"aarch64": "00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444",
	"i686":    "e72ea0b140a0a16e680713238a6f30aad278b62c4ca17919c554864124515498",
	"armhf":   "e9060d37577b8a29914ec12d8740add24e19ff29012fb1fa0f60daf62db0688d",
}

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

// versioned names a file of name at version.
func versioned(name, version string) string {
	name = fileName(name)
	if version == "" {
		return name
	}
	return name + "-" + version
}

// fileName is name as it appears in the name of an output file: release
// servers change other characters (GitHub stores a space as a dot), and
// SHA256SUMS and .zsync files would then name files that are not there.
// ASCII letters, digits, '.', '_', '+' and '-' stay, accented Latin
// letters lose the accent, and every run of anything else is one '-',
// with none at the start or end of the name.
func fileName(name string) string {
	var sb strings.Builder
	other := false
	for _, r := range name {
		var keep string
		switch {
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r)):
			keep = string(r)
		case unicode.Is(unicode.Mn, r): // an accent written after its letter
			continue
		default:
			keep = unaccented(r)
		}
		if keep == "" {
			other = true
			continue
		}
		if other {
			sb.WriteByte('-')
			other = false
		}
		sb.WriteString(keep)
	}
	return strings.Trim(sb.String(), "-.")
}

// unaccented is the ASCII spelling of an accented Latin letter, or "".
func unaccented(r rune) string {
	for _, l := range [...][2]string{
		{"ÀÁÂÃÄÅ", "A"}, {"àáâãäå", "a"}, {"Ç", "C"}, {"ç", "c"}, {"ÈÉÊË", "E"}, {"èéêë", "e"},
		{"ÌÍÎÏ", "I"}, {"ìíîï", "i"}, {"Ñ", "N"}, {"ñ", "n"}, {"ÒÓÔÕÖØ", "O"}, {"òóôõöø", "o"},
		{"ÙÚÛÜ", "U"}, {"ùúûü", "u"}, {"Ý", "Y"}, {"ýÿ", "y"}, {"Æ", "AE"}, {"æ", "ae"},
		{"Œ", "OE"}, {"œ", "oe"}, {"ß", "ss"},
	} {
		if strings.ContainsRune(l[0], r) {
			return l[1]
		}
	}
	return ""
}

// checkFileName fails for a name that leaves nothing for file names.
func checkFileName(name string) error {
	if fileName(name) == "" {
		return fmt.Errorf("name %q is not usable in file names: it needs a letter from A to Z or a digit", name)
	}
	return nil
}

// appCopy returns a copy of app with icons (if not nil) and the
// builder's version and source date filled in where app has none.
func (b *Builder) appCopy(app *pack.App, icons []string) pack.App {
	if app == nil {
		panic("build: the step needs an app, not nil")
	}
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
	a.Icons = slices.Clone(a.Icons)
	for i, f := range a.Icons {
		a.Icons[i] = b.abs(f, "")
	}
	a.LinuxFiles = b.absValues(a.LinuxFiles)
	a.Resources = b.absValues(a.Resources)
	if a.SVGIcon != "" {
		a.SVGIcon = b.abs(a.SVGIcon, "")
	}
	a.Programs = slices.Clone(a.Programs)
	for i, f := range a.Programs {
		a.Programs[i] = b.abs(f, "")
	}
	return a
}

// absValues returns a copy of m with its paths made absolute against the
// project root.
func (b *Builder) absValues(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = b.abs(v, ".")
	}
	return out
}

// extraInputs are the files of app, besides its icons, that a package
// step reads.
func extraInputs(a *pack.App) []string {
	in := append(values(a.LinuxFiles), values(a.Resources)...)
	if a.SVGIcon != "" {
		in = append(in, a.SVGIcon)
	}
	return append(in, a.Programs...)
}

// values returns the values of m in the order of its keys.
func values(m map[string]string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[k])
	}
	return out
}

// AppImageOptions configure [Builder.AppImage]. The zero value uses the
// app's icons and downloads the pinned runtime once into the cache.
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
	// RuntimeDir. The runtimes of DefaultAppImageRuntimeURL are checked
	// without it. A runtime from another RuntimeURL or from RuntimeDir
	// is trusted as it is unless named here; it becomes the start of
	// every AppImage shipped.
	RuntimeSHA256 map[string]string
	// UpdateInfo is embedded for AppImageUpdate (see pack.AppImageOptions).
	// When it names zsync ("gh-releases-zsync|...", "zsync|URL"), the
	// step also writes the AppImage's .zsync file, which is released with
	// it.
	UpdateInfo string
	// Programs are further Exe steps whose programs ship beside the main
	// one, in usr/bin. Each must be built for the same platforms.
	Programs []*Step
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
//
// An AppImage installs no desktop entry, so on Wayland the program
// should set its own window icon (radui's Window.SetIcon), or the
// compositor shows a generic one.
func (b *Builder) AppImage(name string, exe *Step, app *pack.App, opt *AppImageOptions) *Step {
	o := AppImageOptions{}
	if opt != nil {
		o = *opt
	}
	a := b.appCopy(app, o.Icons)
	targets := targetsFor(exe, "linux", "AppImage")
	o.Programs = programSteps(o.Programs)
	checkPrograms("AppImage", exe, o.Programs)
	extra := map[Target][]string{}
	for _, t := range targets {
		extra[t] = binaries("AppImage", o.Programs, t)
	}
	zsync := strings.Contains(o.UpdateInfo, "zsync")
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
			a.Programs = append(slices.Clone(a.Programs), extra[t]...)
			err = a.AppImage(out[t], &pack.AppImageOptions{Runtime: rt, Executable: exe.Binary(t), UpdateInfo: o.UpdateInfo, ModTime: b.SourceDate()})
			if err != nil || !zsync {
				return err
			}
			return writeZsync(out[t]+".zsync", out[t], b.SourceDate())
		})
	})
	s.DependOn(exe).DependOn(o.Programs...).Key(appKey(a, o), DefaultAppImageRuntimeURL())
	s.invalid = cmp.Or(checkVersion(a.Version), checkFileName(a.Name))
	s.Inputs(a.Icons...).Inputs(extraInputs(&a)...)
	if o.RuntimeDir != "" {
		s.Inputs(o.RuntimeDir)
	}
	for _, t := range targets {
		s.claim(out[t], "give one of the apps another name or version")
		s.Outputs(out[t])
		if zsync {
			s.Outputs(out[t] + ".zsync")
		}
	}
	return s
}

// appImageRuntime returns the runtime's path for arch, downloading it
// into the cache when needed.
func (b *Builder) appImageRuntime(ctx context.Context, r *Run, o *AppImageOptions, arch string) (string, error) {
	if o.RuntimeURL == DefaultAppImageRuntimeURL() {
		// Naming the default is the default: its sums are checked.
		c := *o
		c.RuntimeURL = ""
		o = &c
	}
	name := "runtime-" + arch
	want := strings.ToLower(o.RuntimeSHA256[arch])
	cache := filepath.Join(b.cacheDir, "appimage")
	if o.RuntimeDir == "" && o.RuntimeURL == "" {
		if want == "" {
			want = runtimeSHA256[arch]
		}
		cache = filepath.Join(cache, runtimeRelease)
	}
	if o.RuntimeURL != "" {
		// Another URL is another runtime, not the one downloaded before.
		sum := sha256.Sum256([]byte(o.RuntimeURL))
		cache = filepath.Join(cache, hex.EncodeToString(sum[:8]))
	}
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
	p := filepath.Join(cache, name)
	if _, err := os.Stat(p); err == nil {
		return p, pinned(p)
	}
	pattern := o.RuntimeURL
	if pattern == "" {
		pattern = DefaultAppImageRuntimeURL()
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
		return "", fmt.Errorf("downloading %s: %d %s", shown, resp.StatusCode, http.StatusText(resp.StatusCode))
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
// the linux/amd64 build with DefaultFlatpakRuntimeVersion and pack's
// default permissions.
type FlatpakOptions struct {
	// Icons replace App.Icons; nil keeps them.
	Icons []string
	// Target is the build to package. Zero means linux/amd64.
	Target Target
	// Dir is where the manifest and its files go, relative to the
	// project root. Empty means OutDir/flatpak. The folder app in it is
	// replaced; Run fails if it has files that no Flatpak step wrote.
	Dir string
	// Runtime and RuntimeVersion name the Flatpak runtime. Empty means
	// org.freedesktop.Platform and DefaultFlatpakRuntimeVersion; another
	// Runtime needs its RuntimeVersion. Permissions: nil means
	// pack.FlatpakPermissions.
	Runtime, RuntimeVersion string
	Permissions             []string
	// Programs are further Exe steps whose programs ship beside the main
	// one, in app/bin. Each must be built for the same platforms.
	Programs []*Step
	// Base and BaseVersion name a base app, as in pack.FlatpakOptions.
	// Base needs a BaseVersion.
	//
	// Experimental: new in 1.4.
	Base, BaseVersion string
}

// DefaultFlatpakRuntimeVersion is the org.freedesktop.Platform version
// [Builder.Flatpak] uses when FlatpakOptions names no runtime. A later
// version of this package may name a newer one; set RuntimeVersion to
// stay on one.
func DefaultFlatpakRuntimeVersion() string { return flatpakrt.Version }

// Flatpak adds a step that writes a flatpak-builder manifest for one
// Linux build of exe, as Dir/ID.json with the files it installs under
// Dir/app (see pack.App.Flatpak). Building the Flatpak itself is left to
// flatpak-builder. app is copied and completed as for [Builder.AppImage]
// when the step is made; the step depends
// on exe and is cacheable like [Builder.AppImage]. It panics if exe is
// not built for the target, if only one of Base and BaseVersion is
// given, and like [Builder.Step]. For a program that has to be built
// inside the SDK, write the manifest yourself and use
// [Builder.FlatpakManifest].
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
	if o.RuntimeVersion == "" {
		if o.Runtime != "" && o.Runtime != flatpakrt.Platform {
			panic(fmt.Sprintf("build: Flatpak: Runtime %s needs a RuntimeVersion", o.Runtime))
		}
		o.RuntimeVersion = DefaultFlatpakRuntimeVersion()
	}
	if (o.Base == "") != (o.BaseVersion == "") {
		panic("build: Flatpak: a base app needs both Base and BaseVersion")
	}
	o.Programs = programSteps(o.Programs)
	checkPrograms("Flatpak", exe, o.Programs)
	a := b.appCopy(app, o.Icons)
	a.Executable = exe.Binary(o.Target)
	a.Programs = append(slices.Clone(a.Programs), binaries("Flatpak", o.Programs, o.Target)...)
	dir := b.abs(o.Dir, filepath.Join(b.outDir, "flatpak"))
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		_, err := a.Flatpak(dir, &pack.FlatpakOptions{
			Executable: a.Executable, Runtime: o.Runtime, RuntimeVersion: o.RuntimeVersion, Permissions: o.Permissions,
			Base: o.Base, BaseVersion: o.BaseVersion,
		})
		return err
	})
	s.DependOn(exe).DependOn(o.Programs...).Key(appKey(a, o)).Inputs(a.Icons...).Inputs(extraInputs(&a)...)
	s.claim(filepath.Join(dir, "app"), "set FlatpakOptions.Dir for one of them")
	s.Outputs(filepath.Join(dir, a.ID+".json"), filepath.Join(dir, "app"))
	s.flatpak = &flatpakInfo{manifest: filepath.Join(dir, a.ID+".json"), id: a.ID, name: a.Name, version: a.Version, arch: flatpakArch(o.Target.Arch)}
	return s
}

// MacAppOptions configure [Builder.MacApp]. The zero value uses the
// app's icons.
type MacAppOptions struct {
	// Icons replace App.Icons; nil keeps them. .icns sizes are 16, 32,
	// 64, 128, 256, 512 and 1024 pixels.
	Icons []string
	// Sign, when not nil, is called with the finished bundle's path, to
	// sign it (codesign, on a Mac) and, if wanted, to notarize and
	// staple it. The step reruns when Sign is added or removed, but not
	// when it only does something else; -f reruns it.
	Sign func(ctx context.Context, r *Run, bundle string) error
	// Executable is the program's file name in Contents/MacOS, which is
	// also the command to run it from a terminal. Empty means the bundle's
	// name (App.Name).
	Executable string
	// Programs are further Exe steps whose programs ship beside the main
	// one, in Contents/MacOS. Each must be built for the same platforms.
	Programs []*Step
}

// MacApp adds a step that writes OutDir/Name.app from exe's darwin
// builds: one build is used as is, several (amd64 and arm64) are merged
// into a universal binary first (pack.Universal). With app.AdHocSign the
// bundle is signed ad hoc, on any system; Developer ID signing and
// notarization need Apple's tools on a Mac, in MacAppOptions.Sign. app is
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
	main := o.Executable
	if main == "" {
		main = a.Name
	}
	if strings.ContainsAny(main, `/\`) || main == "." || main == ".." {
		panic(fmt.Sprintf("build: MacApp: Executable %q is not a file name", main))
	}
	o.Programs = programSteps(o.Programs)
	checkPrograms("MacApp", nil, o.Programs, main)
	for _, t := range targets {
		binaries("MacApp", o.Programs, t)
	}
	work := filepath.Join(b.cacheDir, "macapp", name)
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		if err := os.MkdirAll(work, 0o755); err != nil {
			return err
		}
		a := a
		// merge writes one program for every darwin target of step.
		merge := func(out string, step *Step) error {
			var thin []string
			for _, t := range targets {
				thin = append(thin, step.Binary(t))
			}
			if len(thin) == 1 {
				return copyFile(out, thin[0], 0o755)
			}
			return pack.Universal(out, thin...)
		}
		// The bundle names its executables after the files.
		a.Executable = filepath.Join(work, main)
		if err := merge(a.Executable, exe); err != nil {
			return err
		}
		a.Programs = slices.Clone(a.Programs)
		for _, p := range o.Programs {
			out := filepath.Join(work, mustExe(p, "MacApp").name)
			if err := merge(out, p); err != nil {
				return err
			}
			a.Programs = append(a.Programs, out)
		}
		bundle, err := a.Bundle(b.outDir)
		if err == nil && o.Sign != nil {
			err = o.Sign(ctx, r, bundle)
		}
		return err
	})
	s.DependOn(exe).DependOn(o.Programs...).Key(appKey(a, o.Icons, o.Sign != nil, main)).Inputs(a.Icons...).Inputs(extraInputs(&a)...)
	s.claim(filepath.Join(b.outDir, a.Name+".app"), "give one of the apps another name")
	s.Outputs(filepath.Join(b.outDir, a.Name+".app"))
	arch := "universal"
	if len(targets) == 1 {
		arch = targets[0].Arch
	}
	s.mac = &macInfo{bundle: filepath.Join(b.outDir, a.Name+".app"), name: a.Name, version: a.Version, arch: arch}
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
	// the project root; they are inputs of the step. A folder is added
	// under its name with every file in it (not .git or the build's
	// output and cache folders, nor links to folders). Run fails if two
	// different files would have one name in the archive. In the archive the
	// binary always has mode 0755; a file here has 0755 if it is
	// executable on disk or starts with "#!" (a script), and 0644
	// otherwise, so archives built on Windows, which has no executable
	// bit, come out the same.
	Files []string
	// ModTime fixes every file time in the archives. Zero means
	// [Builder.SourceDate].
	ModTime time.Time
	// Programs are further Exe steps whose programs ship beside the main
	// one. Each must be built for the same platforms.
	Programs []*Step
}

// Archive adds a step that writes one archive per target of exe:
// OutDir/NAME-VERSION-OS-ARCH.zip for Windows, .tar.gz otherwise, each
// holding a folder of the same name with the binary and Files. The step
// depends on exe and is cacheable. If another Archive step writes the same
// file, [Builder.Run] fails when the later one is to run. It panics like
// [Builder.Step].
func (b *Builder) Archive(name string, exe *Step, opt *ArchiveOptions) *Step {
	o := ArchiveOptions{}
	if opt != nil {
		o = *opt
		o.Files = append([]string(nil), o.Files...)
	}
	info := mustExe(exe, "Archive")
	o.Programs = programSteps(o.Programs)
	var taken []string
	for _, f := range o.Files {
		taken = append(taken, filepath.Base(b.abs(f, ".")))
	}
	checkPrograms("Archive", exe, o.Programs, taken...)
	for _, t := range info.targets {
		binaries("Archive", o.Programs, t)
	}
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
			progs := append([]string{exe.Binary(t)}, binaries("Archive", o.Programs, t)...)
			files, err := b.archiveFiles(progs, o.Files, t.OS == "windows" || t.OS == "darwin")
			if err != nil {
				return err
			}
			return writeArchive(path(t), base(t), files, len(progs), mtime)
		})
	})
	s.DependOn(exe).DependOn(o.Programs...).Key(appKey(o)).Inputs(o.Files...)
	s.invalid = cmp.Or(checkVersion(o.Version), checkFileName(info.name))
	for _, t := range info.targets {
		s.claim(path(t), "give one of them another Version or program name")
		s.Outputs(path(t))
	}
	return s
}

// archiveFile is one file of an archive: its slash-separated name below
// the archive's folder, and where it is read from.
type archiveFile struct{ name, path string }

// flatFiles names each path by its base name.
func flatFiles(paths []string) []archiveFile {
	out := make([]archiveFile, len(paths))
	for i, p := range paths {
		out[i] = archiveFile{filepath.Base(p), p}
	}
	return out
}

// archiveFiles lists what an archive holds: the programs first, then
// extra, in which a folder brings every file in it under the folder's
// name. A file listed twice is taken once; two files of one name are an
// error, as unpacking would leave one, which could replace the program.
// With fold, names that differ only in case are one, as on Windows and
// macOS.
func (b *Builder) archiveFiles(programs, extra []string, fold bool) ([]archiveFile, error) {
	key := func(name string) string {
		if fold {
			return strings.ToLower(name)
		}
		return name
	}
	out := flatFiles(programs)
	from := map[string]string{}
	for _, f := range out {
		from[key(f.name)] = f.path
	}
	add := func(name, p string) error {
		if other, ok := from[key(name)]; ok {
			if other == p {
				return nil
			}
			return fmt.Errorf("archive: %s and %s would both be %s", other, p, name)
		}
		from[key(name)] = p
		out = append(out, archiveFile{name, p})
		return nil
	}
	for _, f := range extra {
		src := b.abs(f, ".")
		fi, err := os.Stat(src)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			if err := add(filepath.Base(src), src); err != nil {
				return nil, err
			}
			continue
		}
		found, err := b.expandPaths([]string{src})
		if err != nil {
			return nil, err
		}
		for _, p := range found {
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return nil, err
			}
			if err := add(slashpath.Join(filepath.Base(src), filepath.ToSlash(rel)), p); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range out {
		for d := slashpath.Dir(f.name); d != "."; d = slashpath.Dir(d) {
			if other, ok := from[key(d)]; ok {
				return nil, fmt.Errorf("archive: %s is a file (%s) and a folder (of %s)", d, other, f.path)
			}
		}
	}
	return out, nil
}

// writeArchive writes files under folder into a
// zip or tar.gz at out, chosen by its extension. The first nexec files are
// programs; see archiveMode for the modes.
func writeArchive(out, folder string, files []archiveFile, nexec int, mtime time.Time) error {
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
	for i, file := range files {
		p := file.path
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
			return add(folder+"/"+file.name, fi, mode, in)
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

// AppImageFromDirOptions configure [Builder.AppImageFromDir]. The zero
// value makes an image for this machine's architecture with the pinned
// runtime.
//
// Experimental: new in 1.4.
type AppImageFromDirOptions struct {
	// Arch is the GOARCH of the programs in the folder: "amd64",
	// "arm64", "386" or "arm". Empty means this machine's. It picks the
	// runtime and names the file.
	Arch string
	// UpdateInfo, RuntimeDir, RuntimeURL and RuntimeSHA256 are as in
	// AppImageOptions.
	UpdateInfo    string
	RuntimeDir    string
	RuntimeURL    string
	RuntimeSHA256 map[string]string
}

// AppImageFromDir adds a step that makes an AppImage of the AppDir dir
// (relative to the project root) that another step filled, for example
// with linuxdeploy, as OutDir/Name-VERSION-ARCH.AppImage, with its
// .zsync file when UpdateInfo names zsync. Of app only Name and Version
// are used, completed as for [Builder.AppImage]; everything else is what
// the folder holds. Nothing in it is added or changed, and the modes on
// disk count, so the step does not run on Windows; see
// pack.AppImageFromDir for what the folder is checked for.
//
// Make the step that fills the folder a dependency. This one always
// runs.
//
//	img := b.AppImageFromDir("appimage", "dist/Pad.AppDir", &app, nil).DependOn(deploy)
//
// It panics like [Builder.Step].
//
// Experimental: new in 1.4.
func (b *Builder) AppImageFromDir(name, dir string, app *pack.App, opt *AppImageFromDirOptions) *Step {
	o := AppImageFromDirOptions{}
	if opt != nil {
		o = *opt
		o.RuntimeSHA256 = maps.Clone(o.RuntimeSHA256)
	}
	if o.Arch == "" {
		o.Arch = Host().Arch
	}
	appName, version := app.Name, app.Version
	if version == "" {
		version = b.Version()
	}
	arch := appImageArch[o.Arch]
	out := filepath.Join(b.outDir, versioned(appName, version)+"-"+arch+".AppImage")
	zsync := strings.Contains(o.UpdateInfo, "zsync")
	src := b.abs(dir, ".")
	s := b.newStep(name, func(ctx context.Context, r *Run) error {
		rt, err := b.appImageRuntime(ctx, r, &AppImageOptions{RuntimeDir: o.RuntimeDir, RuntimeURL: o.RuntimeURL, RuntimeSHA256: o.RuntimeSHA256}, arch)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(b.outDir, 0o755); err != nil {
			return err
		}
		if err := pack.AppImageFromDir(out, src, &pack.AppImageOptions{Runtime: rt, UpdateInfo: o.UpdateInfo, ModTime: b.SourceDate()}); err != nil || !zsync {
			return err
		}
		return writeZsync(out+".zsync", out, b.SourceDate())
	})
	s.invalid = cmp.Or(checkVersion(version), checkFileName(appName))
	if arch == "" {
		s.invalid = fmt.Errorf("there is no AppImage runtime for GOARCH %s", o.Arch)
	}
	s.claim(out, "give one of the apps another name or version")
	s.Outputs(out)
	if zsync {
		s.Outputs(out + ".zsync")
	}
	return s
}
