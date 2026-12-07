#!/usr/bin/env bash
# fetch.sh DIR: download the CLDR 48 JSON files the intl/ generators read,
# from the unicode-org/cldr-json mirror (cldr.unicode.org is not reachable
# from every build machine). Locales: every "full" locale whose language
# has modern coverage, plus und (root).
set -euo pipefail
dir=${1:?usage: fetch.sh DIR}
ver=48.0.0
base=https://raw.githubusercontent.com/unicode-org/cldr-json/$ver/cldr-json
mkdir -p "$dir/supplemental" "$dir/main"
supp=(likelySubtags plurals ordinals numberingSystems currencyData parentLocales
  aliases metaZones timeData calendarPreferenceData weekData pluralRanges
  languageMatching)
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
out = [l for l in full if cov.get(l) == "modern" or cov.get(l.split("-")[0]) == "modern"]
print("\n".join(["und"] + out))
PY
)
files="cldr-numbers-full:numbers cldr-numbers-full:currencies cldr-dates-full:ca-gregorian cldr-dates-full:timeZoneNames cldr-dates-full:dateFields cldr-misc-full:listPatterns cldr-units-full:units"
for loc in $locales; do mkdir -p "$dir/main/$loc"; done
for loc in $locales; do
  for pf in $files; do
    echo "$base/${pf%%:*}/main/$loc/${pf##*:}.json $dir/main/$loc/${pf##*:}.json"
  done
done | xargs -P 16 -n 2 sh -c 'curl -fsSL -o "$1" "$0" || echo "missing $0" >&2'
