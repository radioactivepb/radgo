//go:build ignore

// build.go builds, checks and packages radui-go and its Notes app with
// radlib-go's app/build. Run it from the repository root:
//
//	go run build.go -l                         # list steps and options
//	go run build.go                            # vet, test and build Notes for this machine
//	go run build.go check                      # gofmt, vet on five platforms, tests
//	go run build.go -Dversion=0.2.0 package    # Notes.app, AppImages, Flatpak manifest, archives
//	go run build.go -n package                 # show what would run
//
// Output goes to dist/, cache keys to .build-cache/ (both ignored by git).
package main

import (
	"os"
	"path/filepath"
	"strconv"
	"time"

	"git.radon.win/radon/radlib-go/app/build"
	"git.radon.win/radon/radlib-go/app/pack"
	"git.radon.win/radon/radlib-go/sys/assoc"
)

func main() {
	b := build.New(nil)
	version := b.String("version", "0.1.0", "Notes version for packages and archives")
	signKey := b.String("sign-key", "", "minisign secret key file; set to sign the release files")
	runtimeDir := b.String("appimage-runtimes", "", "folder with runtime-x86_64 and runtime-aarch64 (empty: download once)")

	// Checks for the whole repository.
	fmt := b.Fmt("fmt", nil).Describe("check gofmt formatting")
	vet := b.Vet("vet", &build.VetOptions{
		Targets: build.MustTargets("linux/amd64", "linux/386", "linux/arm64", "darwin/arm64", "windows/amd64"),
	}).Describe("go vet on every supported platform")
	test := b.Test("test", nil).Describe("run the tests")
	check := b.Group("check", fmt, vet, test).Describe("gofmt, vet and test")

	// Notes for this machine, for trying it out.
	host := b.Exe("notes-host", "./apps/notes", nil).Describe("build Notes for this machine into dist/bin")

	// Notes for every packaged platform.
	notes := b.Exe("notes", "./apps/notes", &build.ExeOptions{
		Targets: build.MustTargets("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"),
		Strip:   true,
	}).Describe("build Notes for Linux, macOS and Windows")

	icons := b.Cmd("icons", "go", "run", "./apps/notes/internal/icons", "-out", "dist/icons").
		Inputs("apps/notes/internal/brand", "apps/notes/internal/icons").
		Outputs("dist/icons").
		Describe("draw the app icon at every size")
	icon := func(sizes ...int) []string {
		var p []string
		for _, s := range sizes {
			p = append(p, filepath.Join("dist", "icons", "icon-"+strconv.Itoa(s)+".png"))
		}
		return p
	}

	app := &pack.App{
		ID: "win.radon.Notes", Name: "Notes", Version: version,
		// The date, not the time, so packaging stays cached within a day.
		ReleaseDate: time.Now().UTC().Truncate(24 * time.Hour),
		Copyright:   "radon.win",
		Category:    "public.app-category.productivity",
		Types: assoc.Types{
			Files: []assoc.FileType{{MIME: "text/markdown", Patterns: []string{"*.md", "*.markdown"}, UTI: "net.daringfireball.markdown"}},
		},
		Summary: "Write and organize Markdown notes",
		Description: `Notes keeps plain Markdown files in a folder and shows them in a
tree with full-text search, tabs, a live preview, syntax highlighting,
spell checking and PDF export.

It is built on radui-go and radlib-go, in pure Go.`,
		Categories: []string{"Office", "TextEditor"},
		Keywords:   []string{"markdown", "notes", "notebook", "writing"},
		Developer:  "radon.win",
		Homepage:   "https://git.radon.win/radon/radui-go",
	}

	macapp := b.MacApp("macapp", notes, app, &build.MacAppOptions{
		Icons: icon(16, 32, 64, 128, 256, 512, 1024), // .icns sizes
	}).DependOn(icons).Describe("universal Notes.app")
	appimage := b.AppImage("appimage", notes, app, &build.AppImageOptions{
		Icons:      icon(16, 32, 48, 64, 128, 256, 512), // icon themes stop at 512
		RuntimeDir: runtimeDir,
	}).DependOn(icons).Describe("x86_64 and aarch64 AppImages")
	flatpak := b.Flatpak("flatpak", notes, app, &build.FlatpakOptions{
		Icons:          icon(16, 32, 48, 64, 128, 256, 512),
		RuntimeVersion: "25.08",
		// The default notes folder is Documents/Notes; others are picked
		// with the portal's folder dialog.
		Permissions: append([]string{"--filesystem=xdg-documents"}, pack.FlatpakPermissions...),
	}).DependOn(icons).Describe("flatpak-builder manifest")
	archives := b.Archive("archives", notes, &build.ArchiveOptions{
		Version: version, Files: []string{"apps/notes/README.md"},
	}).Describe("bare programs as tar.gz and zip")
	sums := b.Checksums("checksums", appimage, archives).Describe("SHA256SUMS of the AppImages and archives")

	b.Group("package", macapp, appimage, flatpak, archives, sums).Describe("every Notes package")

	// Publishing to the repository's releases on git.radon.win. The
	// .app is a folder and is not uploaded; the archives carry the
	// macOS programs.
	files := []build.Task{appimage, archives, sums}
	if signKey != "" {
		files = append(files, b.Sign("sign", &build.SignOptions{KeyFile: signKey}, appimage, archives, sums).
			Describe("minisign the release files"))
	}
	b.Publish("publish", &build.ForgejoRelease{
		Server:     "https://git.radon.win",
		Repo:       "radon/radui-go",
		Tag:        "notes-v" + version,
		Title:      "Notes " + version,
		Prerelease: true,
		Token:      os.Getenv("RADON_GIT_TOKEN"),
	}, files...).DependOn(check).Describe("upload a Notes release (needs RADON_GIT_TOKEN)")

	b.Default(vet, test, host)
	b.Main()
}
