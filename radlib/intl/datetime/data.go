package datetime

import (
	_ "embed"
	"sort"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/intl/internal/cldrdata"
	"git.radon.win/radon/radgo/radlib/intl/locale"
)

//go:generate go run gen.go -cldr /tmp/cldr

//go:embed data/gregorian.txt.gz
var gregorianGz []byte

//go:embed data/zones.txt.gz
var zonesGz []byte

//go:embed data/supplemental.txt.gz
var supplementalGz []byte

var (
	calData  = cldrdata.NewService(&gregorianGz, cldrdata.AnyService)
	zoneData = cldrdata.NewService(&zonesGz, cldrdata.AnyService)
	suppData = cldrdata.New(&supplementalGz)
)

func supp(key string) (string, bool) { return suppData.Get("und", key) }

// The order of ICU's DateTimePatterns resource: time full..short, then
// date full..short.
var styleNames = [4]string{"full", "long", "medium", "short"}

var canonicalItems = []string{"G", "y", "Q", "M", "w", "W", "E", "D", "F", "d", "a", "H", "m", "s", "S", "v"}

// appendKey and fieldName are ICU's CLDR_FIELD_APPEND and CLDR_FIELD_NAME.
var appendKey = [fieldCount]string{"Era", "Year", "Quarter", "Month", "Week", "*", "Day-Of-Week", "*", "*", "Day", "*", "Hour", "Minute", "Second", "*", "Timezone"}
var fieldName = [fieldCount]string{"era", "year", "quarter", "month", "week", "weekOfMonth", "weekday", "dayOfYear", "weekdayOfMonth", "day", "dayperiod", "hour", "minute", "second", "*", "zone"}

type genKey struct {
	loc   string
	hour  byte
	dec   string
	noStd bool
}

var (
	genMu    sync.Mutex
	genCache = map[genKey]*generator{}
)

// newGenerator builds ICU's DateTimePatternGenerator for a data locale,
// in initData's order: canonical items, the locale's standard patterns,
// append items and field names, availableFormats, date-time glue.
// noStd leaves out the standard patterns (ICU's createInstanceNoStdPat).
func newGenerator(loc string, hourChar byte, decimal string, noStd bool) *generator {
	k := genKey{loc, hourChar, decimal, noStd}
	genMu.Lock()
	defer genMu.Unlock()
	if g := genCache[k]; g != nil {
		return g
	}
	g := &generator{hourChar: hourChar, decimal: decimal}
	for _, it := range canonicalItems {
		g.add(it, "", false)
	}
	for _, kind := range []string{"tf.", "df."} {
		if noStd {
			break
		}
		for _, st := range styleNames {
			if p, ok := calData.Get(loc, kind+st); ok {
				g.add(p, "", false)
			}
		}
	}
	for i := 0; i < fieldCount; i++ {
		if v, ok := calData.Get(loc, "ai."+appendKey[i]); ok && appendKey[i] != "*" {
			g.appendItems[i] = v
		}
		if g.appendItems[i] == "" {
			g.appendItems[i] = "{0} ├{2}: {1}┤"
		}
		if v, ok := calData.Get(loc, "fn."+fieldName[i]); ok {
			g.appendNames[i] = v
		} else if i < 10 {
			g.appendNames[i] = "F" + string(rune('0'+i))
		} else {
			g.appendNames[i] = "F1" + string(rune('0'+i-10))
		}
	}
	af := calData.Prefix(loc, "af.")
	keys := make([]string, 0, len(af))
	for k := range af {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g.add(af[k], k, true)
	}
	for i, st := range styleNames {
		v, ok := atTime(loc, st)
		if !ok {
			v, _ = calData.Get(loc, "dtf."+st)
		}
		g.dateTime[i] = v
	}
	genCache[k] = g
	return g
}

// defaultHourChar is ICU's getAllowedHourFormats: the -u-hc keyword, else
// the preferred hour format of timeData for language_REGION or REGION.
func defaultHourChar(t locale.Tag) byte {
	if hc, ok := t.Keyword("hc"); ok {
		switch hc {
		case "h11":
			return 'K'
		case "h12":
			return 'h'
		case "h23":
			return 'H'
		case "h24":
			return 'k'
		}
	}
	lang, region := t.Language, supplementalRegion(t)
	if lang == "" || lang == "und" || region == "" {
		if m, err := t.Maximize(); err == nil {
			if lang == "" || lang == "und" {
				lang = m.Language
			}
			if region == "" {
				region = m.Region
			}
		}
	}
	if region == "" {
		region = "001"
	}
	v, ok := supp("hc." + lang + "-" + region)
	if !ok {
		v, ok = supp("hc." + region)
	}
	if !ok || v == "" {
		return 'H'
	}
	switch v[0] {
	case 'h', 'H', 'K', 'k':
		return v[0]
	}
	return 'H'
}

// supplementalRegion is ICU's ulocimp_getRegionForSupplementalData with
// inferRegion = false: a valid -u-rg- region, else the tag's region.
func supplementalRegion(t locale.Tag) string {
	if rg, ok := t.Keyword("rg"); ok && len(rg) == 6 && strings.HasSuffix(rg, "zzzz") {
		return strings.ToUpper(rg[:2])
	}
	return t.Region
}

// atTime is the locale's DateTimePatterns%atTime entry for a style, as
// ICU's data has it. cldr-json resolves atTime laterally from the same
// locale's standard dateTimeFormats, which ICU's bundles do not: a
// locale whose own atTime values all equal its own standard ones
// (fr-ML) is skipped so the parent's atTime (fr) applies.
func atTime(loc, style string) (string, bool) {
	for l := loc; l != ""; l = locale.Parent(l) {
		own := calData.Local(l, "dta.standard.")
		if len(own) == 0 {
			continue
		}
		std := calData.Local(l, "dtf.")
		for k, v := range own {
			if std[k] != v {
				return calData.Get(l, "dta.standard."+style)
			}
		}
	}
	return calData.Get(loc, "dta.standard."+style)
}
