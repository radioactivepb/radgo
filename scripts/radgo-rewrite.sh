#!/usr/bin/env bash
# radgo-rewrite.sh: rewrite radlib-go/radui-go v2 import paths to the radgo module.
#
#   git.radon.win/radon/radlib-go/v2 -> git.radon.win/radon/radgo/radlib
#   git.radon.win/radon/radui-go/v2  -> git.radon.win/radon/radgo/radui
#
# Usage: scripts/radgo-rewrite.sh [dir]   (default: the current directory)
# Run it in radgo on any branch carried over from the old repos, or in an app
# that imported radlib-go/radui-go. In an app it first drops the old require
# lines from go.mod; afterwards run: go get git.radon.win/radon/radgo@latest && go mod tidy
# Historical text (reviews/, release/ notes, CHANGELOG, DECISIONS, PLAN, MIGRATING,
# api-breaks.txt, the apicompat doc.go and DESIGN.md) keeps the old paths. Go files are always rewritten.
set -euo pipefail
dir=${1:-.}
cd "$dir"
# go.mod: drop the old requires (a rewritten require line would be invalid).
if [ -f go.mod ] && grep -Eq 'git\.radon\.win/radon/(radlib|radui)-go/v2' go.mod; then
	go mod edit -droprequire=git.radon.win/radon/radlib-go/v2 -droprequire=git.radon.win/radon/radui-go/v2
fi
pat='git\.radon\.win/radon/(radlib|radui)-go/v2'
# Go files are always rewritten. The history excludes below apply only to other text files.
# The two apicompat docs quote old paths on purpose.
gofiles() {
	if git rev-parse --git-dir >/dev/null 2>&1; then
		git grep -l -I -E "$pat" -- '*.go' ':!scripts/radgo-rewrite.sh' ':!radlib/internal/apicompat/doc.go' ':!go.mod' ':!*/go.mod' || true
	else
		grep -rlI -E "$pat" . --include='*.go' --exclude-dir=.git || true
	fi
}
otherfiles() {
	if git rev-parse --git-dir >/dev/null 2>&1; then
		git grep -l -I -E "$pat" -- . \
			':!*.go' ':!*/reviews/*' ':!reviews/*' ':!*/release/*' ':!release/*' ':!archive/*' \
			':!*CHANGELOG.md' ':!*DECISIONS.md' ':!*PLAN.md' ':!*/testing/reports/*' ':!scripts/radgo-rewrite.sh' ':!MIGRATING.md' ':!api-breaks.txt' \
			':!radlib/internal/apicompat/DESIGN.md' ':!go.mod' ':!*/go.mod' ':!go.sum' ':!*/go.sum' || true
	else
		grep -rlI -E "$pat" . --exclude-dir=.git --exclude='*.go' --exclude=go.mod --exclude=go.sum || true
	fi
}
changed=$(mktemp)
trap 'rm -f "$changed"' EXIT
{ gofiles; otherfiles; } | while IFS= read -r f; do
	sed -i -E \
		-e 's#git\.radon\.win/radon/radlib-go/v2#git.radon.win/radon/radgo/radlib#g' \
		-e 's#git\.radon\.win/radon/radui-go/v2#git.radon.win/radon/radgo/radui#g' "$f"
	printf '%s\n' "$f"
done >"$changed"
# Re-sort import blocks in the Go files that changed (only those).
grep '\.go$' "$changed" | tr '\n' '\0' | xargs -0 -r gofmt -l -w >/dev/null || true
