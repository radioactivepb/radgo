#!/usr/bin/env bash
# Runs the benchmark set and compares two trees. docs/benchmarks.md explains
# the workloads and the rules.
#
#   scripts/bench.sh ab <base-commit> [outdir]  base against this checkout,
#                                               runs interleaved, then compare
#   scripts/bench.sh run <out.txt>              this checkout only
#   scripts/bench.sh compare <base.txt> <head.txt>
#
# bench-set.txt has one line per package: "<package> <benchmark regexp>".
# Environment: BENCH_COUNT (default 8, the fewest that can judge time),
# BENCH_TIME (default 100ms), BENCH_SET (default scripts/bench-set.txt),
# BENCH_ALL=1 (also run packages whose test binary did not change),
# BENCH_ALLOW (regexp of benchmarks whose regression is expected),
# BENCH_FLAGS (more flags for internal/benchcmp).
#
# ab exits 1 on a regression. It writes nothing into the checkout.
set -euo pipefail
root=$(git rev-parse --show-toplevel)
cd "$root"
set_file=${BENCH_SET:-$root/scripts/bench-set.txt}
count=${BENCH_COUNT:-8}
time=${BENCH_TIME:-100ms}
export CGO_ENABLED=0

compare() {
	# BENCH_FLAGS is split into words on purpose.
	# shellcheck disable=SC2086
	go run ./internal/benchcmp -allow "${BENCH_ALLOW:-}" ${BENCH_FLAGS:-} "$1" "$2"
}

case "${1:-}" in
run)
	out=${2:?usage: bench.sh run <out.txt>}
	: >"$out"
	while read -r pkg re; do
		case "$pkg" in "" | \#*) continue ;; esac
		echo "== bench $pkg $re" >&2
		go test -run '^$' -bench "$re" -benchmem -count "$count" -benchtime "$time" "$pkg" |
			tee -a "$out" | grep -E '^(Benchmark|ok|FAIL)' >&2
	done <"$set_file"
	;;
compare)
	compare "${2:?usage: bench.sh compare <base.txt> <head.txt>}" "${3:?}"
	;;
ab)
	ref=$(git rev-parse --verify "${2:?usage: bench.sh ab <base-commit> [outdir]}^{commit}")
	tmp=$(mktemp -d)
	trap 'rm -rf -- "${tmp:?}"' EXIT
	out=$(mkdir -p "${3:-$tmp/out}" && cd "${3:-$tmp/out}" && pwd)
	: >"$out/base.txt"
	: >"$out/head.txt"
	mkdir "$tmp/base" "$tmp/bin"
	git archive "$ref" | tar -x -C "$tmp/base"
	echo "base $ref, head $(git rev-parse HEAD) (as checked out)"

	# Build both test binaries of every package first. -trimpath makes equal
	# sources give equal bytes, so a package the change cannot reach is
	# skipped: no time spent, and no noise to fail on.
	pkgs=() res=() n=0
	while read -r pkg re; do
		case "$pkg" in "" | \#*) continue ;; esac
		[ -d "$pkg" ] || { echo "not in head: $pkg"; continue; }
		go test -c -trimpath -buildvcs=false -o "$tmp/bin/head-$n" "$pkg"
		if [ -d "$tmp/base/$pkg" ]; then
			(cd "$tmp/base" && go test -c -trimpath -buildvcs=false -o "$tmp/bin/base-$n" "$pkg")
			if [ "${BENCH_ALL:-}" != 1 ] && cmp -s "$tmp/bin/base-$n" "$tmp/bin/head-$n"; then
				echo "unchanged, not run: $pkg"
				continue
			fi
		else
			echo "new package: $pkg"
		fi
		pkgs[n]=$pkg res[n]=$re
		n=$((n + 1))
	done <"$set_file"
	if [ "$n" = 0 ]; then echo "no benchmarked package changed"; exit 0; fi

	# one SIDE INDEX PATTERN: one run of one benchmark from its package's
	# directory, where its testdata is. A side that does not have the
	# package or the benchmark prints nothing.
	one() {
		local dir=$root
		if [ "$1" = base ]; then dir=$tmp/base; fi
		if [ ! -d "$dir/${pkgs[$2]}" ] || [ ! -x "$tmp/bin/$1-$2" ]; then return 0; fi
		if ! (cd "$dir/${pkgs[$2]}" && "$tmp/bin/$1-$2" -test.run '^$' -test.bench "$3" \
			-test.benchmem -test.benchtime "$time" -test.timeout 20m) >>"$out/$1.txt"; then
			echo "benchmark failed: $1 ${pkgs[$2]} $3" >&2
			tail -n 30 "$out/$1.txt" >&2
			exit 1
		fi
	}

	for ((run = 1; run <= count; run++)); do
		echo "== run $run of $count"
		for ((i = 0; i < n; i++)); do
			# Each top-level benchmark by itself, so that the two sides of a
			# pair run seconds apart. The side that goes first takes turns.
			names=$(cd "$root/${pkgs[i]}" && "$tmp/bin/head-$i" -test.list "${res[i]}" | grep '^Benchmark' || true)
			# A set line that names nothing would pass without measuring.
			[ -n "$names" ] || { echo "no benchmark ${res[i]} in ${pkgs[i]}" >&2; exit 1; }
			for name in $names; do
				if ((run % 2)); then sides="base head"; else sides="head base"; fi
				for side in $sides; do one "$side" "$i" "^$name\$"; done
			done
		done
	done
	compare "$out/base.txt" "$out/head.txt"
	;;
*)
	sed -n '2,/^set/p' "$0" | sed '$d'
	exit 2
	;;
esac
