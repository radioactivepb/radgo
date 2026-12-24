#!/usr/bin/env bash
# fetch.sh DIR VERSION: download the Unicode data files the radlib-go table
# generators read. unicode.org is mirrored by the unicode-org/unicodetools
# repository, which is used here, pinned to the commit of the release tag so
# the files cannot change under a given VERSION. At a release tag the data
# still sits in the "dev" directories:
#   17.0.0  final-17.0-20250910  ecd26be2e82be37609090942c14e518e57e905d8
#   18.0.0  final-18.0-20260916  e1521a0131d620999682a1f101252ad4b6024c7c
set -euo pipefail
dir=${1:?usage: fetch.sh DIR VERSION}
ver=${2:?usage: fetch.sh DIR VERSION (17.0.0 or 18.0.0)}
case $ver in
  17.0.0) commit=ecd26be2e82be37609090942c14e518e57e905d8 ;;
  18.0.0) commit=e1521a0131d620999682a1f101252ad4b6024c7c ;;
  *) echo "fetch.sh: no pinned unicodetools commit for $ver; add one" >&2; exit 2 ;;
esac
base=https://raw.githubusercontent.com/unicode-org/unicodetools/$commit/unicodetools/data
mkdir -p "$dir"
files=(
  UnicodeData.txt LineBreak.txt EastAsianWidth.txt DerivedCoreProperties.txt
  PropList.txt CompositionExclusions.txt DerivedNormalizationProps.txt
  BidiMirroring.txt BidiBrackets.txt BidiTest.txt BidiCharacterTest.txt
  NormalizationTest.txt Scripts.txt
  extracted/DerivedBidiClass.txt extracted/DerivedCombiningClass.txt
  extracted/DerivedJoiningType.txt extracted/DerivedGeneralCategory.txt
  auxiliary/GraphemeBreakProperty.txt auxiliary/WordBreakProperty.txt
  auxiliary/SentenceBreakProperty.txt auxiliary/GraphemeBreakTest.txt
  auxiliary/WordBreakTest.txt auxiliary/SentenceBreakTest.txt
  auxiliary/LineBreakTest.txt emoji/emoji-data.txt
  CaseFolding.txt SpecialCasing.txt ScriptExtensions.txt PropertyValueAliases.txt
  PropertyAliases.txt extracted/DerivedBinaryProperties.txt
  emoji/emoji-variation-sequences.txt ArabicShaping.txt IndicSyllabicCategory.txt
  IndicPositionalCategory.txt VerticalOrientation.txt
)
for f in "${files[@]}"; do
  curl -fsSL -o "$dir/$(basename "$f")" "$base/ucd/dev/$f"
done
for f in IdnaMappingTable.txt IdnaTestV2.txt; do
  curl -fsSL -o "$dir/$f" "$base/idna/dev/$f"
done
for f in emoji-sequences.txt emoji-zwj-sequences.txt emoji-test.txt; do
  curl -fsSL -o "$dir/$f" "$base/emoji/dev/$f"
done
echo "Unicode $ver data in $dir"
