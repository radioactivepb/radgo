#!/usr/bin/env bash
# Runs every Fuzz target in the radgo module for a fixed time each.
#
#   scripts/fuzz-all.sh [-t 3m] [-p K/N] [-o crashers-dir] [package pattern ...]
#
# Without patterns it covers ./... (radlib and radui); pass ./radlib/... or
# ./radui/... for one tree. Go fuzzes one target of one package at
# a time, so this lists the packages that have Fuzz functions, lists each
# one's targets with `go test -list`, and runs each for -fuzztime. With
# -p K/N it runs only every Nth target, from the Kth on (1 to N).
#
# Corpus: Go keeps seeds and crashers in <pkg>/testdata/fuzz/<Target>/ (in
# the repository). A crash writes its input there; the script copies every
# new file to the -o directory (default fuzz-crashers/) so CI can upload it,
# and exits 1. Commit the file under testdata/fuzz as a regression seed once
# the bug is fixed. Coverage-guided corpus growth lives only in GOCACHE and
# is not kept between CI runs.
#
# It also exits 1 if go cannot list a package or its targets, or if the
# patterns hold no fuzz target at all.
#
# Environment: FUZZTIME (same as -t), FUZZ_MINIMIZETIME (default 5x:
# more leaves large inputs, such as media files, hardly any time to fuzz).
# FUZZ_BUDGET: seconds after which no further target is started; the run then
# fails and says how many were left. For a runner with a time limit: one that
# is stopped from outside reports nothing and uploads no crashers.
set -u
fuzztime="${FUZZTIME:-3m}"
out=fuzz-crashers
part=1/1
while getopts "t:p:o:h" opt; do
	case "$opt" in
	t) fuzztime="$OPTARG" ;;
	p) part="$OPTARG" ;;
	o) out="$OPTARG" ;;
	*) sed -n '2,/^set/p' "$0" | sed '$d'; exit 2 ;;
	esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] && set -- ./...
if ! [[ $part =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] || ((BASH_REMATCH[1] > BASH_REMATCH[2])); then
	echo "fuzz-all.sh: -p $part: want K/N with K from 1 to N" >&2
	exit 2
fi
k=${BASH_REMATCH[1]} n=${BASH_REMATCH[2]}

root=$(git rev-parse --show-toplevel) || exit 2
cd "$root" || exit 2
mkdir -p "$out"
before=$(mktemp)
trap 'rm -f "$before"' EXIT
fail=0
ran=0
seen=0
left=0
budget=${FUZZ_BUDGET:-0}

# Packages with at least one Fuzz function in their test files.
if ! tested=$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' "$@"); then
	echo "fuzz-all.sh: go list failed for: $*" >&2
	exit 1
fi
pkgs=
for p in $tested; do
	if ! d=$(go list -f '{{.Dir}}' "$p"); then
		echo "fuzz-all.sh: go list failed for $p" >&2
		exit 1
	fi
	if grep -qE '^func Fuzz[A-Za-z0-9_]*\(' "$d"/*_test.go 2>/dev/null; then pkgs="$pkgs $p"; fi
done

for pkg in $pkgs; do
	# A package that cannot be listed fails the run; the others still fuzz.
	if ! list=$(go test -run '^$' -list '^Fuzz' "$pkg") || ! dir=$(go list -f '{{.Dir}}' "$pkg"); then
		printf '%s\n' "$list" >&2
		echo "fuzz-all.sh: cannot list the fuzz targets of $pkg" >&2
		fail=1
		continue
	fi
	targets=$(grep '^Fuzz' <<<"$list")
	for target in $targets; do
		((seen++ % n == k - 1)) || continue
		if ((budget > 0 && SECONDS >= budget)); then
			left=$((left + 1))
			continue
		fi
		echo "== fuzz $pkg $target for $fuzztime"
		find "$dir/testdata/fuzz" -type f 2>/dev/null | sort >"$before"
		ran=$((ran + 1))
		if ! go test -run '^$' -fuzz "^${target}\$" -fuzztime "$fuzztime" \
			-fuzzminimizetime "${FUZZ_MINIMIZETIME:-5x}" "$pkg"; then
			fail=1
			echo "FAIL fuzz $pkg $target"
			# New files under testdata/fuzz are the crashers.
			find "$dir/testdata/fuzz" -type f 2>/dev/null | sort | comm -13 "$before" - |
				while read -r f; do
					dest="$out/${pkg//\//_}_$(basename "$(dirname "$f")")_$(basename "$f")"
					cp "$f" "$dest"
					echo "crasher saved: $dest"
				done
		fi
	done
done
if ((seen == 0)); then
	echo "fuzz-all.sh: no fuzz target found in: $*" >&2
	fail=1
fi
if ((left > 0)); then
	echo "fuzz-all.sh: out of time after ${budget}s: $left target(s) of this part were not fuzzed; split into more parts" >&2
	fail=1
fi
echo "fuzzed $ran of $seen target(s) (part $part), failures: $fail"
exit "$fail"
