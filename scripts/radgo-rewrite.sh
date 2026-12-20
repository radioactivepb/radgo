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
# api-breaks.txt) keeps the old paths.
set -euo pipefail
dir=${1:-.}
cd "$dir"
# go.mod: drop the old requires (a rewritten require line would be invalid).
if [ -f go.mod ] && grep -Eq 'git\.radon\.win/radon/(radlib|radui)-go/v2' go.mod; then
	go mod edit -droprequire=git.radon.win/radon/radlib-go/v2 -droprequire=git.radon.win/radon/radui-go/v2
fi
files() {
	if git rev-parse --git-dir >/dev/null 2>&1; then
		git grep -l -I -E 'git\.radon\.win/radon/(radlib|radui)-go/v2' -- . \
			':!*/reviews/*' ':!reviews/*' ':!*/release/*' ':!release/*' ':!archive/*' \
			':!*CHANGELOG.md' ':!*DECISIONS.md' ':!*PLAN.md' ':!*/testing/reports/*' ':!scripts/radgo-rewrite.sh' ':!MIGRATING.md' ':!api-breaks.txt' ':!go.mod' ':!*/go.mod' ':!go.sum' ':!*/go.sum' || true
	else
		grep -rlI -E 'git\.radon\.win/radon/(radlib|radui)-go/v2' . --exclude-dir=.git --exclude=go.mod --exclude=go.sum || true
	fi
}
files | while IFS= read -r f; do
	sed -i -E \
		-e 's#git\.radon\.win/radon/radlib-go/v2#git.radon.win/radon/radgo/radlib#g' \
		-e 's#git\.radon\.win/radon/radui-go/v2#git.radon.win/radon/radgo/radui#g' "$f"
done
# Re-sort import blocks that changed.
git ls-files -z '*.go' 2>/dev/null | xargs -0 -r gofmt -l -w >/dev/null || gofmt -l -w . >/dev/null
