//go:build ignore

// gen.go writes data/lists.txt.gz from CLDR listPatterns:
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
	for _, loc := range cldrgen.Locales(*dir) {
		var lf struct {
			Main map[string]struct {
				ListPatterns map[string]map[string]string `json:"listPatterns"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "listPatterns.json"), &lf)
		m := map[string]string{}
		for _, v := range lf.Main {
			for k, ps := range v.ListPatterns {
				// listPattern-type-or-short -> or-short
				k = strings.TrimPrefix(k, "listPattern-type-")
				for part, p := range ps {
					m[k+"."+part] = p
				}
			}
		}
		all[loc] = m
	}
	cldrgen.Write("data/lists.txt.gz", all, locale.Parent)
}
