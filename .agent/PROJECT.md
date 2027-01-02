# RadGo project map

[RadGo](../README.md) is a single Go module. [RadLib](../radlib/) covers
formats, networking, system integration and media. [RadUI](../radui/)
uses RadLib for desktop windows, drawing and widgets. Start with the
package under change and its adjacent Go tests. Shared implementation
helpers live in [internal](../internal/).

[go.mod](../go.mod) specifies Go 1.24 and toolchain go1.26.12.
Follow [project rules](../PROJECT.md) and [API compatibility](../API.md).
Keep production code dependency-free and buildable without cgo.

From the root, these checks exercise both libraries on Linux.

    CGO_ENABLED=0 go build ./...
    CGO_ENABLED=0 go test -short -timeout 20m ./...
    GOARCH=386 CGO_ENABLED=0 go test -short -timeout 20m ./...

See [Forgejo CI](../.forgejo/workflows/ci.yml) for individual jobs and
[hardware tests](../radlib/video/internal/vkvideo/HARDWARE_TESTS.md)
for physical device requirements.

## Layout and history

One module, `git.radon.win/radon/radgo`, made on 2026-12-20 from radlib-go
and radui-go. Both histories are merged, so old hashes resolve here. The old
repos are read-only. Old tags are `legacy/radlib-go/vX` and
`legacy/radui-go/vX`. [The issue map](../docs/issue-map.md) translates old
issue numbers. `testing/` holds smoke kits and reports, `release/` the
release notes, `team/` the role texts, `archive/` older plans and hand-offs.

## Branches and access

`main` takes fixes on short `fix/...` branches, merged with `--no-ff`. New
API gathers on a branch named for the next minor, such as `v1.4`; `main` is
merged into it after each release.

Forgejo is the home. The token is in `RADON_GIT_TOKEN`; use it through a
credential helper and never put it in a URL, file or log. If it is missing
or the host is blocked, tell Josh. A blobless clone is much faster. Fetches
can reset when many workers fetch at once; retry.

## Gates before pushing to main or the next minor

- `gofmt -l .` is empty; `CGO_ENABLED=0 go build ./...` and `go vet ./...` pass.
- `go test -short ./...` passes. On touched packages, also `-race` (with
  `CGO_ENABLED=1`) and `GOARCH=386`. The widget race run needs `-timeout 30m`.
- `go run ./radlib/internal/apicompat -only-breaks` passes. A new name in a
  Stable package needs an `Experimental:` mark or a line in `api-new.txt`.
  At each release tag, delete the shipped lines there and in `api-breaks.txt`.
- After changing `radlib/image/gfx`, run `go generate ./radui/gfx/`.
- Test the combined merge before pushing.

- Run gofmt from the toolchain in go.mod (`GOTOOLCHAIN=go1.26.12`); newer
  ones format differently and CI refuses that.
- After a new name or package: `go run ./internal/apiindex`, the widget
  README (gomarkdoc v1.1.0, then `radui/internal/docgen/fixmd`), a line in `docs/PACKAGES.md`, and a row in
  `docs/cookbook.md`. `go test ./internal/docscheck ./internal/apiindex
  ./radlib/internal/docgen/...` checks them.

## CI

Forgejo runs the quick Linux gates; its `-race` jobs run on manual dispatch.
`.forgejo/workflows/mirror.yml` pushes a cleaned copy to the public
github.com/radioactivepb/radgo, where `.github/workflows/ci-desktop.yml`
tests Linux, macOS and Windows. Hashes differ there. Never push to GitHub by
hand and never turn on Forgejo's own push mirror, which would send the
original history. `scripts/ci-status.sh <commit>` reads both sides.

## Machines and team

Josh's machines at the cutover: MacBook (Apple silicon), Windows 11 x86_64
laptop, Windows 11 arm64, Fedora KDE Plasma Wayland x86_64, Raspberry Pi 5.
No VMs. X11 is checked under XWayland (`RADUI_BACKEND=x11`) and on Xvfb.

The team follows the Rad Engineering Team role skills; copies are in
[team/](../team/). No one merges their own unreviewed work, and a reviewer
is never a weaker model than the author. The old roster and flow are in
[history/TEAM.md](history/TEAM.md).
