// Command pack builds Notes for distribution. It runs on any OS:
//
//	go run ./apps/notes/pack -version 0.1.0 -out dist
//
// writes, into dist:
//
//   - Notes.app: a universal macOS bundle (arm64 and amd64) with its icon
//     and the Markdown document type;
//   - Notes-VERSION-x86_64.AppImage and Notes-VERSION-aarch64.AppImage:
//     single-file Linux apps that run on any distribution;
//   - flatpak/win.radon.Notes.json: a flatpak-builder manifest for the
//     prebuilt x86_64 program, with the files it installs in flatpak/app;
//   - notes-linux-amd64 and notes-linux-arm64: the bare programs.
//
// AppImages start with the AppImage type 2 runtime. pack downloads it
// once from github.com/AppImage/type2-runtime into the user cache folder;
// -runtime-dir uses a folder holding runtime-x86_64 and runtime-aarch64
// instead (for offline or pinned builds). -mac=false, -appimage=false
// and -flatpak=false skip a format.
//
// To build and run the Flatpak:
//
//	flatpak-builder --user --install --force-clean build dist/flatpak/win.radon.Notes.json
//	flatpak run win.radon.Notes
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"git.radon.win/radon/radlib-go/app/pack"
	"git.radon.win/radon/radlib-go/sys/assoc"
	"git.radon.win/radon/radlib-go/sys/dirs"
	"git.radon.win/radon/radui-go/apps/notes/internal/brand"
)

const appID = "win.radon.Notes"

// runtimeURL is where AppImage runtimes are downloaded from; %s is the
// architecture (x86_64, aarch64).
const runtimeURL = "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-%s"

type options struct {
	version, out, runtimeDir string
	mac, appImage, flatpak   bool
}

func main() {
	var o options
	flag.StringVar(&o.version, "version", "0.1.0", "version number")
	flag.StringVar(&o.out, "out", "dist", "output folder")
	flag.StringVar(&o.runtimeDir, "runtime-dir", "", "folder with the AppImage runtimes (runtime-x86_64, runtime-aarch64); empty downloads them once to the cache")
	flag.BoolVar(&o.mac, "mac", true, "build the macOS .app")
	flag.BoolVar(&o.appImage, "appimage", true, "build the AppImages")
	flag.BoolVar(&o.flatpak, "flatpak", true, "write the Flatpak manifest")
	flag.Parse()
	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

// linuxArch maps Go architectures to the names AppImages use.
var linuxArch = []struct{ goarch, name string }{{"amd64", "x86_64"}, {"arm64", "aarch64"}}

func run(o options) error {
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "notes-pack")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	// Icons, drawn at each size so small ones stay crisp. Linux icon
	// themes stop at 512.
	var icons, linuxIcons []string
	for _, size := range []int{16, 32, 48, 64, 128, 256, 512, 1024} {
		var b bytes.Buffer
		if err := png.Encode(&b, brand.Icon(size)); err != nil {
			return err
		}
		p := filepath.Join(tmp, fmt.Sprintf("icon-%d.png", size))
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			return err
		}
		if size != 48 { // not an .icns size
			icons = append(icons, p)
		}
		if size <= 512 {
			linuxIcons = append(linuxIcons, p)
		}
	}
	app := &pack.App{
		ID: appID, Name: "Notes", Version: o.version, ReleaseDate: time.Now().UTC(),
		Icons:     icons,
		Copyright: "radon.win",
		Category:  "public.app-category.productivity",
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

	if o.mac {
		// Both architectures merged into one universal binary.
		var thin []string
		for _, arch := range []string{"arm64", "amd64"} {
			p := filepath.Join(tmp, "notes-darwin-"+arch)
			if err := build(p, "darwin", arch); err != nil {
				return err
			}
			thin = append(thin, p)
		}
		uni := filepath.Join(tmp, "Notes") // the bundle names its executable after the file
		if err := pack.Universal(uni, thin...); err != nil {
			return err
		}
		app.Executable = uni
		bundle, err := app.Bundle(o.out)
		if err != nil {
			return err
		}
		fmt.Println("wrote", bundle)
	}

	// Linux: one program per architecture, named "notes" inside the
	// packages.
	app.Icons = linuxIcons
	exes := map[string]string{}
	for _, a := range linuxArch {
		exe := filepath.Join(tmp, a.goarch, "notes")
		if err := build(exe, "linux", a.goarch); err != nil {
			return err
		}
		exes[a.goarch] = exe
		bare := filepath.Join(o.out, "notes-linux-"+a.goarch)
		if err := copyFile(bare, exe); err != nil {
			return err
		}
		fmt.Println("wrote", bare)
	}
	app.Executable = exes["amd64"]

	if o.appImage {
		for _, a := range linuxArch {
			rt, err := runtime(o.runtimeDir, a.name)
			if err != nil {
				return err
			}
			out := filepath.Join(o.out, fmt.Sprintf("Notes-%s-%s.AppImage", o.version, a.name))
			if err := app.AppImage(out, &pack.AppImageOptions{Runtime: rt, Executable: exes[a.goarch]}); err != nil {
				return err
			}
			fmt.Println("wrote", out)
		}
	}

	if o.flatpak {
		perms := append([]string{
			// The default notes folder is Documents/Notes; others are
			// picked with the portal's folder dialog.
			"--filesystem=xdg-documents",
		}, pack.FlatpakPermissions...)
		m, err := app.Flatpak(filepath.Join(o.out, "flatpak"), &pack.FlatpakOptions{RuntimeVersion: "25.08", Permissions: perms})
		if err != nil {
			return err
		}
		fmt.Println("wrote", m)
	}
	return nil
}

// build compiles the app for one platform, without cgo.
func build(out, goos, goarch string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, "git.radon.win/radon/radui-go/apps/notes")
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// runtime returns the path of the AppImage runtime for arch: from dir,
// or downloaded once into the cache folder.
func runtime(dir, arch string) (string, error) {
	name := "runtime-" + arch
	if dir != "" {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("AppImage runtime: %w", err)
		}
		return p, nil
	}
	p := dirs.Default().App("radui-notes-pack").CacheFile(name)
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	url := fmt.Sprintf(runtimeURL, arch)
	fmt.Println("downloading", url)
	resp, err := http.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", err
	}
	if len(b) < 11 || string(b[8:11]) != "AI\x02" {
		return "", errors.New("downloaded file is not an AppImage type 2 runtime")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p+".part", b, 0o755); err != nil {
		return "", err
	}
	return p, os.Rename(p+".part", p)
}

func copyFile(dst, src string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o755)
}
