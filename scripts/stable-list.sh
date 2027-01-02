#!/usr/bin/env bash
# Writes docs/stable-in-1.0.md, the list of the Stable packages, from the
# status line in each public package's doc comment under radlib/ and radui/.
#
#	scripts/stable-list.sh          write the list
#	scripts/stable-list.sh --check  fail if the list is out of date
#
# A status line is read as radlib/internal/apicompat reads it (status.go):
# a line of the package doc that starts with "Stable:" or "Experimental:",
# in any non-test file whatever its build constraints. Commands, internal
# packages, testdata and nested modules are not public packages.
set -euo pipefail
export LC_ALL=C

check=
case "${1-}" in
"") ;;
--check) check=1 ;;
*)
	echo "usage: scripts/stable-list.sh [--check]" >&2
	exit 2
	;;
esac

cd "$(dirname "$0")/.."
out=docs/stable-in-1.0.md

# Every Go file that can document a public package.
files() {
	find radlib radui \
		\( -name testdata -o -name internal -o -name '.*' -o -name '_*' \
		-o -path radui/apps -o -path radui/examples \
		-o \( -type d -exec test -e '{}/go.mod' \; \) \) -prune \
		-o -type f -name '*.go' ! -name '*_test.go' -print |
		sort
}

# One line per package: "DIR<TAB>QUALIFIER" for a Stable one, where
# QUALIFIER is what stands between "Stable:" and "inside the compatibility
# promise" ("on macOS"), and nothing for an Experimental one.
statuses() {
	# awk takes the file names itself, so that it runs once over all of
	# them: a package split between two runs would be read wrongly.
	files | awk '
		BEGIN { while ((getline f < "-") > 0) ARGV[ARGC++] = f }
		function trim(s) { sub(/^[ \t]+/, "", s); sub(/[ \t]+$/, "", s); return s }
		# doc records the status lines of one package doc comment.
		function doc(dir, text,    n, i, j, l, para, line) {
			n = split(text, line, "\n")
			for (i = 1; i <= n; i++) {
				l = trim(line[i])
				if (l ~ /^Experimental:/) exper[dir] = 1
				if (l !~ /^Stable:/) continue
				stable[dir] = 1
				para = l
				for (j = i + 1; j <= n && trim(line[j]) != ""; j++) para = para " " trim(line[j])
				if (match(para, /inside the compatibility promise/))
					qual[dir] = trim(substr(para, 8, RSTART - 8))
			}
		}
		FNR == 1 { block = ""; incomment = 0; seen = 0 }
		seen { next }
		{ sub(/\r$/, "") }
		incomment {
			l = $0
			if (sub(/\*\/.*/, "", l)) incomment = 0
			block = block l "\n"
			next
		}
		/^[ \t]*\/\// { l = $0; sub(/^[ \t]*\/\//, "", l); block = block l "\n"; next }
		/^[ \t]*\/\*/ {
			l = $0
			sub(/^[ \t]*\/\*/, "", l)
			if (!sub(/\*\/.*/, "", l)) incomment = 1
			block = block l "\n"
			next
		}
		/^package[ \t]/ {
			seen = 1
			if ($2 == "main") next
			dir = FILENAME
			sub(/\/[^\/]*$/, "", dir)
			lib[dir] = 1
			doc(dir, block)
			next
		}
		{ block = "" }
		END {
			for (dir in lib) {
				if (stable[dir] && exper[dir])
					print dir ": package doc has both a Stable: and an Experimental: line" > "/dev/stderr"
				else if (!stable[dir] && !exper[dir])
					print dir ": package doc has no status line" > "/dev/stderr"
				else {
					if (stable[dir]) print dir "\t" qual[dir]
					continue
				}
				bad = 1
			}
			if (bad) exit 1
		}
	' | sort
}

# section TREE TITLE prints the packages of one tree from $list.
section() {
	printf '\n## %s\n\n' "$2"
	printf '%s\n' "$list" | awk -F'\t' -v tree="$1/" '
		index($1, tree) == 1 {
			name = substr($1, length(tree) + 1)
			printf "- [`%s`](../%s)%s\n", name, $1, ($2 == "" ? "" : " (" $2 " only)")
		}'
}

render() {
	cat <<'EOF'
# What is Stable in 1.0

<!-- Made by scripts/stable-list.sh from the "# Status" section of each package. Do not edit. -->

These packages are inside the compatibility promise: from 1.0.0 they change only in compatible ways until the next breaking release ([API.md](../API.md#compatibility-and-deprecation)). A name whose doc comment says Experimental is outside the promise, also in a listed package. A library package that is not listed is Experimental and may change in any minor release. A package's "Status" section says what it was checked against and where it has run.

Stable since 1.5, and not before: `image/jbig2`, `image/svg`, `net/mdns`, `sys/fileop`, `widget/terminal/keymap` and `widget/tray`.
EOF
	section radlib RadLib
	section radui RadUI
}

list=$(statuses)
text=$(render)

if [ -n "$check" ]; then
	if ! printf '%s\n' "$text" | diff -u "$out" - >&2; then
		echo "$out is out of date: run scripts/stable-list.sh" >&2
		exit 1
	fi
else
	printf '%s\n' "$text" >"$out"
fi
