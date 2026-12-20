#!/usr/bin/env bash
# Runs the fixed benchmark set and compares it with a previous run.
#
#   scripts/bench.sh run <out.txt>             run scripts/bench-set.txt
#   scripts/bench.sh compare <old.txt> <new.txt>
#
# bench-set.txt has one line per package: "<package> <benchmark regexp>".
# Environment: BENCH_COUNT (default 8, benchstat needs 6 or more),
# BENCH_TIME (default 200ms), BENCH_THRESHOLD (percent, default 25).
#
# compare prints benchstat's table and exits 1 when a benchmark got slower
# by more than the threshold. benchstat prints a delta only when the change
# is statistically significant (p < 0.05), so noise below that is "~" and
# never fails the run. The threshold is deliberately loose because shared
# CI runners are noisy.
set -eu
BENCHSTAT=golang.org/x/perf/cmd/benchstat@v0.0.0-20261209194708-331cfee220ce
root=$(git rev-parse --show-toplevel)
cd "$root"

case "${1:-}" in
run)
	out=${2:?usage: bench.sh run <out.txt>}
	: >"$out"
	while read -r pkg re; do
		case "$pkg" in "" | \#*) continue ;; esac
		echo "== bench $pkg $re" >&2
		go test -run '^$' -bench "$re" -benchmem -count "${BENCH_COUNT:-8}" \
			-benchtime "${BENCH_TIME:-200ms}" "$pkg" | tee -a "$out" | grep -E '^(Benchmark|ok|FAIL)' >&2
	done <"$root/scripts/bench-set.txt"
	;;
compare)
	old=${2:?usage: bench.sh compare <old.txt> <new.txt>}
	new=${3:?}
	go run "$BENCHSTAT" "$old" "$new"
	# CSV: name,old,CI,new,CI,delta,p. Time/op rows only (first table).
	regress=$(go run "$BENCHSTAT" -format csv "$old" "$new" 2>/dev/null |
		awk -F, -v th="${BENCH_THRESHOLD:-25}" '
			/^,.*sec\/op/ { inTime = 1; next }
			/^,/ { inTime = 0; next }
			inTime && $1 != "geomean" && $6 ~ /^\+[0-9.]+%$/ {
				v = substr($6, 2) + 0
				if (v > th) print $1 " " $6
			}')
	if [ -n "$regress" ]; then
		echo "REGRESSION over ${BENCH_THRESHOLD:-25}% (time/op):"
		echo "$regress"
		exit 1
	fi
	echo "no time/op regression over ${BENCH_THRESHOLD:-25}%"
	;;
*)
	sed -n '2,/^set/p' "$0" | sed '$d'
	exit 2
	;;
esac
