// Command pack builds Notes for distribution. It runs on any OS:
//
//	go run ./apps/notes/pack -version 0.1.0 -out dist
//
// writes dist/Notes.app (a universal macOS bundle for arm64 and amd64,
// with its icon and the Markdown document type) and, for Linux,
// dist/notes-linux-amd64 with dist/win.radon.Notes.desktop and a PNG
// icon, the pieces an AppImage or Flatpak is assembled from.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"git.radon.win/radon/radlib-go/app/pack"
	"git.radon.win/radon/radlib-go/sys/assoc"
	"git.radon.win/radon/radui-go/apps/notes/internal/brand"
)

const appID = "win.radon.Notes"

func main() {
	version := flag.String("version", "0.1.0", "version number")
	out := flag.String("out", "dist", "output folder")
	flag.Parse()
	if err := run(*version, *out); err != nil {
		log.Fatal(err)
	}
}

func run(version, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "notes-pack")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	// Icons, drawn at each size so small ones stay crisp.
	var icons []string
	for _, size := range []int{16, 32, 64, 128, 256, 512, 1024} {
		var b bytes.Buffer
		if err := png.Encode(&b, brand.Icon(size)); err != nil {
			return err
		}
		p := filepath.Join(tmp, fmt.Sprintf("icon-%d.png", size))
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			return err
		}
		icons = append(icons, p)
	}

	// macOS: both architectures merged into one universal binary.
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
	app := &pack.App{
		ID: appID, Name: "Notes", Version: version, Executable: uni,
		Icons:     icons,
		Copyright: "radon.win",
		Category:  "public.app-category.productivity",
		Types: assoc.Types{
			Files: []assoc.FileType{{MIME: "text/markdown", Patterns: []string{"*.md", "*.markdown"}, UTI: "net.daringfireball.markdown"}},
		},
	}
	bundle, err := app.Bundle(out)
	if err != nil {
		return err
	}
	fmt.Println("wrote", bundle)

	// Linux: the binary, a desktop entry and the icon.
	bin := filepath.Join(out, "notes-linux-amd64")
	if err := build(bin, "linux", "amd64"); err != nil {
		return err
	}
	desktop := "[Desktop Entry]\nType=Application\nName=Notes\nComment=Markdown notes\nExec=notes %F\nIcon=" + appID +
		"\nTerminal=false\nCategories=Office;TextEditor;\nMimeType=text/markdown;\nStartupWMClass=" + appID + "\n"
	if err := os.WriteFile(filepath.Join(out, appID+".desktop"), []byte(desktop), 0o644); err != nil {
		return err
	}
	var b bytes.Buffer
	png.Encode(&b, brand.Icon(256))
	if err := os.WriteFile(filepath.Join(out, appID+".png"), b.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", bin)
	return nil
}

// build compiles the app for one platform, without cgo.
func build(out, goos, goarch string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, "git.radon.win/radon/radui-go/apps/notes")
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
