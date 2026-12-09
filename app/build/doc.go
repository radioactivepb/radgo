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
// Put this in build.go at the module root:
//
//	//go:build ignore
//
//	package main
//
//	import "git.radon.win/radon/radlib-go/app/build"
//
//	func main() {
//		b := build.New(nil)
//		version := b.String("version", "dev", "version stamped into the program")
//
//		app := b.Exe("app", "./cmd/app", &build.ExeOptions{
//			Targets: build.MustTargets("linux/amd64", "linux/arm64", "darwin/arm64", "windows/amd64"),
//			LDFlags: []string{"-X main.version=" + version},
//		}).Describe("build the program for every platform")
//		test := b.Test("test", nil).Describe("run the tests")
//		vet := b.Vet("vet", &build.VetOptions{Targets: build.MustTargets("linux/386", "darwin/arm64")})
//		b.Group("check", test, vet).Describe("vet and test")
//		b.Archive("dist", app, &build.ArchiveOptions{Version: version}).Describe("one archive per platform")
//
//		b.Default(test, app)
//		b.Main()
//	}
//
// Then:
//
//	go run build.go               # the default steps: test and app
//	go run build.go -l            # list steps and options
//	go run build.go -Dversion=1.2.0 -j4 dist
//	go run build.go -n dist       # print the plan without running it
//
// The //go:build ignore line keeps build.go out of the module's own
// packages; go run still compiles it with the module's go.mod.
//
// # Steps
//
// A [Step] is a named node in the graph. [Builder.Step] makes one from a
// Go function; [Builder.Cmd] runs a command; [Builder.Exe],
// [Builder.Test], [Builder.Vet], [Builder.Generate] and [Builder.Fmt]
// wrap the go tool; [Builder.AppImage], [Builder.Flatpak],
// [Builder.MacApp] and [Builder.Archive] package an [Exe] with app/pack
// and the standard archive formats; [Builder.Checksums], [Builder.Sign]
// and [Builder.Publish] make a release. [Builder.Group] names a set of
// steps.
//
// [Step.DependOn] orders steps. When several are asked for, independent
// steps run in parallel, at most -j at a time (default: the number of
// CPUs). A step that fails cancels the context of the others, and the
// run reports every failure.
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
// # Options
//
// [Builder.String], [Builder.Bool] and [Builder.Int] declare typed
// options set with -Dname=value. They return the value at once, so
// they are ordinary Go values while the graph is described. Unknown
// names and malformed values are reported when the build runs.
//
// # Flags
//
//	-Dname=value  set an option (-Dname alone sets a bool option to true)
//	-j N          run at most N steps at once
//	-n            dry run: print the steps that would run, run nothing
//	-f            force: ignore the cache
//	-v            verbose: print each command
//	-l, -h        list steps, options and flags
//
// # Concurrency
//
// A [Builder] is described from one goroutine, then run once with
// [Builder.Main] or [Builder.Run]. Step functions run on their own
// goroutines, in parallel with other steps; each gets its own [Run].
//
// # Status
//
// Experimental: new in December 2026 and used by radui-go's build.go.
// [Builder.Publish] is tested against a fake server written from the
// Gitea and Forgejo API documentation, not against a live server.
// Watch mode and a CI workflow generator are not implemented.
package build
