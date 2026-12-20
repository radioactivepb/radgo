// A module of its own, so radlib's ./... (build, vet, tests, apicompat)
// never includes this throwaway helper. The smoke runners copy the .go
// files into the radlib-go checkout under test and build them there, so
// this go.mod is used only to vet the helper in place.
module radtest.invalid/qa2sys

go 1.24

require git.radon.win/radon/radgo/radlib v2.0.0

replace git.radon.win/radon/radgo/radlib => ../../..
