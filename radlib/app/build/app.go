package build

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/app/pack"
)

// DefaultAppTargets returns the platforms [Builder.App] builds for when
// AppSpec.Targets is empty: Linux and macOS on amd64 and arm64, and
// Windows on amd64 and arm64. A later version of this package may add
// to the list.
func DefaultAppTargets() []Target {
	return MustTargets("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64")
}

// iconSizes are the sizes an AppSpec.Icon is drawn at; macIconSizes,
// linuxIconSizes and winIconSizes are the subsets .icns files, icon
// themes and Windows icons use.
var (
	iconSizes      = []int{16, 20, 24, 32, 40, 48, 64, 128, 256, 512, 1024}
	macIconSizes   = []int{16, 32, 64, 128, 256, 512, 1024}
	linuxIconSizes = []int{16, 32, 48, 64, 128, 256, 512}
	winIconSizes   = []int{16, 20, 24, 32, 40, 48, 64, 256}
)

// AppSpec describes a desktop program for [Builder.App]. Only App.ID
// and App.Name are required.
type AppSpec struct {
	// App describes the program for every package (see pack.App): ID
	// and Name are required, the rest is optional. An empty Version
	// means [Builder.Version] and a zero ReleaseDate means
	// [Builder.SourceDate]. Executable is filled in. Icons (PNG files)
	// are used when Icon is nil. Unless Terminal is set, the program is
	// linked for Windows without a console window (ExeOptions.GUI). Its
	// LinuxFiles and Resources are relative to the project root.
	App pack.App
	// Main is the main package to build. Empty means ".".
	Main string
	// Exe is the program's file name inside packages and archives (in the
	// .app: MacApp.Executable). Empty means App.Name in lower case without
	// spaces.
	Exe string
	// Icon draws the program's icon at a size in pixels. It is called
	// for each size (16, 20, 24, 32, 40, 48, 64, 128, 256, 512 and 1024;
	// 20, 24 and 40 since 0.3, for Windows) on every run that needs the
	// icons, whatever the targets, from the icons step's goroutine. Nil
	// means App.Icons, or no icon.
	Icon func(size int) image.Image
	// Targets are the platforms to build and package for. Empty means
	// DefaultAppTargets.
	Targets []Target
	// Build sets go build options (LDFlags, Tags, Strip and so on) for
	// every binary; its Targets field is ignored. With a Build.Dir, Main
	// counts from it, and the vet and test steps run there.
	//
	// A nil Build.Windows means resources filled in from App: the icon
	// (from Icon, else the PNG files of App.Icons), Version, Name (as
	// product and description), Developer (as company) and Copyright,
	// with the default manifest. They are left out, with a line in the step's
	// log, when the main package already has its own resource .syso
	// file. See NoWindowsResources to turn them off.
	Build ExeOptions
	// NoWindowsResources turns off the Windows resources App fills in
	// when Build.Windows is nil, so that no
	// zz_appbuild_windows_ARCH.syso file is written into the main
	// package's directory (as before 0.3). It has no effect when
	// Build.Windows is set.
	NoWindowsResources bool
	// Flatpak sets the Flatpak runtime and permissions; its Icons,
	// Target, Dir and Programs fields are ignored.
	Flatpak FlatpakOptions
	// AppImage sets AppImage options, above all RuntimeSHA256 to pin
	// the downloaded runtime. Its Icons and Programs fields are ignored,
	// and -Dappimage-runtimes=DIR replaces its RuntimeDir.
	AppImage AppImageOptions
	// Files are documents that go into every package, relative to the
	// project root (README, LICENSE), or folders of them, which keep
	// their name and what is in them. They go next to the program in the
	// archives and in the setup program's install folder, under
	// share/doc/ID in the AppImages and the Flatpak, and in
	// Contents/Resources of the .app. No two may have the same file
	// name. For other places use App.LinuxFiles, App.Resources and
	// WindowsInstallerOptions.Files.
	Files []string
	// Programs are further programs that ship in every package beside
	// the main one, such as a command-line tool, built like it (Build,
	// except Build.GUI) for the same targets, or for those with one
	// operating system (Program.OS). For a program released on its own,
	// make your own steps and name them in Artifacts.
	Programs []Program
	// MacApp sets options for the .app; its Icons and Programs fields
	// are ignored.
	MacApp MacAppOptions
	// WindowsInstaller, when not nil, adds the "setup" step, which makes a
	// setup program for each Windows target (see
	// [Builder.WindowsInstaller]); they join the packages, the checksums
	// and the release. With Icon and no Icons of its own, the setup
	// program has the drawn icon. It has no effect without a Windows
	// target. Its Programs field is ignored; use AppSpec.Programs.
	WindowsInstaller *WindowsInstallerOptions
	// FlatpakBundle, when not nil, adds the "flatpak-bundle" step, which
	// makes a .flatpak file of the Flatpak manifest (see
	// [Builder.FlatpakBundle]); it joins the packages, the checksums and
	// the release. It needs flatpak-builder on the machine that builds,
	// unless FlatpakBundleOptions.NoSandbox is set.
	// It has no effect without a Linux target.
	FlatpakBundle *FlatpakBundleOptions
	// Artifacts are your own steps whose output files are released too:
	// they join the packages, the checksums, the signatures and the
	// release, as the archives of a second program do. Make them before
	// calling App.
	Artifacts []*Step
	// Release, when not nil, adds the sign and release steps that
	// publish the packages and checksums to a Forgejo, Gitea or GitHub
	// release. An empty Tag means Options.TagPrefix ("v") +
	// version and an empty
	// Title means "Name version". When the tag is empty or contains
	// [Builder.Version], the release step fails unless the version is
	// a tagged, unmodified commit or was given with -Dversion, so that
	// a stray run cannot create a tag such as v1.2.0-3-g1a2b3c4-dirty
	// on the server.
	Release *Release
}

