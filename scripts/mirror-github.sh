#!/usr/bin/env bash
# Pushes a cleaned copy of this repository to GitHub: every branch and tag,
# with the text rules and the author mapping applied to the whole history.
# The same input always gives the same hashes, so later runs are ordinary
# pushes (hashes named in messages stay as written for that reason). Each cleaned commit ends with "Mirrored-from: <Forgejo commit>".
#
# Usage: scripts/mirror-github.sh <source-url> [target-url]
# Without a target it cleans, reports what it would push, and pushes nothing.
# Environment: MIRROR_RULES (git filter-repo --replace-text lines) and
# MIRROR_MAILMAP. Both name what must stay private, so they live in
# Forgejo's Actions secrets and never in the repository.
# MIRROR_SKIP: optional branch name patterns, space separated, to leave out.
# Needs: git, git-filter-repo. Credentials come from git's own helpers.
set -euo pipefail
: "${MIRROR_RULES:?}" "${MIRROR_MAILMAP:?}"
src=$1 dst=${2:-}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$MIRROR_RULES" >"$tmp/rules"
printf '%s\n' "$MIRROR_MAILMAP" >"$tmp/mailmap"
git clone -q --mirror "$src" "$tmp/repo"
cd "$tmp/repo"
set -f
for pat in ${MIRROR_SKIP:-}; do
	git for-each-ref --format='delete %(refname)' "refs/heads/$pat" | git update-ref --stdin
done
set +f
git filter-repo --force --quiet --preserve-commit-hashes --mailmap "$tmp/mailmap" \
	--replace-text "$tmp/rules" --replace-message "$tmp/rules" \
	--commit-callback 'commit.message = commit.message.rstrip() + b"\n\nMirrored-from: " + commit.original_id + b"\n"'
echo "cleaned $(git for-each-ref refs/heads | wc -l) branches and $(git for-each-ref refs/tags | wc -l) tags"
if [ -z "$dst" ]; then echo "no target: nothing pushed"; exit 0; fi
git -c push.negotiate=false push -q --prune --force "$dst" 'refs/heads/*:refs/heads/*' 'refs/tags/*:refs/tags/*'
