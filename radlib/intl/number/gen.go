//go:build ignore

// gen.go writes data/*.txt.gz from CLDR JSON:
//
//	internal/cldr/fetch.sh /tmp/cldr && go run gen.go -cldr /tmp/cldr
package main

import (
	"flag"
	"path/filepath"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/internal/cldrgen"
	"git.radon.win/radon/radgo/radlib/intl/locale"
)

// Units ECMA-402 sanctions (Table "Simple units sanctioned for use").
var sanctioned = map[string]bool{}

func init() {
	for _, u := range strings.Fields(`acre bit byte celsius centimeter day degree fahrenheit
		fluid-ounce foot gallon gigabit gigabyte gram hectare hour inch kilobit kilobyte
		kilogram kilometer liter megabit megabyte meter microsecond mile mile-scandinavian
		milliliter millimeter millisecond minute month nanosecond ounce percent petabyte
		pound second stone terabit terabyte week yard year`) {
		sanctioned[u] = true
	}
}

func depth(loc string) int {
	n := 0
	for l := loc; l != "" && l != "und"; l = locale.Parent(l) {
		n++
	}
	return n
}

func main() {
	dir := flag.String("cldr", "/tmp/cldr", "CLDR JSON directory")
	flag.Parse()
	core := map[string]map[string]string{}
	var order []string
	special := map[string]bool{}                     // locale|code with a currency-specific format
	raw := map[string]map[string]map[string]string{} // locale -> code -> currencies.json fields
	curs := map[string]map[string]string{}
	units := map[string]map[string]string{}
	for _, loc := range cldrgen.Locales(*dir) {
		c := map[string]string{}
		var nf struct {
			Main map[string]struct {
				Numbers map[string]any `json:"numbers"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "numbers.json"), &nf)
		for _, v := range nf.Main {
			for k, val := range v.Numbers {
				switch {
				case k == "defaultNumberingSystem":
					c["ns"] = val.(string)
				case k == "otherNumberingSystems":
					for kk, vv := range val.(map[string]any) {
						c["ns."+kk] = vv.(string)
					}
				case k == "minimumGroupingDigits":
					c["mgd"] = val.(string)
				case strings.HasPrefix(k, "symbols-numberSystem-"):
					cldrgen.Flatten("sym."+strings.TrimPrefix(k, "symbols-numberSystem-"), val, c)
				case strings.HasPrefix(k, "decimalFormats-numberSystem-"):
					cldrgen.Flatten("dec."+strings.TrimPrefix(k, "decimalFormats-numberSystem-"), val, c)
				case strings.HasPrefix(k, "percentFormats-numberSystem-"):
					cldrgen.Flatten("pct."+strings.TrimPrefix(k, "percentFormats-numberSystem-"), val, c)
				case strings.HasPrefix(k, "scientificFormats-numberSystem-"):
					cldrgen.Flatten("sci."+strings.TrimPrefix(k, "scientificFormats-numberSystem-"), val, c)
				case strings.HasPrefix(k, "currencyFormats-numberSystem-"):
					cldrgen.Flatten("cur."+strings.TrimPrefix(k, "currencyFormats-numberSystem-"), val, c)
				case strings.HasPrefix(k, "miscPatterns-numberSystem-"):
					cldrgen.Flatten("misc."+strings.TrimPrefix(k, "miscPatterns-numberSystem-"), val, c)
				}
			}
		}
		// The currencySpacing match expressions are the same everywhere;
		// keep only insertBetween.
		for k := range c {
			if strings.Contains(k, ".currencySpacing.") && !strings.HasSuffix(k, "insertBetween") {
				delete(c, k)
			}
		}
		core[loc] = c
		order = append(order, loc)

		var cf struct {
			Main map[string]struct {
				Numbers struct {
					Currencies map[string]map[string]string `json:"currencies"`
				} `json:"numbers"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "currencies.json"), &cf)
		cm := map[string]string{}
		for _, v := range cf.Main {
			raw[loc] = v.Numbers.Currencies
			for code, m := range v.Numbers.Currencies {
				for k, s := range m {
					switch {
					case k == "displayName":
						cm[code+".name"] = s
					case strings.HasPrefix(k, "displayName-count-"):
						cm[code+".name."+strings.TrimPrefix(k, "displayName-count-")] = s
					case k == "symbol":
						cm[code+".sym"] = s
					case k == "symbol-alt-narrow":
						cm[code+".narrow"] = s
					case k == "pattern", k == "decimal", k == "group":
						special[loc+"|"+code] = true
					}
				}
			}
		}
		curs[loc] = cm

		var uf struct {
			Main map[string]struct {
				Units map[string]map[string]any `json:"units"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "units.json"), &uf)
		um := map[string]string{}
		for _, v := range uf.Main {
			for _, width := range []string{"long", "short", "narrow"} {
				for k, val := range v.Units[width] {
					m, ok := val.(map[string]any)
					if !ok {
						continue
					}
					if k == "per" {
						if p, ok := m["compoundUnitPattern"].(string); ok {
							um[width+".per"] = p
						}
						continue
					}
					cat, unit, ok := strings.Cut(k, "-")
					if !ok {
						continue
					}
					if num, den, isPer := strings.Cut(unit, "-per-"); isPer {
						// Precomposed X-per-Y units, used for
						// "kilometer-per-hour" when both parts are sanctioned.
						if !sanctioned[num] || !sanctioned[den] {
							continue
						}
					} else if !sanctioned[unit] {
						continue
					}
					if unit == "percent" && cat != "concentr" {
						continue
					}
					for kk, vv := range m {
						s, _ := vv.(string)
						switch {
						case kk == "displayName":
							um[width+"."+unit+".dn"] = s
						case strings.HasPrefix(kk, "unitPattern-count-"):
							um[width+"."+unit+"."+strings.TrimPrefix(kk, "unitPattern-count-")] = s
						case kk == "perUnitPattern":
							um[width+"."+unit+".per"] = s
						}
					}
				}
			}
		}
		units[loc] = um
	}

	// Compact "long" patterns: CLDR root aliases long to the same
	// locale's short, and cldr-json resolves that alias, so long entries
	// a locale does not define show up equal to its short ones. ICU has
	// no such alias (it falls back to short at run time, as format.go
	// does), so drop long entries equal to the locale's short entry
	// unless an ancestor below root defines that long entry.
	kept := map[string]map[string]bool{} // locale -> long keys kept
	ancestorKept := func(loc, k string) bool {
		for l := locale.Parent(loc); l != "" && l != "und"; l = locale.Parent(l) {
			if kept[l][k] {
				return true
			}
		}
		return false
	}
	sort.SliceStable(order, func(i, j int) bool { return depth(order[i]) < depth(order[j]) })
	for _, loc := range order {
		c := core[loc]
		kept[loc] = map[string]bool{}
		for k, v := range c {
			parts := strings.SplitN(k, ".", 4)
			if len(parts) < 4 || parts[0] != "dec" || parts[2] != "long" {
				continue
			}
			short := "dec." + parts[1] + ".short." + parts[3]
			if loc == "und" || (c[short] == v && !ancestorKept(loc, k)) {
				delete(c, k)
				continue
			}
			kept[loc][k] = true
		}
	}

	// Currency-specific formats (e.g. EUR in en-150): ICU stores them as
	// (pattern, decimal, group) with the gaps filled from the defining
	// locale, and uses them as described in format.go.
	resolve := func(loc string, keys ...string) string {
		for _, k := range keys {
			for l := loc; l != ""; l = locale.Parent(l) {
				if v, ok := core[l][k]; ok {
					return v
				}
				if l == "und" {
					break
				}
			}
		}
		return ""
	}
	for lc := range special {
		loc, code, _ := strings.Cut(lc, "|")
		m := raw[loc][code]
		// cldr-json repeats inherited entries; ICU keeps them only in
		// the locale that defines them, filled from that locale.
		inherited := false
		for l := locale.Parent(loc); l != "" && !inherited; l = locale.Parent(l) {
			if pm, ok := raw[l][code]; ok && special[l+"|"+code] {
				inherited = pm["pattern"] == m["pattern"] && pm["decimal"] == m["decimal"] && pm["group"] == m["group"]
			}
			if l == "und" {
				break
			}
		}
		if inherited {
			continue
		}
		ns := resolve(loc, "ns")
		get := func(field string, keys ...string) string {
			if v, ok := m[field]; ok {
				return v
			}
			return resolve(loc, keys...)
		}
		curs[loc][code+".pat"] = get("pattern", "cur."+ns+".standard", "cur.latn.standard")
		curs[loc][code+".dec"] = get("decimal", "sym."+ns+".currencyDecimal", "sym."+ns+".decimal", "sym.latn.decimal")
		curs[loc][code+".grp"] = get("group", "sym."+ns+".currencyGroup", "sym."+ns+".group", "sym.latn.group")
	}

	// Supplemental data lives under "und".
	supp := map[string]string{}
	var ns struct {
		Supplemental struct {
			NumberingSystems map[string]map[string]string `json:"numberingSystems"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/numberingSystems.json"), &ns)
	for name, m := range ns.Supplemental.NumberingSystems {
		if m["_type"] == "numeric" {
			supp["digits."+name] = m["_digits"]
		}
	}
	var cd struct {
		Supplemental struct {
			CurrencyData struct {
				Fractions map[string]map[string]string              `json:"fractions"`
				Region    map[string][]map[string]map[string]string `json:"region"`
			} `json:"currencyData"`
		} `json:"supplemental"`
	}
	cldrgen.LoadJSON(filepath.Join(*dir, "supplemental/currencyData.json"), &cd)
	for region, list := range cd.Supplemental.CurrencyData.Region {
		for _, e := range list {
			for code, m := range e {
				if m["_to"] == "" && m["_tender"] != "false" {
					supp["region."+region] = code
				}
			}
		}
	}
	for code, m := range cd.Supplemental.CurrencyData.Fractions {
		supp["curdigits."+code] = m["_digits"]
		if m["_rounding"] != "" && m["_rounding"] != "0" {
			supp["curround."+code] = m["_rounding"]
		}
	}

	// cldr-json leaves out the non-Latin symbol sets of root.xml, which
	// ICU uses for e.g. en-u-nu-arab. Every other numbering system in
	// root aliases latn.
	rootSyms := map[string][2]string{
		"decimal": {"\u066b", "\u066b"}, "group": {"\u066c", "\u066c"},
		"list": {"\u061b", "\u061b"}, "percentSign": {"\u066a\u061c", "\u066a"},
		"plusSign": {"\u061c+", "\u200e+\u200e"}, "minusSign": {"\u061c-", "\u200e-\u200e"},
		"approximatelySign": {"~", "~"}, "exponential": {"\u0627\u0633", "\u00d7\u06f1\u06f0^"},
		"superscriptingExponent": {"\u00d7", "\u00d7"}, "perMille": {"\u0609", "\u0609"},
		"infinity": {"\u221e", "\u221e"}, "nan": {"NaN", "NaN"}, "timeSeparator": {":", "\u066b"},
	}
	// root.xml also has real (non-alias) arab patterns.
	for k, v := range map[string]string{
		"cur.arab.standard": "#,##0.00\u00a0¤", "cur.arab.accounting": "#,##0.00\u00a0¤",
		"cur.arab.standard-noCurrency": "#,##0.00", "cur.arab.accounting-noCurrency": "#,##0.00",
		"pct.arab.standard": "#,##0%",
	} {
		core["und"][k] = v
	}
	for k, v := range rootSyms {
		core["und"]["sym.arab."+k] = v[0]
		core["und"]["sym.arabext."+k] = v[1]
	}

	parent := locale.Parent
	cldrgen.Write("data/numbers.txt.gz", core, parent)
	cldrgen.Write("data/currencies.txt.gz", curs, parent)
	cldrgen.Write("data/units.txt.gz", units, parent)
	cldrgen.Write("data/supplemental.txt.gz", map[string]map[string]string{"und": supp}, parent)
}
