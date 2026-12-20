// A module of its own, so radgo's ./... (build, vet, tests, apicompat)
// never includes this throwaway helper. The smoke runners copy the .go
// files into the radgo checkout under test (radlib/zz_radtest021/) and
// build them there, so this go.mod is used only to vet the helper in place.
module radtest.invalid/qa2sys

go 1.24

require git.radon.win/radon/radgo v0.0.0

replace git.radon.win/radon/radgo => ../../..
