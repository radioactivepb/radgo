package pack_test

import (
	"log"

	"git.radon.win/radon/radgo/radlib/app/pack"
	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

func Example() {
	// After GOOS=darwin GOARCH=amd64 and GOARCH=arm64 builds:
	if err := pack.Universal("build/notes", "build/notes-amd64", "build/notes-arm64"); err != nil {
		log.Fatal(err)
	}
	app := &pack.App{
		ID:         "org.example.Notes",
		Name:       "Notes",
		Version:    "1.2.0",
		Executable: "build/notes",
		Icons:      []string{"art/icon-512.png", "art/icon-1024.png"},
		Category:   "public.app-category.productivity",
		Types: assoc.Types{
			Schemes: []string{"notes"},
			Files: []assoc.FileType{{
				MIME: "text/markdown", Patterns: []string{"*.md"},
				UTI: "net.daringfireball.markdown", Description: "Markdown document",
			}},
		},
	}
	if _, err := app.Bundle("dist"); err != nil {
		log.Fatal(err)
	}
}

func ExampleApp_AppImage() {
	app := &pack.App{
		ID:         "org.example.Notes",
		Name:       "Notes",
		Version:    "1.2.0",
		Executable: "build/notes-linux-amd64",
		Icons:      []string{"art/icon-256.png", "art/icon-512.png"},
		Summary:    "Write and organize Markdown notes",
		Categories: []string{"Office", "TextEditor"},
		License:    "MIT",
		Types:      assoc.Types{Schemes: []string{"notes"}},
	}
	err := app.AppImage("dist/Notes-x86_64.AppImage", &pack.AppImageOptions{
		Runtime: "tools/runtime-x86_64",
	})
	if err != nil {
		log.Fatal(err)
	}
	// The same description, as a Flatpak:
	if _, err := app.Flatpak("dist/flatpak", nil); err != nil {
		log.Fatal(err)
	}
}