// AppSteps are the steps [Builder.App] adds, for customizing them
// (DependOn, Describe) or building more on top. Steps for platforms
// that are not targets are nil.
type AppSteps struct {
	Fmt, Vet, Test *Step // gofmt check; go vet per target; go test
	Check          *Step // "check": Fmt, Vet and Test
	Build          *Step // "build": the program for this machine, as OutDir/EXE
	Binaries       *Step // "binaries": the program for every target
	Icons          *Step // "icons": the drawn icons; nil without AppSpec.Icon
	MacApp         *Step // "macapp": OutDir/Name.app (universal when built for both darwin architectures)
	MacZip         *Step // "macapp-zip": the .app as a zip; nil without a darwin target
	AppImage       *Step // "appimage": one AppImage per Linux architecture
	Flatpak        *Step // "flatpak": manifest for linux/amd64 (else linux/arm64)
	FlatpakBundle  *Step // "flatpak-bundle": the .flatpak; nil without AppSpec.FlatpakBundle
	Archives       *Step // "archives": tar.gz per target, zip for Windows
	// WindowsInstaller is "setup": a setup program per Windows target; nil
	// without AppSpec.WindowsInstaller.
	WindowsInstaller *Step
	Checksums        *Step // "checksums": SHA256SUMS of every file that is released
	Package          *Step // "package": every package, archive and the checksums
	Sign             *Step // "sign": minisign signatures, only with Release and -Dsign-key
	Release          *Step // "release": the upload, only with Release; depends on Check
}

