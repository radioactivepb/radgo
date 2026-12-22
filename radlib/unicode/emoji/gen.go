//go:build ignore

// gen.go writes tables.go, data/emoji.txt.gz, data/groups.txt.gz and
// data/en.txt.gz in this package and annotations/data/*.txt.gz from the
// Unicode emoji data files, CLDR's character labels and emoji annotations
// and gemoji's shortcodes:
//
//	../../internal/ucd/fetch.sh /tmp/ucd 18.0.0
//	../../internal/cldr/fetch.sh /tmp/cldr
//	curl -fsSL -o /tmp/gemoji.json https://raw.githubusercontent.com/github/gemoji/5476a66d2794e0d1551b1f96e449afc72e9f7bec/db/emoji.json
//	go run gen.go -ucd /tmp/ucd -cldr /tmp/cldr -gemoji /tmp/gemoji.json -version 18.0.0
//
// gemoji is pinned to its v4.1.0 tag (MIT licence, see NOTICE).
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/rtable"
	"git.radon.win/radon/radgo/radlib/internal/ucd"
	"git.radon.win/radon/radgo/radlib/intl/locale"
)

const cldrVersion = "48.2"

// entry is one fully-qualified emoji (or component) from emoji-test.txt.
type entry struct {
	group, subgroup string
	seq             string
	version         string
	name            string
	alts            []string // minimally-qualified and unqualified forms
	codes           []string // gemoji shortcodes
	variant         bool     // carries a skin tone modifier
	base            *entry   // for a variant
}

func isModifier(r rune) bool { return r >= 0x1F3FB && r <= 0x1F3FF }

func hasModifier(s string) bool { return strings.IndexFunc(s, isModifier) >= 0 }

func parseTest(path, version string) []*entry {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var out []*entry
	byBare := map[string]*entry{} // sequence without FE0F -> entry
	var group, subgroup string
	sawVersion := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "# Version: "); ok {
			if !strings.HasPrefix(version, strings.TrimSpace(v)+".") {
				log.Fatalf("gen: emoji-test.txt is version %s, -version is %s", v, version)
			}
			sawVersion = true
		}
		if g, ok := strings.CutPrefix(line, "# group: "); ok {
			group = g
			continue
		}
		if s, ok := strings.CutPrefix(line, "# subgroup: "); ok {
			subgroup = s
			continue
		}
		if line == "" || line[0] == '#' {
			continue
		}
		cps, rest, _ := strings.Cut(line, ";")
		status, comment, _ := strings.Cut(rest, "#")
		status = strings.TrimSpace(status)
		rs := ucd.Must(ucd.ParseCodePoints(strings.TrimSpace(cps)))
		seq := string(rs)
		// comment: " 😀 E1.0 grinning face"
		fs := strings.SplitN(strings.TrimSpace(comment), " ", 3)
		if len(fs) != 3 || fs[0] != seq || !strings.HasPrefix(fs[1], "E") {
			log.Fatalf("gen: bad emoji-test line %q", line)
		}
		bare := strings.ReplaceAll(seq, "\uFE0F", "")
		switch status {
		case "fully-qualified", "component":
			e := &entry{group: group, subgroup: subgroup, seq: seq, version: fs[1][1:], name: fs[2], variant: hasModifier(seq) && status != "component"}
			if byBare[bare] != nil {
				log.Fatalf("gen: duplicate %q", line)
			}
			byBare[bare] = e
			out = append(out, e)
		case "minimally-qualified", "unqualified":
			e := byBare[bare]
			if e == nil {
				log.Fatalf("gen: %s before its fully-qualified form: %q", status, line)
			}
			e.alts = append(e.alts, seq)
		default:
			log.Fatalf("gen: unknown status %q", status)
		}
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	if !sawVersion {
		log.Fatal("gen: no Version line in emoji-test.txt")
	}
	return out
}

