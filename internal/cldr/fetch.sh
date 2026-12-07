#!/usr/bin/env bash
# fetch.sh DIR: download the CLDR 48.2 JSON files the intl/ generators read,
# from the unicode-org/cldr-json mirror (cldr.unicode.org is not reachable
# from every build machine). Locales: every "full" locale (roughly the set
# ICU ships), plus und (root).
set -euo pipefail
dir=${1:?usage: fetch.sh DIR}
ver=48.2.0
base=https://raw.githubusercontent.com/unicode-org/cldr-json/$ver/cldr-json
mkdir -p "$dir/supplemental" "$dir/main"
supp=(likelySubtags plurals ordinals numberingSystems currencyData parentLocales
  aliases metaZones timeData calendarPreferenceData weekData pluralRanges
  languageMatching dayPeriods)
for f in "${supp[@]}"; do
  curl -fsSL -o "$dir/supplemental/$f.json" "$base/cldr-core/supplemental/$f.json"
done
curl -fsSL -o "$dir/coverageLevels.json" "$base/cldr-core/coverageLevels.json"
curl -fsSL -o "$dir/availableLocales.json" "$base/cldr-core/availableLocales.json"
locales=$(python3 -I - "$dir" <<'PY'
import json, sys
d = sys.argv[1]
cov = json.load(open(d + "/coverageLevels.json"))["coverageLevels"]
full = json.load(open(d + "/availableLocales.json"))["availableLocales"]["full"]
out = full
print("\n".join(["und"] + out))
PY
)
files="cldr-numbers-full:numbers cldr-numbers-full:currencies cldr-dates-full:ca-gregorian cldr-dates-full:timeZoneNames cldr-dates-full:dateFields cldr-misc-full:listPatterns cldr-units-full:units cldr-localenames-full:territories"
for loc in $locales; do mkdir -p "$dir/main/$loc"; done
for loc in $locales; do
  for pf in $files; do
    echo "$base/${pf%%:*}/main/$loc/${pf##*:}.json $dir/main/$loc/${pf##*:}.json"
  done
done | xargs -P 16 -n 2 sh -c 'curl -fsSL --retry 3 -o "$1" "$0" || echo "missing $0" >&2'
mkdir -p "$dir/bcp47"
for f in calendar collation currency measure number timezone transform transform-destination transform_hybrid transform_ime transform_keyboard transform_mt transform_private_use variant; do
  curl -fsSL -o "$dir/bcp47/$f.json" "$base/cldr-bcp47/bcp47/$f.json" || echo "missing bcp47/$f" >&2
done
# Not in cldr-json: metaZones primaryZones (CLDR XML) and ICU's zone
# regions (zoneinfo64.txt, built from tzdata zone.tab).
curl -fsSL -o "$dir/supplemental/metaZones.xml" https://raw.githubusercontent.com/unicode-org/cldr/release-48-2/common/supplemental/metaZones.xml
curl -fsSL -o "$dir/supplemental/zoneinfo64.txt" https://raw.githubusercontent.com/unicode-org/icu/release-78.1/icu4c/source/data/misc/zoneinfo64.txt
