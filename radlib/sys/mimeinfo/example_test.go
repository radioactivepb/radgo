package mimeinfo_test

import (
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/icontheme"
	"git.radon.win/radon/radgo/radlib/sys/mimeinfo"
)

// Fill a file manager's type column and icon for one file.
func Example() {
	path := "notes/plan.md"
	t, err := mimeinfo.TypeOfFile(path)
	if err != nil {
		fmt.Println(err)
		return
	}
	desc := mimeinfo.Comment(t, "de") // "" if the database has none
	if desc == "" {
		desc = t
	}
	theme := &icontheme.Theme{Name: "Adwaita"}
	icon, err := theme.FindAny(mimeinfo.IconNames(t), 16, 1)
	fmt.Println(desc, icon, err)
}

// Guess the type of data that has no file name, such as a download
// whose server sent no Content-Type, from its first bytes.
func ExampleTypeOf() {
	head := []byte("#!/bin/sh\necho hello\n")
	t := mimeinfo.TypeOf("", head)
	if mimeinfo.IsA(t, "text/plain") {
		fmt.Println("show it as text:", t)
	}
}

// Every text type is a kind of text/plain, whatever the database holds.
func ExampleIsA() {
	fmt.Println(mimeinfo.IsA("text/csv", "text/plain"))
	fmt.Println(mimeinfo.IsA("image/png", "image/*"))
	fmt.Println(mimeinfo.IsA("image/png", "text/plain"))
	// Output:
	// true
	// true
	// false
}

// Read a database a program ships itself, here a one-type one written
// on the spot.
func ExampleOpen() {
	dir, err := os.MkdirTemp("", "mimeinfo-example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.WriteFile(filepath.Join(dir, "globs2"), []byte("50:application/x-myapp-project:*.myproj\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "generic-icons"), []byte("application/x-myapp-project:x-office-document\n"), 0o644)
	os.Mkdir(filepath.Join(dir, "application"), 0o755)
	os.WriteFile(filepath.Join(dir, "application", "x-myapp-project.xml"), []byte(
		`<mime-type type="application/x-myapp-project">
  <comment>MyApp project</comment>
  <comment xml:lang="fr">Projet MyApp</comment>
</mime-type>`), 0o644)

	db, err := mimeinfo.Open([]string{dir})
	if err != nil {
		panic(err)
	}
	t := db.TypeOf("Holiday.MYPROJ", nil)
	fmt.Println(t)
	fmt.Println(db.Comment(t, "fr-CA"))
	fmt.Println(db.IconNames(t))
	fmt.Println(db.TypeOf("unknown.bin", []byte{0, 1, 2}))
	// Output:
	// application/x-myapp-project
	// Projet MyApp
	// [application-x-myapp-project x-office-document]
	// application/octet-stream
}
