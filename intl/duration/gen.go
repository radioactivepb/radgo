//go:build ignore

// gen.go writes data/sep.txt.gz: for each locale and numbering system the
// timeSeparator symbol of CLDR's numbers, which V8 (through ICU's
// DateFormatSymbols::getTimeSeparatorString) and JavaScriptCore use as the
// separator of Intl.DurationFormat's digital style:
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
		var nf struct {
			Main map[string]struct {
				Numbers map[string]any `json:"numbers"`
			} `json:"main"`
		}
		cldrgen.LoadJSON(filepath.Join(*dir, "main", loc, "numbers.json"), &nf)
		m := map[string]string{}
		for _, v := range nf.Main {
			for k, t := range v.Numbers {
				ns, ok := strings.CutPrefix(k, "symbols-numberSystem-")
				if !ok {
					continue
				}
				if s, ok := t.(map[string]any)["timeSeparator"].(string); ok {
					m[ns] = s
				}
			}
		}
		all[loc] = m
	}
	cldrgen.Write("data/sep.txt.gz", all, locale.Parent)
}
