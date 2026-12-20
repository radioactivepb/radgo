#!/bin/sh
# Regenerates data/*.tex.gz from the hyph-utf8 project (TeX Live's
# hyphenation patterns). Languages whose licence is GPL or LGPL, or
# unclear, are left out (see SOURCES.md). Usage: ./gen.sh [commit]
set -eu
COMMIT=${1:-5684c0f51c0b81133db2efbe60a408b4155a3ff5}
HERE=$(cd "$(dirname "$0")" && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
git clone -q --filter=blob:none --sparse https://github.com/hyphenation/tex-hyphen.git "$TMP/th"
git -C "$TMP/th" sparse-checkout set hyph-utf8/tex/generic/hyph-utf8/patterns/tex
git -C "$TMP/th" checkout -q "$COMMIT"
SRC="$TMP/th/hyph-utf8/tex/generic/hyph-utf8/patterns/tex"
EXCLUDE=" cs ga id mk sr-cyrl hy lv ro mn-cyrl-x-lmc grc-x-ibycus no "
rm -f "$HERE"/data/*.tex.gz
for f in "$SRC"/hyph-*.tex; do
	lang=$(basename "$f" .tex | sed 's/^hyph-//')
	case "$EXCLUDE" in *" $lang "*) continue ;; esac
	if grep -q '^\\input hyph-no.tex' "$f"; then
		# Norwegian Bokmål and Nynorsk share hyph-no.tex: inline it.
		{ cat "$f"; cat "$SRC/hyph-no.tex"; } | gzip -9n >"$HERE/data/$lang.tex.gz"
	else
		gzip -9n <"$f" >"$HERE/data/$lang.tex.gz"
	fi
done
echo "$COMMIT" >"$HERE/data/COMMIT"
