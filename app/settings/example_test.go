package settings_test

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/v2/app/settings"
	"git.radon.win/radon/radlib-go/v2/sys/dirs"
)

type Prefs struct {
	Theme    string `toml:"theme"`
	FontSize int    `toml:"font-size"`
}

// A program opens its settings in its own configuration folder, reacts to
// changes and saves them on exit.
func Example() {
	app := dirs.Default().AppID("org.example.Notes", "notes")
	st, err := settings.Open(app, Prefs{Theme: "light", FontSize: 12}, &settings.Options{Watch: true})
	if st == nil {
		log.Fatal(err)
	}
	defer st.Close() // also when err != nil
	switch {
	case errors.Is(err, settings.ErrNewerVersion):
		log.Print("settings are from a newer version and will not be saved")
	case err != nil:
		log.Print(err) // a damaged file: st holds what could be read; tell the user
	}
	st.OnChange(func(old, new Prefs) {
		if new.Theme != old.Theme {
			fmt.Println("switch theme to", new.Theme)
		}
	})
	st.Update(func(p *Prefs) { p.FontSize++ })
}

// Only the keys the program changed away from the defaults are written.
func ExampleStore_Update() {
	dir, _ := os.MkdirTemp("", "settings-example")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "settings.toml")

	st, err := settings.Open(dirs.App{}, Prefs{Theme: "light", FontSize: 12},
		&settings.Options{Path: path, System: []string{}, SaveDelay: -1})
	if err != nil {
		log.Fatal(err)
	}
	st.Update(func(p *Prefs) { p.Theme = "dark" })
	st.Close()

	b, _ := os.ReadFile(path)
	fmt.Print(string(b))
	// Output:
	// theme = "dark"
}

// Options.Migrate moves an old file to the current layout as it is read.
func ExampleOptions_migrate() {
	dir, _ := os.MkdirTemp("", "settings-example")
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "settings.toml")
	os.WriteFile(path, []byte("colour = \"dark\"\n"), 0o600) // version 0

	st, err := settings.Open(dirs.App{}, Prefs{Theme: "light", FontSize: 12}, &settings.Options{
		Path:    path,
		System:  []string{},
		Version: 1,
		Migrate: func(doc map[string]any, from int) error {
			if from == 0 { // 0 -> 1: "colour" was renamed "theme"
				doc["theme"] = doc["colour"]
				delete(doc, "colour")
			}
			return nil
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	fmt.Println(st.Get().Theme)
	// Output:
	// dark
}
