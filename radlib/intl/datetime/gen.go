//go:build ignore

// gen.go writes data/*.txt.gz from CLDR JSON (Gregorian calendar, time
// zone names, and supplemental time data):
//
//	internal/cldr/fetch.sh /tmp/cldr && go run gen.go -cldr /tmp/cldr
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrdata"
	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrgen"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

func main() {
	dir := flag.String("cldr", "/tmp/cldr", "CLDR JSON directory")
	flag.Parse()
	cal := map[string]map[string]string{}
	tz := map[string]map[string]string{}
	for _, loc := range cldrgen.Locales(*dir) {
		var cf struct {
			Main map[string]struct {
				Dates struct {
					Calendars struct {
						Gregorian map[string]any `json:"gregorian"`
					} `json:"calendars"`
				} `json:"dates"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "ca-gregorian.json"), &cf)
		m := map[string]string{}
		for _, v := range cf.Main {
			g := v.Dates.Calendars.Gregorian
			flat := map[string]string{}
			for _, k := range []string{"months", "days", "dayPeriods", "eras", "dateFormats", "timeFormats", "dateTimeFormats", "dateTimeFormats-atTime"} {
				cldrgen.Flatten(k, g[k], flat)
			}
			for k, val := range flat {
				if strings.Contains(k, "-alt-") && !strings.HasSuffix(k, "-alt-variant") {
					continue
				}
				if strings.HasSuffix(k, "-alt-variant") {
					continue
				}
				p := strings.Split(k, ".")
				switch p[0] {
				case "months", "days", "dayPeriods":
					// months.format.abbreviated.1
					if len(p) == 4 {
						pre := map[string]string{"months": "M", "days": "E", "dayPeriods": "P"}[p[0]]
						m[pre+"."+p[1]+"."+p[2]+"."+p[3]] = val
					}
				case "eras":
					// eras.eraAbbr.0
					if len(p) == 3 {
						m["G."+strings.TrimPrefix(p[1], "era")+"."+p[2]] = val
					}
				case "dateFormats", "timeFormats":
					if len(p) == 2 {
						m[p[0][:1]+"f."+p[1]] = val
					}
				case "dateTimeFormats", "dateTimeFormats-atTime":
					pre := "dtf."
					if p[0] == "dateTimeFormats-atTime" {
						pre = "dta."
					}
					switch {
					case len(p) == 2:
						m[pre+p[1]] = val
					case len(p) == 3 && p[1] == "standard" && pre == "dta.":
						m[pre+p[1]+"."+p[2]] = val
					case len(p) == 3 && p[1] == "availableFormats":
						if strings.Contains(p[2], "-count-") {
							continue
						}
						m["af."+p[2]] = val
					case len(p) == 3 && p[1] == "appendItems":
						m["ai."+p[2]] = val
					case len(p) == 3 && p[1] == "intervalFormats":
						m["if."+p[2]] = val // intervalFormatFallback
					case len(p) == 4 && p[1] == "intervalFormats":
						m["if."+p[2]+"."+p[3]] = val
					}
				}
			}
		}
		var df struct {
			Main map[string]struct {
				Dates struct {
					Fields map[string]map[string]any `json:"fields"`
				} `json:"dates"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "dateFields.json"), &df)
		for _, v := range df.Main {
			for f, fv := range v.Dates.Fields {
				if dn, ok := fv["displayName"].(string); ok && !strings.Contains(f, "-") {
					m["fn."+f] = dn
				}
			}
		}
		cal[loc] = m

		var zf struct {
			Main map[string]struct {
				Dates struct {
					TimeZoneNames map[string]any `json:"timeZoneNames"`
				} `json:"dates"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "timeZoneNames.json"), &zf)
		z := map[string]string{}
		for _, v := range zf.Main {
			for k, val := range v.Dates.TimeZoneNames {
				switch k {
				case "hourFormat", "gmtFormat", "gmtZeroFormat", "gmtUnknownFormat", "regionFormat", "regionFormat-type-daylight", "regionFormat-type-standard", "fallbackFormat":
					z[k] = val.(string)
				case "metazone":
					flat := map[string]string{}
					cldrgen.Flatten("mz", val, flat)
					for kk, vv := range flat {
						z[kk] = vv
					}
				case "zone":
					flat := map[string]string{}
					cldrgen.Flatten("", val, flat)
					for kk, vv := range flat {
						kk = strings.TrimPrefix(kk, ".")
						if strings.HasSuffix(kk, "._type") {
							continue
						}
						// Europe.London.long.daylight -> z.Europe/London.long.daylight
						p := strings.Split(kk, ".")
						i := len(p) - 1
						for i > 0 && (p[i] == "long" || p[i] == "short" || p[i] == "generic" || p[i] == "standard" || p[i] == "daylight" || p[i] == "exemplarCity") {
							i--
						}
						z["z."+strings.Join(p[:i+1], "/")+"."+strings.Join(p[i+1:], ".")] = vv
					}
				}
			}
		}
		if b, err := os.ReadFile(filepath.Join(*dir, "main", loc, "territories.json")); err == nil {
			var tf struct {
				Main map[string]struct {
					LocaleDisplayNames struct {
						Territories map[string]string `json:"territories"`
					} `json:"localeDisplayNames"`
				} `json:"main"`
			}
			if err := json.Unmarshal(b, &tf); err != nil {
				log.Fatal(err)
			}
			for _, v := range tf.Main {
				for r, name := range v.LocaleDisplayNames.Territories {
					if len(r) == 2 {
						z["t."+r] = name
					}
				}
			}
		}
		tz[loc] = z
	}

	supp := map[string]string{}
	var td struct {
		Supplemental struct {
			TimeData map[string]map[string]string `json:"timeData"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/timeData.json"), &td)
	for k, v := range td.Supplemental.TimeData {
		supp["hc."+k] = v["_preferred"] + " " + v["_allowed"]
	}
	var dp struct {
		Supplemental struct {
			DayPeriodRuleSet map[string]map[string]map[string]string `json:"dayPeriodRuleSet"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/dayPeriods.json"), &dp)
	for lang, rules := range dp.Supplemental.DayPeriodRuleSet {
		var parts []string
		for name, r := range rules {
			if r["_at"] != "" {
				parts = append(parts, name+" at "+r["_at"])
			} else {
				parts = append(parts, name+" "+r["_from"]+" "+r["_before"])
			}
		}
		sort.Strings(parts)
		supp["dp."+lang] = strings.Join(parts, ";")
	}
	var mz struct {
		Supplemental struct {
			MetaZones struct {
				MetazoneInfo struct {
					Timezone map[string]any `json:"timezone"`
				} `json:"metazoneInfo"`
				Metazones []struct {
					MapZone map[string]string `json:"mapZone"`
				} `json:"metazones"`
			} `json:"metaZones"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/metaZones.json"), &mz)
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, vv := range v {
				walk(prefix+"/"+k, vv)
			}
		case []any:
			var parts []string
			for _, e := range v {
				u := e.(map[string]any)["usesMetazone"].(map[string]any)
				s := func(k string) string { x, _ := u[k].(string); return x }
				parts = append(parts, s("_mzone")+"|"+s("_from")+"|"+s("_to"))
			}
			supp["mz."+strings.TrimPrefix(prefix, "/")] = strings.Join(parts, ";")
		}
	}
	walk("", mz.Supplemental.MetaZones.MetazoneInfo.Timezone)
	for _, e := range mz.Supplemental.MetaZones.Metazones {
		supp["mzp."+e.MapZone["_other"]+"."+e.MapZone["_territory"]] = e.MapZone["_type"]
	}
	var cp struct {
		Supplemental struct {
			CalendarPreferenceData map[string][]string `json:"calendarPreferenceData"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/calendarPreferenceData.json"), &cp)
	for r, l := range cp.Supplemental.CalendarPreferenceData {
		supp["cal."+r] = l[0]
	}

	zoneSupp(*dir, supp)

	// The JSON is resolved, so a zone name a parent has and the child
	// lacks was removed on purpose (CLDR's ∅∅∅, e.g. en-001 has no "PST").
	// Mark those so lookups stop instead of inheriting.
	for loc, m := range tz {
		p := locale.Parent(loc)
		if p == "" {
			continue
		}
		for k := range tz[p] {
			if _, ok := m[k]; !ok && (strings.HasPrefix(k, "mz.") || strings.HasPrefix(k, "z.")) {
				m[k] = cldrdata.None
			}
		}
	}

	cldrgen.Write("data/gregorian.txt.gz", cal, locale.Parent)
	cldrgen.Write("data/zones.txt.gz", tz, locale.Parent)
	cldrgen.Write("data/supplemental.txt.gz", map[string]map[string]string{"und": supp}, locale.Parent)
}

// zoneSupp adds time zone identity data: tzc.<id> = CLDR canonical ID
// (for aliases), tzr.<canonical> = ISO region (ICU's zoneinfo64 Regions,
// from tzdata zone.tab), pz.<region> = primary zone (metaZones.xml), and
// tzids = every known ID, for case-insensitive lookup.
func zoneSupp(dir string, supp map[string]string) {
	var tzj struct {
		Keyword struct {
			U struct {
				Tz map[string]any `json:"tz"`
			} `json:"u"`
		} `json:"keyword"`
	}
	cldrgen.LoadJSON(filepath.Join(dir, "bcp47/timezone.json"), &tzj)
	canon := map[string]string{}
	for k, v := range tzj.Keyword.U.Tz {
		e, ok := v.(map[string]any)
		if !ok || strings.HasPrefix(k, "_") {
			continue
		}
		a, _ := e["_alias"].(string)
		ids := strings.Fields(a)
		for _, id := range ids {
			canon[id] = ids[0]
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "supplemental/zoneinfo64.txt"))
	if err != nil {
		log.Fatal(err)
	}
	src := string(b)
	region := map[string]string{}
	for _, m := range regexp.MustCompile(`"(\w+)", //Z#\d+ (\S+)`).FindAllStringSubmatch(src, -1) {
		region[m[2]] = m[1]
	}
	// Links: /* ID */ :int { n } //Z#i
	names := []string{}
	nb := src[strings.Index(src, " Names {"):]
	nb = nb[:strings.Index(nb, "}")]
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(nb, -1) {
		names = append(names, m[1])
	}
	for _, m := range regexp.MustCompile(`/\* (\S+) \*/ :int \{ (\d+) \}`).FindAllStringSubmatch(src, -1) {
		if _, ok := canon[m[1]]; ok {
			continue
		}
		var n int
		for _, c := range m[2] {
			n = n*10 + int(c-'0')
		}
		if c, ok := canon[names[n]]; ok {
			canon[m[1]] = c
		} else {
			canon[m[1]] = names[n]
		}
	}
	// ICU (as shipped with Node 22, tz 2026e) keeps the POSIX-style IDs
	// such as EST5EDT as zones of their own, without names, although CLDR
	// 48 lists them as aliases.
	posix := regexp.MustCompile(`^[A-Z]{3}[0-9][A-Z]{3}$`)
	for id := range canon {
		if posix.MatchString(id) {
			canon[id] = id
		}
	}
	all := map[string]bool{}
	for _, id := range names {
		all[id] = true
	}
	for id, c := range canon {
		all[id] = true
		if c != id {
			supp["tzc."+id] = c
		}
	}
	for id, r := range region {
		if c, ok := canon[id]; (!ok || c == id) && r != "001" && !posix.MatchString(id) {
			supp["tzr."+id] = r
		}
	}
	var ids []string
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	supp["tzids"] = strings.Join(ids, " ")
	x, err := os.ReadFile(filepath.Join(dir, "supplemental/metaZones.xml"))
	if err != nil {
		log.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`<primaryZone iso3166="(\w+)">([^<]+)</primaryZone>`).FindAllStringSubmatch(string(x), -1) {
		supp["pz."+m[1]] = m[2]
	}
}
