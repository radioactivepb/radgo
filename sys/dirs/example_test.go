package dirs_test

import (
	"fmt"
	"path/filepath"

	"git.radon.win/radon/radlib-go/sys/dirs"
)

// An app's files go in the platform's places: XDG on Linux, Library on
// macOS. Default() describes the running system; New describes another,
// here a Linux user with XDG_CONFIG_HOME set.
func Example() {
	env := map[string]string{"XDG_CONFIG_HOME": "/home/ann/.cfg"}
	d := dirs.New("linux", func(k string) string { return env[k] }, "/home/ann", nil, 1000)
	app := d.App("notes")
	fmt.Println(filepath.ToSlash(app.ConfigFile("settings.toml")))
	fmt.Println(filepath.ToSlash(app.DataDir()))
	fmt.Println(filepath.ToSlash(app.CacheDir()))
	fmt.Println(filepath.ToSlash(d.User(dirs.Documents))) // home, as xdg-user-dir says, without a user-dirs.dirs

	mac := dirs.New("darwin", func(string) string { return "" }, "/Users/ann", nil, 501)
	fmt.Println(filepath.ToSlash(mac.App("notes").ConfigDir()))
	// Output:
	// /home/ann/.cfg/notes/settings.toml
	// /home/ann/.local/share/notes
	// /home/ann/.cache/notes
	// /home/ann
	// /Users/ann/Library/Application Support/notes
}