// linkVariants sets base for every skin tone variant: the emoji without
// tones whose sequence is the variant's with modifiers (and U+FE0F)
// removed, or failing that (mixed-tone multi-person forms such as
// 🫱🏻‍🫲🏿, whose base is 🤝) the one in the same subgroup whose name is
// the longest prefix of the variant's name ending before ": " ("kiss"
// for "kiss: person, person, light skin tone, dark skin tone"). Variants
// are not always next to their base in the file.
func linkVariants(es []*entry) {
	strip := func(s string) string {
		return strings.Map(func(r rune) rune {
			if isModifier(r) || r == 0xFE0F {
				return -1
			}
			return r
		}, s)
	}
	names := map[string]*entry{}
	seqs := map[string]*entry{}
	for _, e := range es {
		if !e.variant {
			names[e.subgroup+"/"+e.name] = e
			seqs[strip(e.seq)] = e
		}
	}
	for _, e := range es {
		if !e.variant {
			continue
		}
		e.base = seqs[strip(e.seq)]
		for i := len(e.name) - 2; i > 0 && e.base == nil; i-- {
			if e.name[i:i+2] == ": " {
				e.base = names[e.subgroup+"/"+e.name[:i]]
			}
		}
		if e.base == nil {
			log.Fatalf("gen: variant %q has no base", e.name)
		}
		if e.base.subgroup != e.subgroup {
			log.Fatalf("gen: variant %q is not in its base's subgroup", e.name)
		}
	}
	// A base comes before its variants (the run-time loader relies on it).
	pos := map[*entry]int{}
	for i, e := range es {
		pos[e] = i
		if p, ok := pos[e.base]; e.base != nil && (!ok || p >= i) {
			log.Fatalf("gen: variant %q before its base", e.name)
		}
	}
}

func props(dir string) *rtable.Table8 {
	bits := map[string]uint16{
		"Emoji": 1, "Emoji_Presentation": 2, "Emoji_Modifier": 4,
		"Emoji_Modifier_Base": 8, "Emoji_Component": 16, "Extended_Pictographic": 32,
	}
	b := rtable.NewBuilder(0)
	for _, l := range ucd.Must(ucd.Parse(filepath.Join(dir, "emoji-data.txt"))) {
		bit, ok := bits[l.Fields[0]]
		if !ok {
			log.Fatalf("gen: unknown emoji property %q", l.Fields[0])
		}
		for r := l.Lo; r <= l.Hi; r++ {
			b.Set(r, b.Get(r)|bit)
		}
	}
	return b.Build8()
}

