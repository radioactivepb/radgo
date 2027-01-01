// Package build replaces a Makefile with an ordinary Go program. A
// project keeps a build.go at its root that describes its build as a
// graph of steps (compile, test, generate, package, sign, publish), and
// runs it with
//
//	go run build.go [flags] [step...]
//
// There is no new language and nothing to install: anyone with Go can
// build the project, on Linux, macOS or Windows alike. Steps are typed
// Go, so a typo fails to compile instead of running half a release.
//
// Use it to orchestrate go build, go test and the packaging around them.
// It does not replace the go command: compiling and its cache stay with
// go build. A project with one binary and no packaging needs nothing
// beyond go build and go test.
//
// # Quick start
//
// For a desktop program, put this in build.go at the module root:
//
//	//go:build ignore
//
//	package main
//
//	import (
//		"git.radon.win/radon/radgo/radlib/app/build"
//		"git.radon.win/radon/radgo/radlib/app/pack"
//
//		"example.com/pad/internal/brand"
//	)
//
//	func main() {
//		b := build.New(nil)
//		b.App(&build.AppSpec{
//			App:  pack.App{ID: "org.example.Pad", Name: "Pad", Summary: "Plain-text editor"},
//			Icon: brand.Icon, // func(size int) image.Image
//		})
//		b.Main()
//	}
//
// Then:
//
//	go run build.go               # check and build: gofmt, vet, test, then dist/pad
//	go run build.go -l            # list steps and options
//	go run build.go package       # Pad.app, AppImages, Flatpak manifest, archives, SHA256SUMS
//	go run build.go -n package    # print the plan without running it
//
// [Builder.App] adds the usual steps for a program (see [AppSteps]),
// builds for Linux, macOS and Windows, takes the version from the
// nearest v1.2.3 tag ([Builder.Version]: other tag schemes through
// Options.TagPrefix, -Dversion=... overrides it; shallow CI clones need
// their tags fetched) and stamps
// packages with the last commit's time ([Builder.SourceDate]), so the
// same commit gives the same files. With AppSpec.Release it also signs
// and publishes a Forgejo or Gitea release.
//
// The //go:build ignore line keeps build.go out of the module's own
// packages; go run still compiles it with the module's go.mod.
//
// # Your own steps
//
// Everything App does is built from public steps, and they can be used
// on their own or added next to App's:
//
//	b := build.New(nil)
//	tool := b.Exe("tool", "./cmd/tool", &build.ExeOptions{
//		Targets: build.MustTargets("linux/amd64", "darwin/arm64", "windows/amd64"),
//		LDFlags: []string{"-X main.version=" + b.Version()},
//	}).Describe("build the tool for every platform")
//	test := b.Test("test", nil).Describe("run the tests")
//	b.Archive("dist", tool, nil).Describe("one archive per platform")
//	b.Default(test, tool)
//	b.Main()
//
// # Steps
//
// A [Step] is a named node in the graph. [Builder.Step] makes one from a
// Go function; [Builder.Cmd] runs a command; [Builder.Exe],
// [Builder.Test], [Builder.Vet], [Builder.Generate] and [Builder.Fmt]
// wrap the go tool; [Builder.AppImage], [Builder.Flatpak],
// [Builder.MacApp], [Builder.MacZip], [Builder.FlatpakBundle] and
// [Builder.Archive] package an Exe step's binaries ([Step.Binary]) with
// app/pack and the standard archive formats;
// [Builder.Checksums], [Builder.Sign] and [Builder.Publish] make a
// release. [Builder.Licenses] collects the license notices of what is
// linked into the programs, for the packages to ship.
// [Builder.Group] names a set of steps. Every one returns a
// *Step; output paths are fixed by the step methods, not chosen in
// build.go (except [ChecksumsOptions].File and [FlatpakOptions].Dir). Of two of them that would write one file, the one made later
// fails when it is to run.
//
// In the names of the files the packaging steps write, Name stands for the
// program's name made safe for release servers: ASCII letters, digits,
// '.', '_', '+' and '-' stay, accented Latin letters lose the accent, and
// every run of anything else is one '-'. "Café Pad (Beta)" is released as
// Cafe-Pad-Beta-1.0.0-x86_64.AppImage; the .app inside its zip keeps its
// name. GitHub changes other characters, and SHA256SUMS and .zsync files
// would then name files that are not on the release. A name with no ASCII
// letter or digit is an error.
//
// [Step.DependOn] orders steps. When several are asked for, independent
// steps run in parallel, at most -j at a time (default: the number of
// CPUs). A step that fails cancels the context of the others, and the
// run reports every failure.
//
// # Programs, files and signing
//
// An app of more than one program, such as a window program with a
// command-line tool, names the others in AppSpec.Programs, and they ship
// in every package beside the main one, or only in those for one operating
// system (Program.OS). AppSpec.Files puts documents
// (README, LICENSE) into every package, and AppSpec.Artifacts releases
// the output of your own steps with it.
//
// ExeOptions.SignWindows signs the Windows programs as they are built,
// and the setup program with them. MacAppOptions.Sign signs the .app
// before it is zipped; [CodeSign] does that with Apple's codesign and
// notarytool on a Mac; for an app in Apple's App Sandbox it signs the programs
// that the app starts so that they run there too (CodeSignOptions.Inherit).
// [Builder.Sign] writes minisign signatures of the
// released files.
//
// # Modules below the project
//
// A program of a Go module of its own below the project, such as a
// helper in helper/ with its own go.mod, is built with ExeOptions.Dir:
// the go command runs in that folder and the package counts from it.
// TestOptions, VetOptions, GenerateOptions and, for [Builder.App],
// Program have a Dir too. The Exe step then packages like any other.
//
//	helper := b.Exe("helper", ".", &build.ExeOptions{Dir: "helper"})
//
// # Running the program
//
// [Builder.Foreground] adds a step that runs an Exe step's program with
// the terminal, its output shown as it comes, and [Run.Foreground] does
// the same for any command in a step of your own:
//
//	b.Foreground("run", app, nil)
//	b.Foreground("demo", app, &build.ForegroundOptions{Args: []string{"--demo"}})
//
// Ctrl+C reaches the program, which has [DefaultForegroundGrace] to end,
// and the program's exit code becomes that of build.go (which go run
// prints, while itself ending with 1).
//
// # AppImages of a ready folder
//
// [Builder.AppImage] packs programs that need no shared libraries. A
// program that does, such as one on Qt, can have another tool collect
// them in an AppDir; [Builder.AppImageFromDir] then makes the image of
// that folder, with the pinned runtime, update information and .zsync.
//
// # Flatpaks
//
// [Builder.Flatpak] writes a manifest that copies programs built on this
// machine, which suits pure Go, and can start from a base app
// (FlatpakOptions.Base). A program that has to be built inside the SDK,
// such as a C++ helper against Qt, wants a manifest of your own:
// [Builder.FlatpakManifest] makes it a step that [Builder.FlatpakBundle]
// takes.
//
//	m := b.FlatpakManifest("manifest", "flatpak/org.example.Player.json", &app, nil)
//	b.FlatpakBundle("flatpak", m, nil)
//
// # Installing
//
// [Builder.Install] adds the step that "make install" would be: the
// programs, desktop entry, metainfo, icons and further files under a
// prefix, with a DestDir for distribution packages. It is not one of
// [Builder.App]'s steps; add it like this:
//
//	dest := b.String("destdir", "", "put in front of prefix")
//	prefix := b.String("prefix", build.DefaultInstallPrefix, "where to install")
//	b.Install("install", st.Build, &app, &build.InstallOptions{Prefix: prefix, DestDir: dest})
//
// # Windows resources
//
// [ExeOptions].Windows embeds an icon, version information (shown on
// the Details tab of the file's Properties and by Task Manager) and an
// application manifest in the programs built for Windows, written as a
// .syso object next to the main package; [Builder.App] fills them in
// from its pack.App and icon. The default manifest declares
// per-monitor (v2) DPI awareness, the UTF-8 code page, long path
// awareness and common controls version 6, and asks for no elevation.
// Add zz_appbuild_windows_*.syso to .gitignore, or set
// [AppSpec].NoWindowsResources to keep App from writing it.
// [WinResources.Syso] writes the same object without a build step.
//
// # Windows setup programs
//
// [Builder.WindowsInstaller], or [AppSpec].WindowsInstaller with
// [Builder.App], makes Name-VERSION-windows-ARCH-setup.exe: one file the
// user downloads and opens, which installs the program for that user
// without administrator rights and lists it in "Installed apps". It
// holds the program, the files named in WindowsInstallerOptions.Files and,
// unless the program uninstalls itself, an uninstall.exe.
//
//	b.App(&build.AppSpec{
//		App:              app,
//		Icon:             brand.Icon,
//		WindowsInstaller: &build.WindowsInstallerOptions{},
//	})
//
// The setup program is a small Go program on app/install that the step
// builds, so the step needs a module that requires radgo. It is not
// signed, and Windows SmartScreen warns about unsigned downloads;
// WindowsInstallerOptions.Sign is the hook for Authenticode signing. The
// checksum inside the setup program finds a damaged download, not a
// changed one. Installing, starting and uninstalling with it has been
// tried on Windows 11 (amd64); the arm64 one has not been run.
//
// # Caching
//
// The go tool caches compiling and testing itself, so the go steps
// always run and are fast when nothing changed. Other steps are skipped
// when nothing they read has changed: a step that declares
// [Step.Inputs] (file patterns) or [Step.Key] (strings) is cacheable. Its
// key hashes the step's name, its key strings, the contents of its
// input files and of the outputs of the steps it depends on. When the
// key matches the one stored after its last successful run, and every
// [Step.Outputs] path exists, the step is skipped and reported as
// "• name (up to date)". -f runs everything.
// Keys live in the cache directory (default .build-cache), which belongs
// in .gitignore along with the output directory (default dist).
//
// The cache only sees what a step declares: a step that reads a file it
// does not list will not rerun when that file changes. Packaging steps
// declare their own inputs.
//
// # Output
//
// Each step's output (commands it runs, [Run.Logf]) is kept and shown
// only if the step fails; a line reports each step as it ends, with its
// time, and a summary with the slowest steps closes the run. On a
// terminal, running steps show as live lines below. -v streams all
// output instead and prints each command. [Run.Printf] writes output
// that is the point of a step (a version, a list) straight away.
//
// # Options
//
// [Builder.String], [Builder.Bool] and [Builder.Int] declare typed
// options set with -Dname=value; -Dversion is built in. They return the value at once, so
// they are ordinary Go values while the graph is described. Unknown
// names and malformed values are reported when the build runs.
//
// # Flags
//
//	-Dname=value  set an option (-Dname alone sets a bool option to true)
//	-j N          run at most N steps at once
//	-n            dry run: print the steps that would run, run nothing
//	-f            force: ignore the cache
//	-v            verbose: stream every step's output and print each command
//	-l, -h        list steps, options and flags
//
// # Concurrency
//
// A [Builder] is described from one goroutine, then run once with
// [Builder.Main] or [Builder.Run]. Step functions run on their own
// goroutines, in parallel with other steps; each gets its own [Run].
//
// # Limits
//
// There is no watch mode and no CI workflow generator.
// [Builder.Publish] has been run against a Gitea server, whose API
// Forgejo shares, but against GitHub only as written from its
// documentation. Windows resources are checked by reading them back from
// the object and from programs linked for 386, amd64 and arm64, and
// against llvm-rc's output (byte for byte for the version information,
// icon and manifest), but Explorer's icon and Properties have not been
// looked at.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except what is marked Experimental:
// ExeOptions.SignWindows and publishing to GitHub, which nobody has run
// for real, and Program.OS and CodeSignOptions.Inherit, which are new in 1.4.
//
// Run by hand, December 2026: the AppImage and the Flatpak of radui's
// Notes app (the .flatpak made with and without flatpak-builder) on
// Fedora KDE; CodeSign with a Developer ID, and notarizing, on macOS; the
// setup program on Windows 11 (amd64; the arm64 one has not been run);
// and [Builder.Publish] to a Gitea server.
package build
