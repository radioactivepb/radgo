package build_test

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/app/build"
	"git.radon.win/radon/radgo/radlib/app/pack"
)

// A build.go is a main package; Main reads os.Args. Here Options.Args
// stands in for the command line "-Dname=radlib greet".
func Example() {
	dir, _ := os.MkdirTemp("", "build-example")
	defer os.RemoveAll(dir)

	b := build.New(&build.Options{Dir: dir, Args: []string{"-Dname=radlib", "greet"}, Stderr: io.Discard})
	name := b.String("name", "world", "who to greet")

	hello := b.Step("hello", func(ctx context.Context, r *build.Run) error {
		r.Printf("hello,")
		return nil
	})
	b.Step("greet", func(ctx context.Context, r *build.Run) error {
		r.Printf("%s", name)
		return nil
	}).DependOn(hello).Describe("greet someone")

	if err := b.Run(context.Background()); err != nil { // b.Main() in a build.go
		fmt.Println(err)
	}
	// Output:
	// hello,
	// radlib
}

// A step that declares its inputs and outputs is skipped while they are
// unchanged.
func ExampleStep_Inputs() {
	dir, _ := os.MkdirTemp("", "build-example")
	defer os.RemoveAll(dir)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("one"), 0o644)

	for i := 0; i < 2; i++ {
		b := build.New(&build.Options{Dir: dir, Args: []string{"copy"}, Stderr: io.Discard})
		b.Step("copy", func(ctx context.Context, r *build.Run) error {
			fmt.Println("copying")
			data, err := os.ReadFile(r.Path("notes.txt"))
			if err != nil {
				return err
			}
			os.MkdirAll(r.OutDir(), 0o755)
			return os.WriteFile(filepath.Join(r.OutDir(), "notes.txt"), data, 0o644)
		}).Inputs("notes.txt").Outputs("dist/notes.txt")
		if err := b.Run(context.Background()); err != nil {
			fmt.Println(err)
		}
	}
	// Output:
	// copying
}

// The -n flag prints the plan instead of running it.
func ExampleBuilder_Run_dryRun() {
	b := build.New(&build.Options{Dir: os.TempDir(), Args: []string{"-n", "check"}})
	test := b.Test("test", nil)
	vet := b.Vet("vet", &build.VetOptions{Targets: build.MustTargets("linux/386", "darwin/arm64")})
	b.Group("check", test, vet)
	b.Run(context.Background())
	// Output:
	// test
	// vet
	// check (group)
}

// A release: cross-compiled binaries, Linux and macOS packages,
// archives, checksums and signatures, published to a Forgejo release.
// Run "go run build.go -Dversion=1.2.0 release" to make it.
func ExampleBuilder_Publish() {
	b := build.New(nil)
	version := b.Version() // -Dversion=..., or from git describe

	notes := b.Exe("notes", "./cmd/notes", &build.ExeOptions{
		Targets: build.MustTargets("linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"),
		LDFlags: []string{"-X main.version=" + version},
		Strip:   true,
	})
	app := &pack.App{ID: "org.example.Notes", Name: "Notes", Version: version, Icons: []string{"assets/icon-512.png"}}
	appimage := b.AppImage("appimage", notes, app, nil)
	mac := b.MacApp("macapp", notes, app, nil)
	archives := b.Archive("archives", notes, &build.ArchiveOptions{Version: version, Files: []string{"README.md", "LICENSE"}})
	sums := b.Checksums("checksums", nil, appimage, archives)
	sig := b.Sign("sign", &build.SignOptions{KeyFile: "~/.minisign/release.key"}, appimage, archives, sums)
	b.Publish("release", &build.Release{
		Server: "https://codeberg.org",
		Repo:   "example/notes",
		Tag:    "v" + version,
		Token:  os.Getenv("FORGEJO_TOKEN"),
	}, appimage, archives, sums, sig).DependOn(mac).Describe("publish a release")
	b.Main()
}

// A complete build.go for a desktop program: go run build.go package
// builds the .app, AppImages, Flatpak manifest and archives;
// go run build.go release checks, signs (with -Dsign-key) and uploads.
func ExampleBuilder_App() {
	b := build.New(nil)
	b.App(&build.AppSpec{
		App: pack.App{
			ID: "org.example.Pad", Name: "Pad",
			Summary:    "Plain-text editor",
			Categories: []string{"Utility", "TextEditor"},
		},
		Icon: func(size int) image.Image {
			img := image.NewRGBA(image.Rect(0, 0, size, size))
			draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{40, 90, 200, 255}), image.Point{}, draw.Src)
			return img
		},
		Files: []string{"README.md", "LICENSE"},
		Release: &build.Release{
			Server: "https://codeberg.org",
			Repo:   "example/pad",
			Token:  os.Getenv("FORGEJO_TOKEN"),
		},
	})
	b.Main()
}

// Windows programs with an icon, version information and the default
// manifest, from build.go or from go generate.
func ExampleWinResources() {
	b := build.New(nil)
	b.Exe("tool", "./cmd/tool", &build.ExeOptions{
		Targets: build.MustTargets("windows/amd64", "windows/arm64"),
		Windows: &build.WinResources{
			Icons:       []string{"assets/icon-16.png", "assets/icon-32.png", "assets/icon-256.png"},
			Version:     b.Version(),
			ProductName: "Tool",
			Company:     "Example Ltd",
			Copyright:   "© 2026 Example Ltd",
		},
	})
	b.Main()

	// Without a build step: write the object next to the main package.
	res := &build.WinResources{ProductName: "Tool", Version: "1.0.0"}
	data, err := res.Syso("amd64")
	if err == nil {
		err = os.WriteFile("cmd/tool/rsrc_windows_amd64.syso", data, 0o644)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func ExampleParseTarget() {
	t, err := build.ParseTarget("windows/arm64")
	fmt.Println(t.OS, t.Arch, t.ExeName("app"), err)
	// Output: windows arm64 app.exe <nil>
}

// A Mac app for the App Sandbox ships the helper that radui/gfx/gpu runs the
// graphics driver in, signed to inherit the app's sandbox.
func ExampleCodeSign_sandbox() {
	b := build.New(nil)
	b.App(&build.AppSpec{
		App: pack.App{ID: "org.example.Pad", Name: "Pad"},
		Programs: []build.Program{
			{Name: "gpuhelper", Main: "git.radon.win/radon/radgo/radui/gfx/gpu/gpuhelper", OS: "darwin"},
		},
		MacApp: build.MacAppOptions{Sign: build.CodeSign(&build.CodeSignOptions{
			Identity:     "-",                // ad hoc; a real app names its certificate
			Entitlements: "app.entitlements", // with com.apple.security.app-sandbox
			Inherit:      "gpuhelper",
		})},
	})
	b.Main()
}
