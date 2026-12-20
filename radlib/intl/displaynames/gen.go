//go:build ignore

// gen.go writes data/names.txt.gz from CLDR localenames, currency names
// and date field names:
//
//	internal/cldr/fetch.sh /tmp/cldr && go run gen.go -cldr /tmp/cldr
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/internal/cldrgen"
	"git.radon.win/radon/radgo/radlib/intl/locale"
)

func load(path string, v any) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	cldrgen.LoadJSON(path, v)
	return true
}

// altKey splits "US-alt-short" into ("US", "short").
func altKey(k string) (string, string) {
	if i := strings.Index(k, "-alt-"); i >= 0 {
		return k[:i], k[i+5:]
	}
	return k, ""
}

func main() {
	dir := flag.String("cldr", "/tmp/cldr", "CLDR JSON directory")
	flag.Parse()
	all := map[string]map[string]string{}
	for _, loc := range cldrgen.Locales(*dir) {
		m := map[string]string{}
		base := filepath.Join(*dir, "main", loc)
		// table adds names[key] as prefix+key (ICU's underscore ids for
		// languages) with the alt=short variants as "@short".
		table := func(prefix string, names map[string]string, under bool) {
			for k, v := range names {
				id, alt := altKey(k)
				if under {
					id = strings.ReplaceAll(id, "-", "_")
				}
				switch alt {
				case "":
					m[prefix+id] = v
				case "short":
					m[prefix+id+"@short"] = v
				}
			}
		}
		var lf struct {
			Main map[string]struct {
				LDN struct {
					Languages map[string]string `json:"languages"`
				} `json:"localeDisplayNames"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "languages.json"), &lf) {
			for _, v := range lf.Main {
				table("l.", v.LDN.Languages, true)
			}
		}
		var sf struct {
			Main map[string]struct {
				LDN struct {
					Scripts map[string]string `json:"scripts"`
				} `json:"localeDisplayNames"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "scripts.json"), &sf) {
			for _, v := range sf.Main {
				table("s.", v.LDN.Scripts, false)
			}
		}
		var tf struct {
			Main map[string]struct {
				LDN struct {
					Territories map[string]string `json:"territories"`
				} `json:"localeDisplayNames"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "territories.json"), &tf) {
			for _, v := range tf.Main {
				table("r.", v.LDN.Territories, false)
			}
		}
		var vf struct {
			Main map[string]struct {
				LDN struct {
					Variants map[string]string `json:"variants"`
				} `json:"localeDisplayNames"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "variants.json"), &vf) {
			for _, v := range vf.Main {
				table("v.", v.LDN.Variants, false)
			}
		}
		var nf struct {
			Main map[string]struct {
				LDN struct {
					Pattern map[string]string            `json:"localeDisplayPattern"`
					Keys    map[string]string            `json:"keys"`
					Types   map[string]map[string]string `json:"types"`
				} `json:"localeDisplayNames"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "localeDisplayNames.json"), &nf) {
			for _, v := range nf.Main {
				for k, p := range v.LDN.Pattern {
					m["p."+strings.TrimPrefix(k, "locale")] = p
				}
				table("k.", v.LDN.Keys, false)
				for key, types := range v.LDN.Types {
					table("t."+key+".", types, false)
				}
			}
		}
		var cf struct {
			Main map[string]struct {
				Numbers struct {
					Currencies map[string]map[string]string `json:"currencies"`
				} `json:"numbers"`
			} `json:"main"`
		}
		if load(filepath.Join(base, "currencies.json"), &cf) {
			for _, v := range cf.Main {
				for code, c := range v.Numbers.Currencies {
					if dn, ok := c["displayName"]; ok {
						m["c."+code] = dn
					} else if loc == "und" {
						// ICU's root names each of its currencies by its code.
						m["c."+code] = code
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
		if load(filepath.Join(base, "dateFields.json"), &df) {
			for _, v := range df.Main {
				for f, fv := range v.Dates.Fields {
					if dn, ok := fv["displayName"].(string); ok {
						m["d."+f] = dn
					}
				}
			}
		}
		all[loc] = m
	}
	// The locales ICU ships (internal/cldr/fetch.sh writes icuLocales.txt):
	// what Intl.DisplayNames resolves to, default-content ones included.
	b, err := os.ReadFile(filepath.Join(*dir, "icuLocales.txt"))
	if err != nil {
		log.Fatal(err)
	}
	for _, l := range strings.Fields(string(b)) {
		if l == "nb-SJ" {
			continue // in ICU's locale bundles but not in its index
		}
		all["und"]["avail."+l] = "1"
	}
	cldrgen.Write("data/names.txt.gz", all, locale.Parent)
}
