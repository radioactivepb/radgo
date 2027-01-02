#!/usr/bin/env bash
# Builds, vets and tests consumers of radgo against this checkout.
#
#   scripts/downstream.sh                 the apps in testdata/downstream
#   scripts/downstream.sh DIR ...         checkouts of consumer repositories
#
# Each consumer is copied to a temporary directory and built there in a
# temporary go.work that puts this checkout in place of whatever radgo it
# requires. Nothing is written into the consumer or into this checkout.
#
# DOWNSTREAM_P (default 2) is go test -p. DOWNSTREAM_TESTFLAGS adds flags to
# go test, such as -short. With the apps, module downloads are off; with
# consumer repositories, GOPROXY is left as it is, for their other modules.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
mod=git.radon.win/radon/radgo

# A local replacement must never reach a published module.
if grep -Eq '^[[:space:]]*replace([[:space:]]|\()' "$root/go.mod"; then
	echo "go.mod of radgo has a replace directive" >&2
	exit 1
fi
if [ -n "$(git -C "$root" ls-files 'go.work' 'go.work.sum' '*/go.work' '*/go.work.sum' 2>/dev/null)" ]; then
	echo "a go.work file is committed" >&2
	exit 1
fi

if [ $# = 0 ]; then
	set -- "$root"/testdata/downstream/*/
	export GOPROXY=off
fi

tmp=$(mktemp -d)
trap 'rm -rf -- "${tmp:?}"' EXIT
export CGO_ENABLED=0

# check DIR COPY: the consumer in DIR, copied to COPY.
check() {
	local dir=$1 copy=$2 f m versions v mods=()
	mkdir -p "$copy/src"
	(cd "$dir" && tar --exclude=.git -cf - .) | tar -xf - -C "$copy/src"
	while IFS= read -r f; do mods+=("$(dirname "$f")"); done < <(
		find "$copy/src" -name go.mod -not -path '*/testdata/*' -not -path '*/vendor/*' | sort)
	if [ ${#mods[@]} = 0 ]; then
		echo "no go.mod in $dir" >&2
		return 1
	fi
	export GOWORK=off
	for m in "${mods[@]}"; do
		# The copy is elsewhere: relative replacements have to point back
		# at the original's neighbours, and radgo's own is dropped.
		local rel=${m#"$copy/src"} old new
		while read -r old new; do
			[ -n "$old" ] || continue
			case "$old" in
			"$mod" | "$mod@"*) (cd "$m" && go mod edit -dropreplace="$old") ;;
			*) (cd "$m" && go mod edit -replace="$old=$(cd "$dir$rel" && cd "$new" && pwd)") ;;
			esac
		done < <(awk '
			$1 == "replace" && $2 == "(" { block = 1; next }
			block && $1 == ")" { block = 0; next }
			$1 == "replace" || (block && NF) {
				i = ($1 == "replace") ? 2 : 1
				old = $i
				if ($(i + 1) != "=>") { old = old "@" $(i + 1); i++ }
				if ($(i + 2) ~ /^\.\.?(\/|$)/) print old, $(i + 2)
			}' "$m/go.mod")
	done
	export GOWORK="$copy/go.work"
	(cd "$copy" && go work init "$root" "${mods[@]}") || return 1
	versions=$(for m in "${mods[@]}"; do
		awk -v mod="$mod" '{ for (i = 1; i < NF; i++) if ($i == mod && $(i + 1) ~ /^v/) print $(i + 1) }' "$m/go.mod"
	done | sort -u)
	for v in $versions; do
		(cd "$copy" && go work edit -replace="$mod@$v=$root") || return 1
	done
	for m in "${mods[@]}"; do
		echo "-- ${m#"$copy/src"}/ (radgo required: ${versions:-none})"
		# shellcheck disable=SC2086
		(cd "$m" &&
			go vet ./... &&
			go test -p "${DOWNSTREAM_P:-2}" -count=1 ${DOWNSTREAM_TESTFLAGS:-} ./...) || return 1
	done
}

failed=() n=0
for dir in "$@"; do
	n=$((n + 1))
	if ! full=$(cd "$dir" && pwd); then
		failed+=("$dir")
		continue
	fi
	dir=$full
	echo "== $dir"
	# A subshell keeps one consumer's settings away from the next.
	if ! (check "$dir" "$tmp/$n"); then failed+=("$dir"); fi
done
if [ ${#failed[@]} != 0 ]; then
	echo "FAILED: ${failed[*]}" >&2
	exit 1
fi
echo "all $n consumers passed"
