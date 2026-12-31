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
