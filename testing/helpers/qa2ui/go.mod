// A module of its own, so radlib's ./... never includes this throwaway
// helper. The smoke runners copy main.go into the radui-go checkout under
// test and build it there; this go.mod (pinned to the radui commit under
// test) is used only to vet the helper in place.
module radtest.invalid/qa2ui

go 1.24

require git.radon.win/radon/radui-go/v2 v2.0.0-20261217003450-b093a4aeb4ee

require git.radon.win/radon/radlib-go/v2 v2.0.0-20261217003252-2b543638ac5e // indirect
