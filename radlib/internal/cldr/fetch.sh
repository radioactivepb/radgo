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
curl -fsSL -o "$dir/defaultContent.json" "$base/cldr-core/defaultContent.json"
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
files="cldr-numbers-full:numbers cldr-numbers-full:currencies cldr-dates-full:ca-gregorian cldr-dates-full:timeZoneNames cldr-dates-full:dateFields cldr-misc-full:listPatterns cldr-units-full:units cldr-localenames-full:territories cldr-localenames-full:languages cldr-localenames-full:scripts cldr-localenames-full:localeDisplayNames cldr-localenames-full:variants"
for loc in $locales; do mkdir -p "$dir/main/$loc"; done
for loc in $locales; do
  for pf in $files; do
    echo "$base/${pf%%:*}/main/$loc/${pf##*:}.json $dir/main/$loc/${pf##*:}.json"
  done
done | xargs -P 16 -n 2 sh -c 'curl -fsSL --retry 3 -o "$1" "$0" || echo "missing $0" >&2'
# Emoji names and keywords (unicode/emoji): every locale with annotations.
# Not every full locale has them, so a missing file is not an error.
mkdir -p "$dir/annotations" "$dir/annotationsDerived"
for loc in $locales; do
  echo "$base/cldr-annotations-full/annotations/$loc/annotations.json $dir/annotations/$loc.json"
  echo "$base/cldr-annotations-derived-full/annotationsDerived/$loc/annotations.json $dir/annotationsDerived/$loc.json"
done | xargs -P 16 -n 2 sh -c 'curl -fsSL --retry 3 -o "$1" "$0" 2>/dev/null || rm -f "$1"'
# Not in cldr-json: the character labels (<characterLabels>), which
# unicode/emoji uses as emoji group names. CLDR's XML, one file per locale.
mkdir -p "$dir/mainxml"
for loc in $locales; do
  f=$(echo "$loc" | tr - _)
  [ "$loc" = und ] && f=root
  echo "https://raw.githubusercontent.com/unicode-org/cldr/release-48-2/common/main/$f.xml $dir/mainxml/$loc.xml"
done | xargs -P 16 -n 2 sh -c 'curl -fsSL --retry 3 -o "$1" "$0" 2>/dev/null || rm -f "$1"'
mkdir -p "$dir/bcp47"
for f in calendar collation currency measure number timezone transform transform-destination transform_hybrid transform_ime transform_keyboard transform_mt transform_private_use variant; do
  curl -fsSL -o "$dir/bcp47/$f.json" "$base/cldr-bcp47/bcp47/$f.json" || echo "missing bcp47/$f" >&2
done
# Not in cldr-json: metaZones primaryZones (CLDR XML) and ICU's zone
# regions (zoneinfo64.txt, built from tzdata zone.tab).
curl -fsSL -o "$dir/supplemental/metaZones.xml" https://raw.githubusercontent.com/unicode-org/cldr/release-48-2/common/supplemental/metaZones.xml
curl -fsSL -o "$dir/supplemental/zoneinfo64.txt" https://raw.githubusercontent.com/unicode-org/icu/release-78.1/icu4c/source/data/misc/zoneinfo64.txt
# The locales ICU ships (what Intl.DisplayNames and friends report as
# available): a locales/<name>.txt bundle exists in ICU's source and is not
# an alias of another locale. CLDR's default content locales (en-US, ...)
# have bundles too. (ICU's index also leaves out nb_SJ, whose bundle looks
# like any empty one; the intl/displaynames generator skips it.)
python3 -I - "$dir" > "$dir/icuCandidates.txt" <<'PY'
import json, os, sys
d = sys.argv[1]
c = set(os.listdir(d + "/main")) | set(json.load(open(d + "/defaultContent.json"))["defaultContent"])
print("\n".join(sorted(c)))
PY
xargs -P 16 -I{} sh -c 'l=$(echo {} | tr - _); b=$(curl -s --retry 3 -w "\n%{http_code}" https://raw.githubusercontent.com/unicode-org/icu/release-78.1/icu4c/source/data/locales/$l.txt); case "$b" in *"%%ALIAS"*) ;; *"
200") echo {};; esac' < "$dir/icuCandidates.txt" | sort > "$dir/icuLocales.txt"
# Which of those bundles hold listPattern and NumberElements themselves
# (not inherited): V8 makes a locale available to Intl.ListFormat and
# Intl.NumberFormat only then (ValidateResource in intl-objects.cc). Lines
# are "locale<TAB>keys", keys from "L" (listPattern) and "N"
# (NumberElements); intl/internal/cldrdata/gen.go reads them.
xargs -P 16 -I{} sh -c 'l=$(echo {} | tr - _); b=$(curl -fsS --retry 3 https://raw.githubusercontent.com/unicode-org/icu/release-78.1/icu4c/source/data/locales/$l.txt) || exit 1; k=; case "$b" in *"
    listPattern{"*) k=L;; esac; case "$b" in *"
    NumberElements{"*) k=${k}N;; esac; printf "%s\t%s\n" {} "$k"' < "$dir/icuLocales.txt" | sort > "$dir/icuKeys.txt"
