# 9. Packaging

The program is [radui/examples/tour/09-packaging](../../radui/examples/tour/09-packaging/main.go). Run it with `go run ./radui/examples/tour/09-packaging`.

<img src="../../radui/examples/tour/09-packaging/testdata/window.png" width="420" alt="The About box over the app">

The finished app has a version, an About box, and a [build.go](../../radui/examples/tour/09-packaging/build.go): an ordinary Go program that takes the place of a Makefile.

```go
b := build.New(nil)
b.App(&build.AppSpec{
	App: pack.App{
		ID:         "org.example.Packing", // as appID in main.go
		Name:       "Packing",
		Summary:    "Keep a packing list",
		Categories: []string{"Utility"},
	},
	Icon:  icon,
	Build: build.ExeOptions{LDFlags: []string{"-X main.version=" + b.Version()}},
})
b.Main()
```

From its folder:

```sh
go run build.go            # gofmt, vet, test, then build
go run build.go package    # AppImages, Flatpak manifest, .app, archives, SHA256SUMS
go run build.go -l         # every step and option
```

The packages are in `dist/`. The version comes from the nearest `v1.2.3` git tag. Set `FlatpakBundle` to also make a `.flatpak` file, which needs `flatpak-builder`, and `Release` to sign the files and upload them to a Forgejo or GitHub release. See [app/build](../../radlib/app/build/README.md).

The About box credits the FreeType Project. Every program with a RadUI window has to, there or in its documentation.

```go
const about = "A packing list made with RadUI.\n\n" +
	"Portions of this software are copyright © 2023 The FreeType Project (https://freetype.org). " +
	"All rights reserved."
```

Previous: [Theme and settings](08-theme.md). Back to [the tour](README.md).
