#!/bin/sh
# fetch.sh DIR downloads the CLDR 48.2 root collation table and conformance
# tests, and ICU 78.3's collation tailorings (converted from CLDR 48), which
# gen.go and the tests read.
set -e
dir=${1:-/tmp/uca}
mkdir -p "$dir/icucoll"
cldr=https://raw.githubusercontent.com/unicode-org/cldr/release-48-2/common/uca
for f in FractionalUCA.txt CollationTest_CLDR_NON_IGNORABLE.txt CollationTest_CLDR_SHIFTED.txt; do
	curl -sf --retry 3 -o "$dir/$f" "$cldr/$f"
done
icu=https://raw.githubusercontent.com/unicode-org/icu/release-78.3/icu4c/source/data/coll
# The coll directory has no index we can fetch, so try every CLDR locale
# name (plus ICU's aliases) and keep the files that exist.
names=$(curl -sf --retry 3 https://raw.githubusercontent.com/unicode-org/cldr-json/48.2.0/cldr-json/cldr-core/availableLocales.json |
	tr -d ' ",[]' | grep -v ':' | grep -v '^$' | tr '-' '_')
# Alias targets that are empty "generated alias target" bundles, and
# en_US, also exist and matter for the valid locale V8 reports.
targets=$(curl -sf --retry 3 "$icu/LOCALE_DEPS.json" | sed -n '/"aliases"/,/}/p' | grep ':' | sed 's/.*: *"\([^"]*\)".*/\1/')
for n in root en_US nb_NO $targets $names ars in in_ID iw iw_IL mo no no_NO pa_IN sh sh_BA sh_CS sh_YU sr_BA sr_ME sr_RS \
	yue yue_CN yue_Hans yue_Hans_CN yue_Hant zh_CN zh_HK zh_MO zh_SG zh_TW nb nn \
	zh_Hans zh_Hant zh_Hans_CN zh_Hans_SG zh_Hant_TW zh_Hant_HK zh_Hant_MO pa_Guru sr_Cyrl_BA sr_Cyrl_ME sr_Latn_BA; do
	echo "$n"
done | sort -u | xargs -P 8 -I{} sh -c 'code=$(curl -s --retry 3 -o "$0/icucoll/{}.txt" -w "%{http_code}" "$1/{}.txt"); [ "$code" = 200 ] || rm -f "$0/icucoll/{}.txt"' "$dir" "$icu"
ls "$dir/icucoll" | wc -l
