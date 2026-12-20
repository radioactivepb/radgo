// A module of its own, so radlib's ./... never includes this throwaway
// helper. The smoke runners copy main.go into the radui-go checkout under
// test and build it there; this go.mod (pinned to the radui commit under
// test) is used only to vet the helper in place.
module radtest.invalid/qa2ui

go 1.24

require git.radon.win/radon/radgo/radui v2.0.1-0.20261218190641-983f7ebeea86

require git.radon.win/radon/radgo/radlib v2.0.0 // indirect
