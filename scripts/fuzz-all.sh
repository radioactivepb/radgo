#!/usr/bin/env bash
# Runs every Fuzz target in the radgo module for a fixed time each.
#
#   scripts/fuzz-all.sh [-t 3m] [-o crashers-dir] [package pattern ...]
#
# Without patterns it covers ./... (radlib and radui); pass ./radlib/... or
# ./radui/... for one tree. Go fuzzes one target of one package at
# a time, so this lists the packages that have Fuzz functions, lists each
# one's targets with `go test -list`, and runs each for -fuzztime.
#
# Corpus: Go keeps seeds and crashers in <pkg>/testdata/fuzz/<Target>/ (in
# the repository). A crash writes its input there; the script copies every
# new file to the -o directory (default fuzz-crashers/) so CI can upload it,
# and exits 1. Commit the file under testdata/fuzz as a regression seed once
# the bug is fixed. Coverage-guided corpus growth lives only in GOCACHE and
# is not kept between CI runs.
#
# Environment: FUZZTIME (same as -t), FUZZ_MINIMIZETIME (default 5x:
# more leaves large inputs, such as media files, hardly any time to fuzz).
set -u
fuzztime="${FUZZTIME:-3m}"
out=fuzz-crashers
while getopts "t:o:h" opt; do
	case "$opt" in
	t) fuzztime="$OPTARG" ;;
	o) out="$OPTARG" ;;
	*) sed -n '2,/^set/p' "$0" | sed '$d'; exit 2 ;;
	esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] && set -- ./...

root=$(git rev-parse --show-toplevel) || exit 2
cd "$root" || exit 2
mkdir -p "$out"
before=$(mktemp)
trap 'rm -f "$before"' EXIT
fail=0
ran=0

# Packages with at least one Fuzz function in their test files.
pkgs=$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' "$@" 2>/dev/null |
	while read -r p; do
		d=$(go list -f '{{.Dir}}' "$p")
		if grep -qE '^func Fuzz[A-Za-z0-9_]*\(' "$d"/*_test.go 2>/dev/null; then echo "$p"; fi
	done)

for pkg in $pkgs; do
	targets=$(go test -run '^$' -list '^Fuzz' "$pkg" 2>/dev/null | grep '^Fuzz')
	dir=$(go list -f '{{.Dir}}' "$pkg")
	for target in $targets; do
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
echo "fuzzed $ran target(s), failures: $fail"
exit "$fail"
