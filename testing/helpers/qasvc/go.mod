// A module of its own, so radgo's ./... (build, vet, tests, apicompat)
// never includes this throwaway helper. Build it here with
// "go build -o qasvc ." (qasvc.exe on Windows).
module radtest.invalid/qasvc

go 1.24

require git.radon.win/radon/radgo v0.0.0

replace git.radon.win/radon/radgo => ../../..
