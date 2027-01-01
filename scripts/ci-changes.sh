#!/usr/bin/env bash
# Decides which trees a change needs CI for. Reads changed file paths (one
# per line, from the radgo root) on stdin and prints two lines for
# $GITHUB_OUTPUT:
#
#   radlib=true|false   run the RadLib jobs
#   radui=true|false    run the RadUI jobs
#
#   git diff --name-only --no-renames A B | scripts/ci-changes.sh [--github]
#
# Rules (.forgejo/workflows/ci.yml uses the result in each job's `if:`;
# .github/workflows/ci-desktop.yml uses it, with --github, to pick the
# packages its jobs test):
#   - a file under radlib/ runs both trees: RadUI builds on RadLib;
#   - a file under radui/ runs RadUI only;
#   - any other file (go.mod, .forgejo/, scripts/, .gitattributes, ...) runs
#     both;
#   - documentation that no build or test reads runs nothing.
#   - .github/ runs nothing on Forgejo, which never reads it. With --github
#     (the GitHub workflow) it runs both trees, so a change to the GitHub
#     workflow is tested by the workflow it changes.
#
# The documentation lists below are the same as the paths-ignore lists in
# ci.yml, which skip a docs-only push before any job starts, except docs/:
# it runs no tree, but ci.yml is not skipped for it, so that its invariants
# job checks the links and names there. Keep them in step. If they drift, the result is still safe: either a run whose jobs
# all skip, or jobs that run when they need not. See ci.yml for why each
# pattern is there and why there is no plain "**.md".
#
# Bash `case` patterns: `*` matches "/" too, so "release/*.md" covers the
# whole release/ tree like the workflow's "release/**.md".
set -euo pipefail

github=false
if [ "${1:-}" = --github ]; then github=true; fi

# $1 is a path relative to radlib/.
radlib_doc() {
	local p=$1 base=${1##*/}
	case $p in
	*/*) ;;
	*.md) return 0 ;; # *.md at the top of radlib/ only
	esac
	case $p in
	release/*.md | team/*.md | api-review/* | internal/interop/README.md) return 0 ;;
	LICENSE | LICENSES/* | NOTICE) return 0 ;;
	esac
	case $base in
	DESIGN*.md | PROVENANCE.md | SOURCES.md | PICKUP.md) return 0 ;;
	esac
	return 1
}

# $1 is a path relative to radui/.
radui_doc() {
	local p=$1 base=${1##*/}
	case $p in
	*/*) ;;
	*.md) return 0 ;; # *.md at the top of radui/ only
	esac
	case $p in
	release/*.md | a11y/VOICEOVER_CHECKLIST.md | platform/wayland/xkb/gen.md) return 0 ;;
	apps/notes/README.md | apps/notes/docs/* | LICENSE) return 0 ;;
	esac
	case $base in
	DESIGN*.md | *_SKETCH.md) return 0 ;;
	esac
	return 1
}

# $1 is a path outside radlib/ and radui/. .github/ holds the GitHub
# workflow, which Forgejo never runs (see --github above). .agent/ holds
# the working notes and docs/ the guides. archive/ holds
# old reviews, notes and logs (radlib/archive is a Go package; this is not
# it).
root_doc() {
	case $1 in
	*/*) ;;
	*.md) return 0 ;;
	esac
	case $1 in
	.github/*) [ "$github" = false ] && return 0 ;;
	esac
	case $1 in
	LICENSE | LICENSES/* | NOTICE | archive/* | .agent/* | docs/*) return 0 ;;
	release/*.md | team/*.md) return 0 ;;
	esac
	return 1
}

lib=false ui=false n=0
# say why, for the first 20 files that count
why() { n=$((n + 1)); [ "$n" -gt 20 ] || echo "$1" >&2; }
while IFS= read -r f; do
	[ -n "$f" ] || continue
	case $f in
	radlib/*)
		if ! radlib_doc "${f#radlib/}"; then
			lib=true ui=true
			why "radlib+radui: $f"
		fi
		;;
	radui/*)
		if ! radui_doc "${f#radui/}"; then
			ui=true
			why "radui: $f"
		fi
		;;
	*)
		if ! root_doc "$f"; then
			lib=true ui=true
			why "radlib+radui: $f"
		fi
		;;
	esac
done
echo "radlib=$lib"
echo "radui=$ui"
