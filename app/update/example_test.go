package update_test

import (
	"context"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radlib-go/v2/app/update"
	"git.radon.win/radon/radlib-go/v2/crypto/minisign"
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