// App adds the usual steps for a desktop program in one call: checks,
// builds for every target, packages for each platform (a .app for
// macOS, also zipped, AppImages and a Flatpak manifest for Linux,
// archives for all, with spec.WindowsInstaller setup programs for
// Windows, with spec.FlatpakBundle a .flatpak, and SHA256SUMS) and,
// with spec.Release, signing and publishing. A whole
// build.go can be:
//
//	b := build.New(nil)
//	b.App(&build.AppSpec{
//		App:  pack.App{ID: "org.example.Pad", Name: "Pad", Summary: "Plain-text editor"},
//		Icon: brand.Icon,
//	})
//	b.Main()
//
// Then go run build.go runs check and build (the defaults), and
// go run build.go package builds every package into OutDir. The steps
// are named as in [AppSteps]; Builder.Default is set to Check and
// Build, and a later Builder.Default call replaces them (for example
// b.Default(st.Check, st.Package)). App declares the options
// -Dappimage-runtimes (see AppImageOptions.RuntimeDir) and, with
// Release, -Dsign-key (a minisign secret key file; empty means no
// signatures). Outputs: OutDir/EXE (build), OutDir/bin/OS-ARCH/EXE,
// OutDir/Name.app, OutDir/Name-VERSION-macos-universal.zip,
// OutDir/Name-VERSION-ARCH.AppImage, OutDir/Name-VERSION-ARCH.flatpak,
// OutDir/flatpak/ID.json, OutDir/EXE-VERSION-OS-ARCH.tar.gz (.zip for
// Windows), OutDir/Name-VERSION-windows-ARCH-setup.exe and
// OutDir/SHA256SUMS. Windows programs get an icon,
// version information and a manifest (see AppSpec.Build and
// ExeOptions.Windows), which leaves zz_appbuild_windows_ARCH.syso in
// the main package's directory; AppSpec.NoWindowsResources turns
// this off. App panics if App.ID or App.Name is empty, if two Files
// have one name, if a Program has no Name or Main, a repeated name, or a
// space, "/" or "\" in its name, and if a step name is already used.
func (b *Builder) App(spec *AppSpec) *AppSteps {
	if spec == nil || spec.App.ID == "" || spec.App.Name == "" {
		panic("build: App needs App.ID and App.Name")
	}
	sp := *spec
	if sp.Main == "" {
		sp.Main = "."
	}
	if sp.Exe == "" {
		sp.Exe = strings.ToLower(strings.ReplaceAll(sp.App.Name, " ", ""))
	}
	if len(sp.Targets) == 0 {
		sp.Targets = DefaultAppTargets()
	}
	app := b.appCopy(&sp.App, nil)
	version := app.Version
	if !app.Terminal {
		sp.Build.GUI = true
	}
	if len(sp.Files) > 0 {
		app.LinuxFiles, app.Resources = maps.Clone(app.LinuxFiles), maps.Clone(app.Resources)
		if app.LinuxFiles == nil {
			app.LinuxFiles = map[string]string{}
		}
		if app.Resources == nil {
			app.Resources = map[string]string{}
		}
		seen := map[string]bool{}
		for _, f := range sp.Files {
			base := filepath.Base(b.abs(f, "."))
			if seen[base] {
				panic(fmt.Sprintf("build: App: two Files are named %s", base))
			}
			seen[base] = true
			addIfAbsent(app.LinuxFiles, "share/doc/"+app.ID+"/"+base, b.abs(f, "."))
			addIfAbsent(app.Resources, base, b.abs(f, "."))
		}
	}
	runtimes := b.String("appimage-runtimes", "", "folder with the AppImage runtimes (runtime-x86_64, runtime-aarch64); empty downloads them once")

	st := &AppSteps{}
	st.Fmt = b.Fmt("fmt", nil).Describe("check gofmt formatting")
	st.Vet = b.Vet("vet", &VetOptions{Targets: sp.Targets, Dir: sp.Build.Dir}).Describe("go vet for every target")
	st.Test = b.Test("test", &TestOptions{Dir: sp.Build.Dir}).Describe("run the tests")
	st.Check = b.Group("check", st.Fmt, st.Vet, st.Test).Describe("gofmt, vet and test")

	// Windows resources: from App unless Build.Windows sets them.
	iconDir := filepath.Join(b.cacheDir, "icons")
	iconFile := func(size int) string { return filepath.Join(iconDir, fmt.Sprintf("icon-%d.png", size)) }
	iconFiles := func(sizes []int) []string {
		var out []string
		for _, s := range sizes {
			out = append(out, iconFile(s))
		}
		return out
	}
	winAuto := sp.Build.Windows == nil && !sp.NoWindowsResources
	if winAuto {
		wr := &WinResources{
			Version:     version,
			ProductName: app.Name,
			Company:     app.Developer,
			Copyright:   app.Copyright,
		}
		if sp.Icon != nil {
			wr.Icons = iconFiles(winIconSizes)
		} else {
			for _, f := range app.Icons {
				if !strings.EqualFold(filepath.Ext(f), ".icns") {
					wr.Icons = append(wr.Icons, f)
				}
			}
		}
		sp.Build.Windows = wr
	}

	hostOpt := sp.Build
	hostOpt.Targets, hostOpt.SignWindows = nil, nil
	st.Build = b.exeStep("build", sp.Exe, sp.Main, &hostOpt, true).
		Describe("build " + app.Name + " for this machine as " + filepath.Join(filepath.Base(b.outDir), Host().ExeName(sp.Exe)))
	allOpt := sp.Build
	allOpt.Targets = sp.Targets
	st.Binaries = b.exeStep("binaries", sp.Exe, sp.Main, &allOpt, false).Describe("build " + app.Name + " for every target")

	// Icons: drawn ones, or the files given.
	macIcons, linuxIcons := app.Icons, app.Icons
	st.Build.exe.winAuto, st.Binaries.exe.winAuto = winAuto, winAuto

	var progs, progBuilds []*Step
	names := map[string]bool{strings.ToLower(sp.Exe): true}
	for _, p := range sp.Programs {
		if p.Name == "" || p.Main == "" || strings.ContainsAny(p.Name, `/\ `) {
			panic(fmt.Sprintf("build: App: Programs need a Name, a file name without spaces, and a Main (%q, %q)", p.Name, p.Main))
		}
		if names[strings.ToLower(p.Name)] {
			panic(fmt.Sprintf("build: App: two programs are named %s", p.Name))
		}
		if p.OS != "" && len(p.targets(sp.Targets)) == 0 && !slices.Contains(systems, p.OS) {
			panic(fmt.Sprintf("build: App: the OS of program %s, %q, is no GOOS value", p.Name, p.OS))
		}
		names[strings.ToLower(p.Name)] = true
		one, all := hostOpt, allOpt
		one.GUI, all.GUI = p.GUI, p.GUI
		if p.Dir != "" {
			one.Dir, all.Dir = p.Dir, p.Dir
		}
		if p.OS == "" || p.OS == Host().OS {
			build := b.exeStep("build-"+p.Name, p.Name, p.Main, &one, true).
				Describe("build " + p.Name + " for this machine")
			build.exe.winAuto = winAuto
			st.Build.DependOn(build)
			progBuilds = append(progBuilds, build)
		}
		if all.Targets = p.targets(sp.Targets); len(all.Targets) == 0 {
			continue // no target has the program's system
		}
		bins := b.exeStep("binaries-"+p.Name, p.Name, p.Main, &all, false).
			Describe("build " + p.Name + " for every target")
		if p.OS != "" {
			bins.Describe("build " + p.Name + " for every target with " + p.OS)
		}
		bins.exe.winAuto, bins.exe.os = winAuto, p.OS
		st.Binaries.DependOn(bins)
		progs = append(progs, bins)
	}
	if sp.Icon != nil {
		file, files := iconFile, iconFiles
		macIcons, linuxIcons = files(macIconSizes), files(linuxIconSizes)
		draw := sp.Icon
		st.Icons = b.Step("icons", func(ctx context.Context, r *Run) error {
			for _, size := range iconSizes {
				var buf bytes.Buffer
				if err := png.Encode(&buf, draw(size)); err != nil {
					return err
				}
				// Rewritten only when different, so packaging stays
				// cached while the icon does not change.
				if old, err := os.ReadFile(file(size)); err == nil && bytes.Equal(old, buf.Bytes()) {
					continue
				}
				if err := writeAtomic(file(size), buf.Bytes(), 0o644); err != nil {
					return err
				}
			}
			return nil
		}).Outputs(files(iconSizes)...).Describe("draw the icon at every size")
	}
	withIcons := func(s *Step) *Step {
		if st.Icons != nil {
			s.DependOn(st.Icons)
		}
		return s
	}
	// The Windows builds embed the icon.
	if winAuto && Host().OS == "windows" {
		for _, s := range append(progBuilds, st.Build) {
			withIcons(s)
		}
	}
	for _, t := range sp.Targets {
		if winAuto && t.OS == "windows" {
			for _, s := range append(slices.Clone(progs), st.Binaries) {
				withIcons(s)
			}
			break
		}
	}

	var pkgs []*Step
	var hasDarwin bool
	var linuxTargets []Target
	for _, t := range sp.Targets {
		switch {
		case t.OS == "darwin":
			hasDarwin = true
		case t.OS == "linux" && appImageArch[t.Arch] != "":
			linuxTargets = append(linuxTargets, t)
		}
	}
	var release []*Step
	if hasDarwin {
		mo := sp.MacApp
		mo.Icons, mo.Programs = macIcons, forOS(progs, "darwin")
		st.MacApp = withIcons(b.MacApp("macapp", st.Binaries, &app, &mo)).
			Describe(app.Name + ".app for macOS")
		st.MacZip = b.MacZip("macapp-zip", st.MacApp, nil).Describe(app.Name + ".app as a zip")
		pkgs = append(pkgs, st.MacApp, st.MacZip)
		release = append(release, st.MacZip)
	}
	if len(linuxTargets) > 0 {
		ao := sp.AppImage
		ao.Icons, ao.Programs = linuxIcons, forOS(progs, "linux")
		if runtimes != "" {
			ao.RuntimeDir = runtimes
		}
		st.AppImage = withIcons(b.AppImage("appimage", st.Binaries, &app, &ao)).
			Describe("AppImages for Linux")
		fo := sp.Flatpak
		fo.Icons, fo.Target, fo.Dir = linuxIcons, linuxTargets[0], ""
		fo.Programs = forOS(progs, "linux")
		for _, t := range linuxTargets {
			if t.Arch == "amd64" {
				fo.Target = t
			}
		}
		st.Flatpak = withIcons(b.Flatpak("flatpak", st.Binaries, &app, &fo)).
			Describe("flatpak-builder manifest for " + fo.Target.String())
		pkgs = append(pkgs, st.AppImage, st.Flatpak)
		release = append(release, st.AppImage)
		if sp.FlatpakBundle != nil {
			st.FlatpakBundle = b.FlatpakBundle("flatpak-bundle", st.Flatpak, sp.FlatpakBundle).
				Describe("the .flatpak for " + fo.Target.String())
			pkgs = append(pkgs, st.FlatpakBundle)
			release = append(release, st.FlatpakBundle)
		}
	}
	st.Archives = b.Archive("archives", st.Binaries, &ArchiveOptions{Version: version, Files: sp.Files, Programs: progs}).
		Describe("the bare program per target: tar.gz, zip for Windows")
	release = append(release, st.Archives)
	pkgs = append(pkgs, st.Archives)
	if sp.WindowsInstaller != nil && slices.ContainsFunc(sp.Targets, func(t Target) bool { return t.OS == "windows" }) {
		wo := *sp.WindowsInstaller
		wo.Programs = forOS(progs, "windows")
		if wo.Sign == nil {
			wo.Sign = sp.Build.SignWindows
		}
		if len(sp.Files) > 0 {
			wo.Files = maps.Clone(wo.Files)
			if wo.Files == nil {
				wo.Files = map[string]string{}
			}
			for _, f := range sp.Files {
				addIfAbsent(wo.Files, filepath.Base(b.abs(f, ".")), f)
			}
		}
		drawn := wo.Icons == nil && sp.Icon != nil
		if drawn {
			wo.Icons = iconFiles(winIconSizes)
		}
		st.WindowsInstaller = b.WindowsInstaller("setup", st.Binaries, &app, &wo).
			Describe("setup programs for Windows")
		if drawn {
			withIcons(st.WindowsInstaller)
		}
		release = append(release, st.WindowsInstaller)
		pkgs = append(pkgs, st.WindowsInstaller)
	}
	for _, s := range sp.Artifacts {
		release = append(release, b.own(s))
		pkgs = append(pkgs, s)
	}
	st.Checksums = b.Checksums("checksums", nil, release...).Describe("SHA256SUMS of the released files")
	release = append(release, st.Checksums)
	pkgs = append(pkgs, st.Checksums)
	st.Package = b.Group("package", pkgs...).Describe("every package for every target")

	if sp.Release != nil {
		rel := *sp.Release
		var guard *Step
		if rel.Tag == "" {
			rel.Tag = b.tagPrefix + version
		}
		// A version that git describe made up for an untagged or
		// modified tree would have the server create a tag such as
		// v1.2.0-3-g1a2b3c4-dirty on its default branch, so refuse a
		// tag that carries one.
		if _, given := b.defines["version"]; !given && !taggedVersion(version) && tagEmbeds(rel.Tag, version) {
			guard = b.Step("release-version", func(context.Context, *Run) error {
				return fmt.Errorf("version %q is not a tagged, unmodified commit: tag the commit, pass -Dversion=..., or set a Release.Tag without the version", version)
			}).Describe("refuse to release an untagged or modified tree")
		}
		if rel.Title == "" {
			rel.Title = app.Name + " " + version
		}
		if key := b.String("sign-key", "", "minisign secret key file to sign the release files; empty means unsigned"); key != "" {
			st.Sign = b.Sign("sign", &SignOptions{KeyFile: key}, release...).Describe("minisign the release files")
			release = append(release, st.Sign)
		}
		st.Release = b.Publish("release", &rel, release...).DependOn(st.Check)
		if guard != nil {
			st.Release.DependOn(guard)
		}
		st.Release.
			Describe("check, then upload the packages to " + rel.Repo + " " + rel.Tag)
	}
	b.Default(st.Check, st.Build)
	return st
}