func gemoji(path string, es []*entry) {
	var g []struct {
		Emoji   string   `json:"emoji"`
		Aliases []string `json:"aliases"`
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.Unmarshal(b, &g); err != nil {
		log.Fatal(err)
	}
	find := map[string]*entry{}
	for _, e := range es {
		find[e.seq] = e
		for _, a := range e.alts {
			find[a] = e
		}
	}
	seen := map[string]bool{}
	for _, x := range g {
		e := find[x.Emoji]
		if e == nil {
			log.Printf("gen: gemoji %q (%v) is not an RGI emoji; skipped", x.Emoji, x.Aliases)
			continue
		}
		for _, a := range x.Aliases {
			if a == "" || strings.ContainsAny(a, " \t\n:") || seen[a] {
				log.Fatalf("gen: bad or duplicate gemoji alias %q", a)
			}
			seen[a] = true
			e.codes = append(e.codes, a)
		}
	}
}

func writeGz(path string, data []byte) {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(data)
	zw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

// writeEmoji writes data/emoji.txt.gz: group lines "G name", subgroup
// lines "S name", then one line per emoji:
// seq \t version \t name \t shortcodes (space-separated) \t base [\t alt ...],
// where base is the base emoji's sequence for a skin tone variant and
// empty otherwise.
func writeEmoji(es []*entry) {
	var b bytes.Buffer
	var g, s string
	for _, e := range es {
		if e.group != g {
			g = e.group
			fmt.Fprintf(&b, "G %s\n", g)
		}
		if e.subgroup != s {
			s = e.subgroup
			fmt.Fprintf(&b, "S %s\n", s)
		}
		base := ""
		if e.base != nil {
			base = e.base.seq
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s", e.seq, e.version, e.name, strings.Join(e.codes, " "), base)
		for _, a := range e.alts {
			fmt.Fprintf(&b, "\t%s", a)
		}
		b.WriteByte('\n')
	}
	writeGz("data/emoji.txt.gz", b.Bytes())
}

// ann is one emoji's annotation in one locale; empty fields inherit.
type ann struct {
	name string
	kw   []string
}

type annJSON map[string]struct {
	Default []string `json:"default"`
	TTS     []string `json:"tts"`
}

func loadAnn(path, key string) annJSON {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		log.Fatal(err)
	}
	var v map[string]struct {
		Annotations annJSON `json:"annotations"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		log.Fatalf("gen: %s: %v", path, err)
	}
	return v[key].Annotations
}

func clean(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\t\n") {
		log.Fatalf("gen: tab or newline in annotation %q", s)
	}
	return s
}

// groupLabels gives, for each emoji-test.txt group, the CLDR character
// label (common/main/*.xml, characterLabels) that names it best. CLDR has
// no "Smileys & Emotion" and no "People & Body"; its "smileys_people"
// spans both groups, so they take "smiley" and "person". Component has
// none, as pickers leave it out.
var groupLabels = map[string]string{
	"Smileys & Emotion": "smiley",
	"People & Body":     "person",
	"Component":         "",
	"Animals & Nature":  "animals_nature",
	"Food & Drink":      "food_drink",
	"Travel & Places":   "travel_places",
	"Activities":        "activities",
	"Objects":           "objects",
	"Symbols":           "symbols",
	"Flags":             "flags",
}

// heading returns s with its first letter in title case, as a tab or a
// section title has it: many locales' labels are lower case.
func heading(loc, s string) string {
	r, n := utf8.DecodeRuneInString(s)
	t := unicode.ToTitle(r)
	if l, _, _ := strings.Cut(loc, "-"); l == "tr" || l == "az" {
		t = unicode.TurkishCase.ToTitle(r)
	}
	return string(t) + s[n:]
}

// writeGroups writes data/groups.txt.gz: a line for each locale whose
// labels differ from its CLDR parent's, sorted by locale: the locale,
// then a tab and the label for each group in emoji-test.txt's order
// (empty when no locale on the chain has one, and for Component). English and its children are left out:
// CLDR's English labels are for single characters ("animal or nature"),
// and emoji-test.txt's own group names are better.
func writeGroups(dir string, es []*entry) {
	var groups []string
	for _, e := range es {
		if len(groups) == 0 || groups[len(groups)-1] != e.group {
			groups = append(groups, e.group)
		}
	}
	for _, g := range groups {
		if _, ok := groupLabels[g]; !ok {
			log.Fatalf("gen: no groupLabels entry for group %q", g)
		}
	}
	if len(groups) != len(groupLabels) {
		log.Fatalf("gen: groups are %q", groups)
	}
	all := map[string]map[string]string{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.xml"))
	for _, path := range files {
		loc := strings.TrimSuffix(filepath.Base(path), ".xml")
		if loc == "en" || strings.HasPrefix(loc, "en-") {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		var v struct {
			Labels []struct {
				Type string `xml:"type,attr"`
				Alt  string `xml:"alt,attr"`
				Text string `xml:",chardata"`
			} `xml:"characterLabels>characterLabel"`
		}
		if err := xml.Unmarshal(b, &v); err != nil {
			log.Fatalf("gen: %s: %v", path, err)
		}
		m := map[string]string{}
		for _, l := range v.Labels {
			if t := clean(l.Text); l.Alt == "" && t != "" {
				m[l.Type] = t
			}
		}
		all[loc] = m
	}
	if len(files) < 700 || all["und"] == nil {
		log.Fatalf("gen: only %d CLDR XML files; run internal/cldr/fetch.sh", len(files))
	}
	// label returns loc's label from the nearest locale on its parent
	// chain. "↑↑↑" says that the parent's label was checked and fits, so
	// after one the label may come from the root ("smiley" in Dutch);
	// without one, a root label only means that nobody translated it.
	label := func(loc, typ string) (text string, own bool) {
		checked := false
		for l := loc; l != ""; l = locale.Parent(l) {
			switch t := all[l][typ]; {
			case t == "↑↑↑":
				checked = true
			case t != "" && (l != "und" || checked):
				return heading(loc, t), l != "und"
			}
		}
		return "", false
	}
	// row returns the tab-separated labels, or "" if none is a
	// translation.
	row := func(loc string) string {
		var out strings.Builder
		translated := false
		for _, g := range groups {
			out.WriteByte('\t')
			t, own := label(loc, groupLabels[g])
			out.WriteString(t)
			translated = translated || own
		}
		if !translated {
			return ""
		}
		return out.String()
	}
	locs := make([]string, 0, len(all))
	for loc := range all {
		locs = append(locs, loc)
	}
	slices.Sort(locs)
	var b bytes.Buffer
	for _, loc := range locs {
		if r := row(loc); r != "" && r != row(locale.Parent(loc)) {
			fmt.Fprintf(&b, "%s%s\n", loc, r)
		}
	}
	writeGz("data/groups.txt.gz", b.Bytes())
}

func main() {
	ucdDir := flag.String("ucd", "/tmp/ucd", "directory holding the Unicode data files")
	cldrDir := flag.String("cldr", "/tmp/cldr", "CLDR JSON directory (internal/cldr/fetch.sh)")
	gem := flag.String("gemoji", "/tmp/gemoji.json", "gemoji db/emoji.json")
	version := flag.String("version", "", "Unicode version of the files, such as 18.0.0 (required)")
	flag.Parse()
	if *version == "" {
		log.Fatal("gen: -version is required")
	}
	es := parseTest(filepath.Join(*ucdDir, "emoji-test.txt"), *version)
	linkVariants(es)
	gemoji(*gem, es)
	writeEmoji(es)
	writeGroups(filepath.Join(*cldrDir, "mainxml"), es)

	var src bytes.Buffer
	fmt.Fprintf(&src, "// Code generated by gen.go from Unicode %s and CLDR %s; DO NOT EDIT.\n\npackage emoji\n\n", *version, cldrVersion)
	src.WriteString("import \"git.radon.win/radon/radgo/radlib/internal/rtable\"\n\n")
	fmt.Fprintf(&src, "// UnicodeVersion is the Unicode (and emoji) version the data was built from.\nconst UnicodeVersion = %q\n\n", *version)
	fmt.Fprintf(&src, "// CLDRVersion is the CLDR version of the names, keywords and group names.\nconst CLDRVersion = %q\n\n", cldrVersion)
	src.WriteString("// propTable: bit 0 Emoji, 1 Emoji_Presentation, 2 Emoji_Modifier, 3 Emoji_Modifier_Base,\n// 4 Emoji_Component, 5 Extended_Pictographic.\n")
	src.WriteString(props(*ucdDir).GoString("propTable"))
	out, err := format.Source(src.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("tables.go", out, 0o644); err != nil {
		log.Fatal(err)
	}

	// Annotations: every locale with CLDR annotations, each holding only
	// what differs from its parent chain (after merging annotations over
	// annotationsDerived).
	find := map[string]*entry{}
	for _, e := range es {
		find[strings.ReplaceAll(e.seq, "\uFE0F", "")] = e
	}
	all := map[string]map[*entry]ann{}
	for _, sub := range []string{"annotationsDerived", "annotations"} {
		files, _ := filepath.Glob(filepath.Join(*cldrDir, sub, "*.json"))
		for _, path := range files {
			loc := strings.TrimSuffix(filepath.Base(path), ".json")
			m := all[loc]
			if m == nil {
				m = map[*entry]ann{}
				all[loc] = m
			}
			for k, v := range loadAnn(path, sub) {
				e := find[strings.ReplaceAll(k, "\uFE0F", "")]
				if e == nil {
					continue // not an emoji (CLDR annotates symbols too)
				}
				a := m[e]
				if len(v.TTS) > 0 {
					a.name = clean(v.TTS[0])
				}
				if len(v.Default) > 0 && !e.variant {
					a.kw = a.kw[:0:0]
					for _, w := range v.Default {
						if w = clean(w); w != "" && !slices.Contains(a.kw, w) {
							a.kw = append(a.kw, w)
						}
					}
				}
				m[e] = a
			}
		}
	}
	if len(all["en"]) < 3000 || len(all) < 100 {
		log.Fatalf("gen: CLDR annotations missing (%d en, %d locales); run internal/cldr/fetch.sh", len(all["en"]), len(all))
	}
	resolve := func(loc string, e *entry) ann {
		var r ann
		for l := loc; l != ""; l = locale.Parent(l) {
			a := all[l][e]
			if r.name == "" {
				r.name = a.name
			}
			if r.kw == nil {
				r.kw = a.kw
			}
		}
		return r
	}
	os.RemoveAll("annotations/data")
	os.MkdirAll("annotations/data", 0o755)
	var locs []string
	for loc := range all {
		if loc != "und" && loc != "root" {
			locs = append(locs, loc)
		}
	}
	slices.Sort(locs)
	for _, loc := range locs {
		var b bytes.Buffer
		n := 0
		for _, e := range es {
			a := all[loc][e]
			p := resolve(locale.Parent(loc), e)
			if a.name == p.name {
				a.name = ""
			}
			if slices.Equal(a.kw, p.kw) {
				a.kw = nil
			}
			if a.name == "" && a.kw == nil {
				continue
			}
			n++
			fmt.Fprintf(&b, "%s\t%s", e.seq, a.name)
			for _, k := range a.kw {
				fmt.Fprintf(&b, "\t%s", k)
			}
			b.WriteByte('\n')
		}
		if n == 0 {
			continue
		}
		data := append([]byte("@locale "+loc+"\n"), b.Bytes()...)
		path := filepath.Join("annotations", "data", loc+".txt.gz")
		if loc == "en" {
			path = "data/en.txt.gz"
		}
		writeGz(path, data)
	}
}
