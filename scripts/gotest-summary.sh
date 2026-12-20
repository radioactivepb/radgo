#!/usr/bin/env bash
# Summarise a `go test -json` stream for CI: counts, then each failed test
# with the tail of its output. Prints Markdown, for $GITHUB_STEP_SUMMARY.
# Usage: scripts/gotest-summary.sh test.json "label"
# Exit status is 0; the test step's own status says pass or fail.
set -euo pipefail
in=${1:?usage: gotest-summary.sh test.json [label]}
label=${2:-go test}
# jq on the Windows runners writes CRLF; strip it so names match.
jq() { command jq "$@" | tr -d '\r'; }
if [ ! -s "$in" ]; then
	printf '### %s\n\nNo test output (the build or the test binary failed before any test ran; see the log).\n' "$label"
	exit 0
fi
# Non-JSON lines (build errors) are kept aside, not fed to jq.
json=$(grep '^{' "$in" || true)
build_errs=$(grep -v '^{' "$in" | head -n 40 || true)
count() { jq -r --arg a "$1" 'select(.Action==$a and .Test!=null) | 1' <<<"$json" | wc -l | tr -d ' '; }
pass=$(count pass)
fail=$(count fail)
skip=$(count skip)
pkgfail=$(jq -r 'select(.Action=="fail" and .Test==null) | .Package' <<<"$json" | sort -u)
printf '### %s\n\n%s passed, %s failed, %s skipped\n\n' "$label" "$pass" "$fail" "$skip"
if [ -n "$build_errs" ]; then
	printf '<details><summary>Output outside the test stream (build errors)</summary>\n\n```\n%s\n```\n</details>\n\n' "$build_errs"
fi
if [ -n "$pkgfail" ]; then
	printf 'Failed packages:\n\n'
	while read -r p; do printf -- '- `%s`\n' "$p"; done <<<"$pkgfail"
	printf '\n'
fi
# Each failed test (leaf or parent, first 50): last 30 lines of its output.
jq -r 'select(.Action=="fail" and .Test!=null) | "\(.Package)\t\(.Test)"' <<<"$json" | sort -u | head -n 50 |
	while IFS=$'\t' read -r pkg test; do
		out=$(jq -r --arg p "$pkg" --arg t "$test" \
			'select(.Package==$p and .Test==$t and .Action=="output") | .Output' <<<"$json" | tail -n 30)
		printf '<details><summary><code>%s</code> %s</summary>\n\n```\n%s\n```\n</details>\n\n' "$test" "$pkg" "$out"
	done
# A package that failed with no failed test hit the -timeout (the running
# test gets no "fail" event) or crashed, or the race detector fired
# outside a test: name the tests still running, and show the panic line
# and the end of the package's own output.
while read -r pkg; do
	[ -n "$pkg" ] || continue
	if jq -e --arg p "$pkg" 'select(.Package==$p and .Action=="fail" and .Test!=null)' <<<"$json" >/dev/null; then
		continue
	fi
	running=$(jq -r --arg p "$pkg" 'select(.Package==$p and .Test!=null and (.Action=="run" or .Action=="pass" or .Action=="fail" or .Action=="skip")) | "\(.Action)\t\(.Test)"' <<<"$json" |
		awk -F'\t' '$1=="run"{r[$2]=1; next} {delete r[$2]} END{for (t in r) print t}' | sort | head -n 20)
	out=$( { jq -r --arg p "$pkg" 'select(.Package==$p and .Action=="output" and (.Output | test("^panic: |race detected|^WARNING: DATA RACE"))) | .Output' <<<"$json" | head -n 10
		jq -r --arg p "$pkg" 'select(.Package==$p and .Action=="output" and .Test==null) | .Output' <<<"$json" | tail -n 30; } )
	printf '<details><summary><code>%s</code> failed with no failed test (timeout, crash or race outside a test)</summary>\n\nStill running: %s\n\n```\n%s\n```\n</details>\n\n' \
		"$pkg" "$(echo $running)" "$out"
done <<<"$pkgfail"
