// Package cldrgen helps the intl/ generators turn CLDR JSON into
// cldrdata files: flatten JSON objects into key paths, drop values equal
// to the parent locale's, and write the gzipped table.
package cldrgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/internal/cldrdata"
)

// LoadJSON reads and decodes a JSON file.
func LoadJSON(path string, v any) {
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		log.Fatalf("%s: %v", path, err)
	}
}

// Flatten turns nested objects into "a.b.c" keys with string values.
func Flatten(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, vv := range x {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			Flatten(p, vv, out)
		}
	case string:
		out[prefix] = x
	case []any:
		for i, vv := range x {
			Flatten(fmt.Sprintf("%s.%d", prefix, i), vv, out)
		}
	case bool:
		out[prefix] = fmt.Sprint(x)
	case float64:
		out[prefix] = fmt.Sprint(x)
	}
}

// Locales lists the locale directories under dir/main.
func Locales(dir string) []string {
	ents, err := os.ReadDir(filepath.Join(dir, "main"))
	if err != nil {
		log.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`).Replace(s)
}

// Write writes per-locale data, keeping in each locale only the values
// that differ from what its parent chain resolves to. parent gives a
// locale's parent ("" for und).
func Write(path string, data map[string]map[string]string, parent func(string) string) {
	resolve := func(loc, key string) (string, bool) {
		for l := loc; l != ""; l = parent(l) {
			if v, ok := data[l][key]; ok {
				return v, true
			}
		}
		return "", false
	}
	var locs []string
	for l := range data {
		locs = append(locs, l)
	}
	sort.Strings(locs)
	var buf bytes.Buffer
	n := 0
	for _, l := range locs {
		keys := make([]string, 0, len(data[l]))
		for k := range data[l] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		wrote := false
		for _, k := range keys {
			v := data[l][k]
			if p := parent(l); p != "" {
				if pv, ok := resolve(p, k); ok && pv == v {
					continue
				}
			}
			fmt.Fprintf(&buf, "%s\t%s\t%s\n", l, k, escape(v))
			n++
			wrote = true
		}
		if !wrote {
			// Keep an entry so the locale counts as available.
			fmt.Fprintf(&buf, "%s\t\t\n", l)
		}
	}
	gz, err := cldrdata.Pack(buf.String())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, gz, 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%s: %d locales, %d values, %d bytes", path, len(locs), n, len(gz))
}
