//go:build ignore

// gen.go writes data/reltime.txt.gz from CLDR dateFields:
//
//	internal/cldr/fetch.sh /tmp/cldr && go run gen.go -cldr /tmp/cldr
package main

import (
	"flag"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radlib-go/v2/intl/internal/cldrgen"
	"git.radon.win/radon/radlib-go/v2/intl/locale"
)

func main() {
	dir := flag.String("cldr", "/tmp/cldr", "CLDR JSON directory")
	flag.Parse()
	all := map[string]map[string]string{}
	units := map[string]bool{"year": true, "quarter": true, "month": true, "week": true, "day": true, "hour": true, "minute": true, "second": true}
	for _, loc := range cldrgen.Locales(*dir) {
		var df struct {
			Main map[string]struct {
				Dates struct {
					Fields map[string]map[string]any `json:"fields"`
				} `json:"dates"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "dateFields.json"), &df)
		m := map[string]string{}
		for _, v := range df.Main {
			for field, fm := range v.Dates.Fields {
				unit, _, _ := strings.Cut(field, "-")
				if !units[unit] {
					continue
				}
				for k, val := range fm {
					switch {
					case strings.HasPrefix(k, "relative-type-"):
						m[field+".rel."+strings.TrimPrefix(k, "relative-type-")] = val.(string)
					case strings.HasPrefix(k, "relativeTime-type-"):
						tl := strings.TrimPrefix(k, "relativeTime-type-")
						for kk, p := range val.(map[string]any) {
							m[field+"."+tl+"."+strings.TrimPrefix(kk, "relativeTimePattern-count-")] = p.(string)
						}
					}
				}
			}
		}
		all[loc] = m
	}
	cldrgen.Write("data/reltime.txt.gz", all, locale.Parent)
}
