#!/bin/bash
# usage: gates.sh <worktree> <newpkgs...>   (new pkgs as ./path/...)
set -u
cd "$1"; shift
export GOTOOLCHAIN=go1.26.12 GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct
export GOTMPDIR=$(mktemp -d)
trap 'rm -rf "$GOTMPDIR"' EXIT
echo "== gofmt"; gofmt -l . | grep -v '^internal/sketch/.*testdata' ; 
echo "== build"; CGO_ENABLED=0 go build ./... || echo BUILD FAIL
for t in linux/amd64 windows/amd64 darwin/arm64 linux/386; do echo "== vet $t"; GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=0 go vet ./... 2>&1 | tail -5; done
echo "== test -short $*"; go test -short "$@" 2>&1 | grep -v "^ok\|no test files" ; echo "test rc done"
echo "== 386"; GOARCH=386 go test -short "$@" 2>&1 | grep -v "^ok\|no test files"
echo "== race"; CGO_ENABLED=1 go test -race -short "$@" 2>&1 | grep -v "^ok\|no test files"
echo "== apicompat"; go run ./internal/apicompat -old origin/v2 -new HEAD 2>&1 | tail -8
