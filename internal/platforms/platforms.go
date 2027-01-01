// Package platforms is the list of GOOS/GOARCH pairs that radgo builds
// for. CI, the API index and SUPPORT.md follow it: its tests fail when
// SUPPORT.md says something else.
//
// "go run ./internal/platforms/check ./..." builds and vets every pair
// without cgo.
package platforms

// Platform is one GOOS/GOARCH pair.
type Platform struct {
	OS, Arch string

	// Tested reports that CI or a release test runs the tests on this
	// pair. Otherwise it is compiled and vetted only.
	Tested bool
}

// String returns "os/arch".
func (p Platform) String() string { return p.OS + "/" + p.Arch }

// All is every pair, in the order the API index prints them. It is not to
// be modified.
var All = []Platform{
	{"linux", "amd64", true},
	{"linux", "arm64", true},
	{"linux", "386", true},
	{"linux", "arm", false},
	{"darwin", "arm64", true},
	{"darwin", "amd64", false},
	{"windows", "amd64", true},
	{"windows", "arm64", true},
	{"windows", "386", true},
}
