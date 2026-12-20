// A module of its own, so radgo's ./... never includes this throwaway
// helper. The smoke runners copy main.go into the radgo checkout under
// test (radui/zz_radtest021/) and build it there; this go.mod points at
// the radgo checkout this kit sits in and is used only to vet the helper
// in place.
module radtest.invalid/qa2ui

go 1.24

require git.radon.win/radon/radgo v0.0.0

replace git.radon.win/radon/radgo => ../../..
