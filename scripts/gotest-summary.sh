#!/usr/bin/env bash
# Summarise a `go test -json` stream for CI: counts, then each failed test
# with the start and the end of its output. Prints Markdown, for $GITHUB_STEP_SUMMARY.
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
# Where the time goes. The package lines have the form of
# scripts/ci-weights.txt, which is refreshed from them.
slow_pkgs=$(jq -r 'select((.Action=="pass" or .Action=="fail") and .Test==null and (.Elapsed // 0) >= 15) |
	"\(.Elapsed | round) \(.Package | sub("^git\\.radon\\.win/radon/radgo/"; ""))"' <<<"$json" | sort -k1,1nr -k2)
slow_tests=$(jq -r 'select((.Action=="pass" or .Action=="fail") and .Test!=null and (.Test | contains("/") | not) and (.Elapsed // 0) >= 5) |
	"\(.Elapsed | round)s \(.Package | sub("^git\\.radon\\.win/radon/radgo/"; "")) \(.Test)"' <<<"$json" | sort -k1,1nr -k2 | awk 'NR <= 10')
if [ -n "$slow_tests" ]; then
	printf '<details><summary>Ten slowest tests</summary>\n\n```\n%s\n```\n</details>\n\n' "$slow_tests"
fi
if [ -n "$slow_pkgs" ]; then
	printf '<details><summary>Packages of 15 s and more</summary>\n\n```\n%s\n```\n</details>\n\n' "$slow_pkgs"
fi
if [ -n "$pkgfail" ]; then
	printf 'Failed packages:\n\n'
	while read -r p; do printf -- '- `%s`\n' "$p"; done <<<"$pkgfail"
	printf '\n'
fi
# Each failed test (leaf or parent, first 50): first 15 and last 30 lines of its output.
jq -r 'select(.Action=="fail" and .Test!=null) | "\(.Package)\t\(.Test)"' <<<"$json" | sort -u | head -n 50 |
	while IFS=$'\t' read -r pkg test; do
		out=$(jq -j --arg p "$pkg" --arg t "$test" \
			'select(.Package==$p and .Test==$t and .Action=="output") | .Output' <<<"$json" |
			awk '{ l[NR] = $0 } END { for (i = 1; i <= NR; i++) if (i <= 15 || i > NR-30) print l[i]; else if (i == 16) print "... (" NR-45 " lines left out)" }')
		printf '<details><summary><code>%s</code> %s</summary>\n\n```\n%s\n```\n</details>\n\n' "$test" "$pkg" "$out"
	done
# A package that failed with no failed test either did not build, or hit
# the -timeout (the running test gets no "fail" event), crashed, or the
# race detector fired outside a test.
#
# A build failure (Go 1.24 and later) is a "fail" event with FailedBuild
# naming the package that did not build, whose compiler messages come as
# "build-output" events: show those.
#
# Otherwise name the tests still running and show the panic or fatal
# error lines, then each running test's own output from its first crash
# line (test2json puts a crash's trace, "unexpected fault address",
# "fatal error: fault" or "Exception 0xc0000005", under the test that
# was running), and the end of the package's own output. The pattern
# reaches awk through the environment: -v would process its backslashes.
crash_re='^(panic: |fatal error: |unexpected fault address|Exception 0x|\[signal |SIGSEGV|SIGBUS)'
while read -r pkg; do
	[ -n "$pkg" ] || continue
	if jq -e --arg p "$pkg" 'select(.Package==$p and .Action=="fail" and .Test!=null)' <<<"$json" >/dev/null; then
		continue
	fi
	failed_build=$(jq -r --arg p "$pkg" 'select(.Package==$p and .Action=="fail" and .Test==null and .FailedBuild!=null) | .FailedBuild' <<<"$json" | head -n 1 || true)
	if [ -n "$failed_build" ]; then
		out=$(jq -j --arg b "$failed_build" 'select(.Action=="build-output" and .ImportPath==$b) | .Output' <<<"$json" | head -n 40 || true)
		if [ -z "$out" ]; then
			out=$(jq -j 'select(.Action=="build-output") | .Output' <<<"$json" | head -n 40 || true)
		fi
		printf '<details><summary><code>%s</code> did not build (%s)</summary>\n\n```\n%s\n```\n</details>\n\n' \
			"$pkg" "$failed_build" "$out"
		continue
	fi
	running=$(jq -r --arg p "$pkg" 'select(.Package==$p and .Test!=null and (.Action=="run" or .Action=="pass" or .Action=="fail" or .Action=="skip")) | "\(.Action)\t\(.Test)"' <<<"$json" |
		awk -F'\t' '$1=="run"{r[$2]=1; next} {delete r[$2]} END{for (t in r) print t}' | sort | head -n 20)
	out=$( { jq -j --arg p "$pkg" --arg re "$crash_re" 'select(.Package==$p and .Action=="output" and (.Output | test($re + "|race detected|^WARNING: DATA RACE"))) | .Output' <<<"$json" | head -n 10
		for t in $(head -n 3 <<<"$running"); do
			tout=$(jq -j --arg p "$pkg" --arg t "$t" 'select(.Package==$p and .Test==$t and .Action=="output") | .Output' <<<"$json")
			crash=$(re=$crash_re awk '!s && $0 ~ ENVIRON["re"] {s=1} s' <<<"$tout")
			if [ -z "$crash" ]; then
				printf -- '--- %s (still running), the end of its output:\n' "$t"
				tail -n 30 <<<"$tout"
				continue
			fi
			# The crash or timeout message, then the goroutines in the
			# test's own function (a hang shows where it waits).
			printf -- '--- %s (still running), its output from the crash:\n' "$t"
			head -n 12 <<<"$crash"
			printf -- '--- goroutines in %s:\n' "$t"
			awk -v RS= -v ORS='\n\n' -v fn="${t%%/*}" '$0 ~ ("\\." fn "[.(]")' <<<"$crash" | head -n 40
		done
		echo "--- the package's own output (last 30 lines):"
		jq -j --arg p "$pkg" 'select(.Package==$p and .Action=="output" and .Test==null) | .Output' <<<"$json" | tail -n 30; } )
	printf '<details><summary><code>%s</code> failed with no failed test (timeout, crash or race outside a test)</summary>\n\nStill running: %s\n\n```\n%s\n```\n</details>\n\n' \
		"$pkg" "$(echo $running)" "$out"
done <<<"$pkgfail"