func addIfAbsent(m map[string]string, k, v string) {
	if _, ok := m[k]; !ok {
		m[k] = v
	}
}

// tagEmbeds reports whether tag contains version as a whole word: an
// occurrence not followed by a letter or digit, so the version "dev" is
// found in "hello-vdev" and "hello-dev-1" but not in "devel" or "device".
func tagEmbeds(tag, version string) bool {
	if version == "" {
		return false
	}
	for off := 0; ; {
		i := strings.Index(tag[off:], version)
		if i < 0 {
			return false
		}
		end := off + i + len(version)
		if end == len(tag) {
			return true
		}
		c := tag[end]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return true
		}
		off += i + 1
	}
}

// taggedVersion reports whether v, as Builder.Version derives it from
// git, names a tagged commit with no local changes: not "dev", not the
// "0.0.0-HASH" of an untagged repository, no "-dirty" and no
// "-N-gHASH" distance suffix.
func taggedVersion(v string) bool {
	if v == "" || v == "dev" || strings.HasPrefix(v, "0.0.0-") || strings.HasSuffix(v, "-dirty") {
		return false
	}
	i := strings.LastIndex(v, "-g")
	if i < 0 {
		return true
	}
	hash := v[i+2:]
	j := strings.LastIndexByte(v[:i], '-')
	if j < 0 || len(hash) < 4 {
		return true
	}
	for _, c := range v[j+1 : i] {
		if c < '0' || c > '9' {
			return true
		}
	}
	for _, c := range hash {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return true
		}
	}
	return j+1 == i
}
