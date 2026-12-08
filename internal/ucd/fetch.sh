#!/usr/bin/env bash
# fetch.sh DIR [VERSION]: download the Unicode (default 18.0.0) data files the radlib-go table
# generators read. unicode.org is mirrored by the unicode-org/unicodetools
# repository, which is used here.
set -euo pipefail
dir=${1:?usage: fetch.sh DIR [VERSION]}
ver=${2:-18.0.0}
base=https://raw.githubusercontent.com/unicode-org/unicodetools/main/unicodetools/data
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
  IndicPositionalCategory.txt
)
for f in "${files[@]}"; do
  curl -fsSL -o "$dir/$(basename "$f")" "$base/ucd/$ver/$f"
done
for f in IdnaMappingTable.txt IdnaTestV2.txt; do
  curl -fsSL -o "$dir/$f" "$base/idna/$ver/$f"
done
for f in emoji-sequences.txt emoji-zwj-sequences.txt; do
  curl -fsSL -o "$dir/$f" "$base/emoji/${ver%.0}/$f"
done
echo "Unicode $ver data in $dir"
