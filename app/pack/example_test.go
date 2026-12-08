package pack_test

import (
	"log"

	"git.radon.win/radon/radlib-go/app/pack"
	"git.radon.win/radon/radlib-go/sys/assoc"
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
