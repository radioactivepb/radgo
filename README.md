# radgo

radgo is one Go module, `git.radon.win/radon/radgo`, holding two libraries:

- **RadLib** (`radlib/`) is a Go library that extends the standard library in directions that favor building all sorts of applications: formats, networking, crypto, system integration, text and media.
- **RadUI** (`radui/`) is a Go UI toolkit built on RadLib that shares its ideas: windows and input, a CPU rasterizer, text, and a retained widget toolkit.

They used to be two repos, radlib-go and radui-go. Since Dec 20, 2026 they are one repo and one module.

**Promises**

- **Pure Go, no CGO.** `go build` is all you need. Native OS features are reached through Go-only bindings, never a C toolchain.
- **Stable APIs.** Semantic versioning, strictly kept: nothing breaks within a major version, and breaks are rare, batched and documented. The exceptions are packages and names marked Experimental, which say so in their documentation and may change in a minor release ([API.md](API.md)).
- **Feels like the standard library.** Same naming, error handling and `io` interfaces, so it sits beside stdlib code without friction.
- **Cross-platform desktop.** Linux (Wayland, with X11 best effort; [SUPPORT.md](SUPPORT.md) says what is tested), macOS and Windows, on amd64 and arm64, and on 32-bit x86 where FFI allows. RadUI supports macOS on Apple silicon as it does Linux; what is not yet proven there is named in [radui/README.md](radui/README.md). What on Windows is Experimental or untried is listed under [Windows](radui/README.md#windows).
- **Documented and tested.** Every package has docs, most have runnable examples, and tests run in CI on Linux, macOS and Windows.
- **No dependencies.** Every package uses only the Go standard library and other packages of this module (RadUI uses only the standard library and RadLib); `go.mod` has no `require` lines. Builds stay small, auditable and reproducible.
- **MIT licensed.**

**Design: primitives, not a framework**

RadLib and RadUI aim to be the solid ground an app is built on, not the app's architecture. They cover what most applications reach for, plus plenty of nice-to-haves, but stop short of the kitchen sink: a feature gets in when it's broadly useful *and* composes with the rest. When something is a matter of taste, they give you the pieces and let you decide. Interfaces stay small so you can supply your own parts, defaults are sensible, and where it costs nothing the APIs leave room for directions they don't take yet.

## Install

The repository is private. Tell the Go tool not to use the public proxy for it, and give git credentials for git.radon.win (for example a `~/.netrc` entry or a credential helper):

```
go env -w GOPRIVATE=git.radon.win
go get git.radon.win/radon/radgo@v1.3.0
```

Then import the packages you need:

```go
import (
	"git.radon.win/radon/radgo/radlib/compress/zstd"
	"git.radon.win/radon/radgo/radui/widget"
)
```

The module's minimum is Go 1.24 (the `go` line in go.mod), but build and release with Go 1.26.12 or newer: older standard libraries have known vulnerabilities that govulncheck reports in code this module calls. go.mod sets `toolchain go1.26.12`; that line has no effect on modules that import this one, so apps should set `toolchain go1.26.12` (or newer) in their own go.mod.

## Versions

radgo restarted its version numbers in v0 and continues the RadLib and RadUI 2.x lines:

| radgo | RadLib and RadUI |
|---|---|
| 0.2.0 (no tag) | 2.0.0 |
| v0.2.1 (first radgo tag) | 2.0.1 |
| 0.3.x | 2.1.x |
| 0.4.x | 2.2.x |
| 0.5.x and later | none |

The API is the same as RadLib and RadUI v2 apart from the import paths. Apps that used `radlib-go/v2` or `radui-go/v2` move with one command: see [MIGRATING.md](MIGRATING.md). The old tags are kept here as `legacy/radlib-go/vX` and `legacy/radui-go/vX`.

## Where to read next

- [docs/tour](docs/tour/README.md): a tour of RadUI, from a first window to a small finished app.
- [docs/desktop-tasks.md](docs/desktop-tasks.md): what a desktop app gets ready-made, by task: build an editor, show searchable data, keep settings, run background work, test without a screen.
- [docs/cookbook.md](docs/cookbook.md): start here to find how to do something; tasks and their other names, mapped to packages and runnable examples.
- [radlib/docs/PACKAGES.md](radlib/docs/PACKAGES.md) and [radui/docs/PACKAGES.md](radui/docs/PACKAGES.md): one line per package.
- [docs/apps.md](docs/apps.md): how to lay out, run and test an app. [docs/library-first.md](docs/library-first.md): what belongs in radgo.
- [Testing offline](docs/testing-offline.md): local sockets, headless tests and interpreting skips.
- [llms.txt](llms.txt) and [the API index](docs/api/packages.md): every public package, and a search (`go run ./internal/apiindex -q "play sound"`)
- [radlib/README.md](radlib/README.md): every RadLib package, with examples, limits, known gaps and testing.
- [radui/README.md](radui/README.md): every RadUI package, windows, widgets, drawing, text and platform status.
- [MIGRATING.md](MIGRATING.md): moving an app from radlib-go and radui-go v2.
- [docs/upgrading-from-0.5.md](docs/upgrading-from-0.5.md) and [docs/upgrading-from-0.2.1.md](docs/upgrading-from-0.2.1.md): upgrading an app to 0.5, and from any later version to 0.7.
- [docs/upgrading-from-0.6.md](docs/upgrading-from-0.6.md): upgrading an app from 0.6 to 1.0.
- [docs/stable-in-1.0.md](docs/stable-in-1.0.md): what is Stable in 1.0, package by package.
- [API.md](API.md): API conventions and the stability policy; [docs/api-audit.md](docs/api-audit.md): where the API does not follow them.
- [CHANGELOG.md](CHANGELOG.md): changes by version.
- [.agent/](.agent/HANDOFF.md): for people working on radgo: the current state, open work and decisions.
- [SUPPORT.md](SUPPORT.md): supported Go versions, platforms and versions. [SECURITY.md](SECURITY.md): how to report a vulnerability privately.

## License

MIT, see [LICENSE](LICENSE). Third-party notices are in [NOTICE](NOTICE); the Hunspell and libhyphen ports are MPL-2.0 per file (see [LICENSES/](LICENSES/)). A program with a RadUI window must credit the FreeType Project in its documentation or About window (NOTICE, section U6).
