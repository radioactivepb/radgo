#!/usr/bin/env bash
# Splits the packages of a CI job between runners (.github/workflows/
# ci-desktop.yml): reads import paths from `go list` on stdin and prints
# the ones of shard N of COUNT as ./paths, the slowest first.
#
# Usage: go list ./... | scripts/ci-shard.sh N COUNT [FIRST]
#   FIRST  percent of the whole time that shard 1 already spends on the
#          steps only it runs (end-to-end tests); default 0
#
# Every package goes to exactly one shard, and each shard computes the same
# split from the same list: the slowest package first, each to the shard
# that has the least so far, with the times of scripts/ci-weights.txt
# (CI_WEIGHTS names another file). A package that is not listed there, as a
# new one is not, is split like any other.
set -euo pipefail
export LC_ALL=C
n=${1:?usage: ci-shard.sh N COUNT [FIRST]} count=${2:?usage: ci-shard.sh N COUNT [FIRST]} first=${3:-0}
weights=${CI_WEIGHTS:-$(dirname "$0")/ci-weights.txt}
[[ $n =~ ^[1-9][0-9]*$ && $count =~ ^[1-9][0-9]*$ && $first =~ ^[0-9]+$ ]] && ((n <= count && first < 100)) ||
	{ echo "ci-shard.sh: bad shard $n of $count (first $first)" >&2; exit 2; }
module=$(awk '$1 == "module" {print $2; exit}' "$(dirname "$0")/../go.mod" | tr -d '\r')

# "seconds ./path" for every package on stdin, slowest first.
list=$(tr -d '\r' | awk -v module="$module/" '
	FILENAME != "-" { if ($1 !~ /^#/ && NF == 2) w[$2] = $1; next }
	NF { p = $1; if (index(p, module) == 1) p = substr(p, length(module) + 1)
	     print ((p in w) ? w[p] : 3), "./" p }
' <(tr -d '\r' <"$weights") - | sort -k1,1nr -k2,2)
[ -n "$list" ] || { echo "ci-shard.sh: no packages on stdin" >&2; exit 2; }

awk -v n="$n" -v count="$count" -v first="$first" '
	{ t[NR] = $1; p[NR] = $2; total += $1 }
	END {
		load[1] = total * first / 100
		for (i = 1; i <= NR; i++) {
			s = 1
			for (j = 2; j <= count; j++) if (load[j] + 0 < load[s] + 0) s = j
			load[s] += t[i]
			if (s == n) print p[i]
		}
		printf "ci-shard.sh: shard %d of %d, about %d of %d weight seconds\n", n, count, load[n], total > "/dev/stderr"
	}
' <<<"$list"
