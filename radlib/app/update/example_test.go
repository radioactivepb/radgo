package update_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/app/update"
	"git.radon.win/radon/radgo/radlib/crypto/minisign"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// The application side: check, ask, install, restart.
func Example() {
	u := &update.Updater{
		ManifestURL: "https://example.com/myapp/latest.json",
		PublicKey:   "RWQf6LRCGA9i59SLOFxz6NxvASXDJeRtuZykwQepbDEGt87ig1BNpWaE",
		Version:     "1.4.0",
	}
	rel, err := u.Check(context.Background())
	if err != nil {
		log.Print(err)
		return
	}
	if rel == nil {
		return // up to date
	}
	fmt.Println("installing", rel.Version)
	if err := rel.Install(context.Background(), func(done, total int64) {
		fmt.Printf("\r%d%%", done*100/total)
	}); err != nil {
		log.Print(err)
		return
	}
	update.Restart()
}

// The release side, in CI: hash the build, add a patch from the previous
// version, sign the manifest.
func ExampleSignManifest() {
	key, err := minisign.ParsePrivateKey([]byte(os.Getenv("RELEASE_KEY")), nil)
	if err != nil {
		log.Fatal(err)
	}
	sum, size, _ := update.HashFile("dist/myapp-linux-amd64")
	old, _ := os.ReadFile("dist/prev/myapp-linux-amd64")
	cur, _ := os.ReadFile("dist/myapp-linux-amd64")
	patch, _ := update.MakePatch(update.Bsdiff, old, cur)
	os.WriteFile("dist/myapp-1.3.0-1.4.0.bsdiff", patch, 0o644)
	oldSum, _, _ := update.HashFile("dist/prev/myapp-linux-amd64")
	psum, psize, _ := update.HashFile("dist/myapp-1.3.0-1.4.0.bsdiff")

	m := &update.Manifest{
		Version: "1.4.0",
		Notes:   "Faster startup.",
		Assets: []update.Asset{{
			OS: "linux", Arch: "amd64",
			URL: "myapp-linux-amd64", Size: size, SHA256: sum,
			FileSize: size, FileSHA256: sum, // for Updater.Elevate
			Patches: []update.Patch{{
				From: "1.3.0", FromSHA256: oldSum, Format: update.Bsdiff,
				URL: "myapp-1.3.0-1.4.0.bsdiff", Size: psize, SHA256: psum,
			}},
		}},
	}
	manifest, sig, err := update.SignManifest(m, key)
	if err != nil {
		log.Fatal(err)
	}
	os.WriteFile("dist/latest.json", manifest, 0o644)
	os.WriteFile("dist/latest.json.minisig", sig, 0o644)
}

// A Checker on a schedule, with its state kept in the program's
// settings (app/settings) and the rollback after failed starts. The save
// function must have written the state when it returns: Start counts
// the starts of a new version there, and a version that crashes before
// app/settings' delayed save (SaveDelay, half a second by default) would
// otherwise never be rolled back. So it calls Store.Save (opening the
// store with a negative SaveDelay works too).
func ExampleChecker() {
	type Settings struct {
		Update update.State `toml:"update"`
	}
	app := dirs.Default().AppID("org.example.MyApp", "myapp")
	store, err := settings.Open(app, Settings{}, nil)
	if store == nil {
		log.Fatal(err)
	}
	defer store.Close()
	u := &update.Updater{
		ManifestURL: "https://example.com/myapp/latest.json",
		PublicKey:   "RWQf6LRCGA9i59SLOFxz6NxvASXDJeRtuZykwQepbDEGt87ig1BNpWaE",
		Version:     "1.4.0",
	}
	c := update.NewChecker(u, store.Get().Update, func(st update.State) error {
		if err := store.Update(func(s *Settings) { s.Update = st }); err != nil {
			return err
		}
		return store.Save() // written before Start returns, not after SaveDelay
	})
	c.MaxStarts = 3
	if err := c.Start(); errors.Is(err, update.ErrRolledBack) {
		update.Restart() // into the previous version
	}
	if n := c.State().Trial.Notes; n != "" {
		fmt.Println("What's new:", n)
	}
	// ... once the main window is up:
	c.Healthy()

	c.OnRelease = func(rel *update.Release) {
		// Offer it, for example with radui's updateprompt, passing
		// c.Skip and c.Later as OnSkip and OnLater and
		// func(ctx, p) error { return c.Install(ctx, rel, p) } as Install.
	}
	c.OnError = func(err error) { log.Print(err) }
	go c.Run(context.Background())
}
