//go:build ignore

// gen.go writes data/root.txt.gz from the CLDR root collation table
// (FractionalUCA.txt, the table ICU builds its root collator from) and
// data/rules.txt.gz from ICU's collation tailorings (icu4c/source/data/coll,
// which ICU converts from CLDR's common/collation):
//
//	./fetch.sh /tmp/uca && go run gen.go -uca /tmp/uca
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

func main() {
	dir := flag.String("uca", "/tmp/uca", "directory with FractionalUCA.txt and icucoll/")
	flag.Parse()
	genRoot(filepath.Join(*dir, "FractionalUCA.txt"))
	genRules(filepath.Join(*dir, "icucoll"))
}

func hexRunes(s string) []rune {
	var rs []rune
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			log.Fatalf("bad code point %q", f)
		}
		rs = append(rs, rune(v))
	}
	return rs
}

func hexStr(rs []rune) string {
	var b strings.Builder
	for i, r := range rs {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%X", r)
	}
	return b.String()
}

// weightBytes parses "2B" or "FB B6" into left-aligned bytes.
func weightBytes(s string) (uint32, int) {
	var w uint32
	n := 0
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseUint(f, 16, 8)
		if err != nil {
			log.Fatalf("bad weight %q", s)
		}
		w |= uint32(v) << uint(24-8*n)
		n++
	}
	return w, n
}

var ceRE = regexp.MustCompile(`\[([^\]]*)\]`)

// parseCEs returns the CEs of a mapping as hex strings. "[U+4E00, 10]"
// (an implicit Han primary with a tertiary weight) becomes
// "U4E00/5001000" (secondary<<16 | tertiary), resolved when the table is
// loaded.
func parseCEs(s string) []string {
	var ces []string
	for _, m := range ceRE.FindAllStringSubmatch(s, -1) {
		if strings.HasPrefix(m[1], "U+") {
			parts := strings.Split(m[1], ",")
			// "[U+4E00]", "[U+4E00, <tertiary>]" or
			// "[U+4E00, <secondary>, <tertiary>]".
			sw, tw := uint32(0x05000000), uint32(0x05000000)
			switch len(parts) {
			case 2:
				tw, _ = weightBytes(parts[1])
			case 3:
				sw, _ = weightBytes(parts[1])
				tw, _ = weightBytes(parts[2])
			}
			ces = append(ces, fmt.Sprintf("U%s/%X", strings.TrimSpace(strings.TrimPrefix(parts[0], "U+")), sw>>16<<16|tw>>16))
			continue
		}
		parts := strings.Split(m[1], ",")
		if len(parts) != 3 {
			log.Fatalf("bad CE %q", m[0])
		}
		p, _ := weightBytes(parts[0])
		sw, _ := weightBytes(parts[1])
		tw, _ := weightBytes(parts[2])
		// ICU runtime lead bytes: trailing weights use FF, and the
		// unassigned-implicit boundary uses FE.
		switch p >> 24 {
		case 0xEF:
			p = 0xFF000000 | (p & 0xFFFFFF)
		case 0xE4:
			p = 0xFE040200
		}
		ces = append(ces, fmt.Sprintf("%X", uint64(p)<<32|uint64(sw>>16)<<16|uint64(tw>>16)))
	}
	return ces
}

func genRoot(path string) {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	var hanRanges [][2]rune
	compress := map[int]bool{}
	type group struct {
		start  uint32
		script string
		name   string
	}
	var groups []group
	var digits []string
	scriptOf := map[rune]string{}
	type entry struct{ key, ces string }
	var entries []entry
	nfd := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "[Unified_Ideograph "):
			continue
		case strings.HasPrefix(line, "[radical ") && line != "[radical end]":
			// ICU's root data (ucadata-unihan) orders implicit Han
			// primaries by radical and stroke, from these lines.
			chars := []rune(line[strings.IndexByte(line, ':')+1 : strings.LastIndexByte(line, ']')])
			for i := 0; i < len(chars); i++ {
				lo, hi := chars[i], chars[i]
				if i+2 < len(chars) && chars[i+1] == '-' {
					hi = chars[i+2]
					i += 2
				}
				if n := len(hanRanges); n > 0 && hanRanges[n-1][1]+1 == lo {
					hanRanges[n-1][1] = hi
				} else {
					hanRanges = append(hanRanges, [2]rune{lo, hi})
				}
			}
			continue
		case strings.HasPrefix(line, "[top_byte"):
			fs := strings.Fields(strings.Trim(strings.SplitN(line, "#", 2)[0], "[] "))
			b, _ := strconv.ParseUint(fs[1], 16, 8)
			if fs[len(fs)-1] == "COMPRESS" {
				compress[int(b)] = true
			}
			continue
		case line == "" || line[0] == '#' || line[0] == '[':
			continue
		}
		semi := strings.Index(line, ";")
		if semi < 0 {
			continue
		}
		keyPart := line[:semi]
		rest := line[semi+1:]
		comment := ""
		if h := strings.Index(rest, "#"); h >= 0 {
			comment = rest[h+1:]
			rest = rest[:h]
		}
		var prefix, str []rune
		if bar := strings.Index(keyPart, "|"); bar >= 0 {
			prefix = hexRunes(keyPart[:bar])
			str = hexRunes(keyPart[bar+1:])
		} else {
			str = hexRunes(keyPart)
		}
		ces := parseCEs(rest)
		if len(str) == 1 && len(prefix) == 0 {
			fs := strings.Fields(comment)
			if len(fs) > 0 && len(fs[0]) == 4 {
				scriptOf[str[0]] = fs[0]
			}
			if len(fs) > 1 && fs[1] == "Nd" {
				// Decimal digits: the root table gives digit d the lead
				// byte 0x12+2d.
				lead, _ := strconv.ParseUint(ces[0][:len(ces[0])-14], 16, 8)
				if lead < 0x12 || lead > 0x24 || lead%2 != 0 {
					log.Fatalf("digit %X has primary %s", str[0], ces[0])
				}
				digits = append(digits, fmt.Sprintf("%X:%d", str[0], (lead-0x12)/2))
			}
		}
		if str[0] == 0xFDD1 && len(str) == 2 && strings.Contains(comment, "first primary") {
			name := strings.TrimSpace(comment)
			name = name[:strings.Index(name, " first primary")]
			ce0, _ := strconv.ParseUint(ces[0], 16, 64)
			groups = append(groups, group{start: uint32(ce0 >> 48), name: name, script: fmt.Sprintf("%X", str[1])})
		}
		// The collator always works on NFD text, so mappings for strings
		// that are not in NFD can never match.
		// "FDD0 xxxx" entries only carry weights for the root elements
		// table (ICU's root has no FDD0 contractions; FDD1 ones are real).
		if norm.NFD.String(string(str)) != string(str) || norm.NFD.String(string(prefix)) != string(prefix) || str[0] == 0xFDD0 {
			nfd++
			// Keep their CEs for the root elements table.
			entries = append(entries, entry{"-", strings.Join(ces, " ")})
			continue
		}
		entries = append(entries, entry{hexStr(prefix) + "|" + hexStr(str), strings.Join(ces, " ")})
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	var han []string
	for _, r := range hanRanges {
		if r[0] == r[1] {
			han = append(han, fmt.Sprintf("%X", r[0]))
		} else {
			han = append(han, fmt.Sprintf("%X..%X", r[0], r[1]))
		}
	}
	fmt.Fprintf(&out, "H\t%s\n", strings.Join(han, " "))
	var cb []string
	for b := range compress {
		cb = append(cb, fmt.Sprintf("%X", b))
	}
	sort.Strings(cb)
	fmt.Fprintf(&out, "C\t%s\n", strings.Join(cb, " "))
	fmt.Fprintf(&out, "N\t%s\n", strings.Join(digits, " "))
	special := map[string]string{"SPACE": "space", "PUNCTUATION": "punct", "SYMBOL": "symbol", "CURRENCY": "currency", "DIGIT": "digit",
		"REORDER_RESERVED_BEFORE_LATIN": "reserved", "REORDER_RESERVED_AFTER_LATIN": "reserved", "unassigned": "unassigned"}
	for _, g := range groups {
		code := special[g.name]
		if code == "" {
			cp, _ := strconv.ParseUint(g.script, 16, 32)
			code = scriptOf[rune(cp)]
			if code == "" {
				// Characters whose CEs are computed rather than listed.
				code = map[string]string{"HANGUL": "Hang", "HAN": "Hani"}[g.name]
			}
			if code == "" {
				log.Fatalf("no script for group %s (%s)", g.name, g.script)
			}
		}
		fmt.Fprintf(&out, "G\t%04X\t%s\n", g.start, code)
	}
	for _, e := range entries {
		fmt.Fprintf(&out, "%s\t%s\n", e.key, e.ces)
	}
	write("data/root.txt.gz", out.Bytes())
	log.Printf("root: %d entries (%d non-NFD or FDD0 kept for root elements only), %d groups", len(entries), nfd, len(groups))
}

// genRules converts ICU resource bundle text (coll/*.txt) into lines
//
//	A <locale> <alias target>
//	P <locale> <explicit parent>
//	T <locale>                       (the bundle has a collations table)
//	D <locale> <default type>
//	R <locale> <type> <rules with \n, \t and \\ escaped>
//	L <locale>                       (a bundle that exists)
func genRules(dir string) {
	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(files) == 0 {
		log.Fatalf("no ICU collation files in %s", dir)
	}
	sort.Strings(files)
	var out bytes.Buffer
	for _, path := range files {
		loc := strings.TrimSuffix(filepath.Base(path), ".txt")
		src, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		root := parseBundle(string(src))
		body, ok := root[loc].(map[string]any)
		if !ok {
			log.Fatalf("%s: no table %q", path, loc)
		}
		if a, ok := body["%%ALIAS"].(string); ok {
			fmt.Fprintf(&out, "A\t%s\t%s\n", loc, a)
			continue
		}
		if p, ok := body["%%Parent"].(string); ok {
			fmt.Fprintf(&out, "P\t%s\t%s\n", loc, p)
		}
		colls, _ := body["collations"].(map[string]any)
		if colls != nil {
			fmt.Fprintf(&out, "T\t%s\n", loc) // has a collations table
		}
		if d, ok := colls["default"].(string); ok {
			fmt.Fprintf(&out, "D\t%s\t%s\n", loc, d)
		}
		var types []string
		for t := range colls {
			if t != "default" {
				types = append(types, t)
			}
		}
		sort.Strings(types)
		for _, t := range types {
			tab, ok := colls[t].(map[string]any)
			if !ok {
				continue
			}
			seq, _ := tab["Sequence"].(string)
			r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`).Replace(seq)
			fmt.Fprintf(&out, "R\t%s\t%s\t%s\n", loc, t, r)
		}
		fmt.Fprintf(&out, "L\t%s\n", loc)
	}
	write("data/rules.txt.gz", out.Bytes())
	log.Printf("rules: %d files", len(files))
}

// parseBundle parses the subset of ICU resource bundle syntax used by the
// collation files: nested tables, strings (adjacent strings concatenate),
// and keys with :process(...) annotations, which are skipped.
func parseBundle(src string) map[string]any {
	p := &bundleParser{s: src}
	out := map[string]any{}
	p.table(out)
	return out
}

type bundleParser struct {
	s string
	i int
}

func (p *bundleParser) skip() {
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case strings.HasPrefix(p.s[p.i:], "\xef\xbb\xbf"):
			p.i += 3
		case strings.HasPrefix(p.s[p.i:], "/*"):
			end := strings.Index(p.s[p.i:], "*/")
			p.i += end + 2
		case strings.HasPrefix(p.s[p.i:], "//"):
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		default:
			return
		}
	}
}

func (p *bundleParser) table(out map[string]any) {
	for {
		p.skip()
		if p.i >= len(p.s) || p.s[p.i] == '}' {
			p.i++
			return
		}
		var key string
		if p.s[p.i] == '"' {
			var kb strings.Builder
			p.str(&kb)
			key = kb.String()
		} else {
			start := p.i
			for p.i < len(p.s) && p.s[p.i] != '{' && p.s[p.i] != ' ' && p.s[p.i] != '\n' {
				p.i++
			}
			key = p.s[start:p.i]
		}
		if c := strings.Index(key, ":"); c >= 0 {
			key = key[:c]
		}
		p.skip()
		if p.s[p.i] != '{' {
			log.Fatalf("expected { after %q", key)
		}
		p.i++
		p.skip()
		isString := false
		if p.s[p.i] == '"' {
			save := p.i
			var tmp strings.Builder
			p.str(&tmp)
			p.skip()
			isString = p.s[p.i] != '{'
			p.i = save
		}
		if isString {
			var b strings.Builder
			for {
				p.skip()
				if p.s[p.i] != '"' {
					break
				}
				p.str(&b)
			}
			p.skip()
			if p.s[p.i] != '}' {
				log.Fatalf("expected } after string for %q", key)
			}
			p.i++
			out[key] = b.String()
			continue
		}
		sub := map[string]any{}
		p.table(sub)
		out[key] = sub
	}
}

func (p *bundleParser) str(b *strings.Builder) {
	p.i++ // opening quote
	for p.s[p.i] != '"' {
		c := p.s[p.i]
		if c == '\\' {
			p.i++
			switch p.s[p.i] {
			case 'u':
				v, err := strconv.ParseUint(p.s[p.i+1:p.i+5], 16, 32)
				if err != nil {
					log.Fatal(err)
				}
				b.WriteRune(rune(v))
				p.i += 5
			case 'U':
				v, err := strconv.ParseUint(p.s[p.i+1:p.i+9], 16, 32)
				if err != nil {
					log.Fatal(err)
				}
				b.WriteRune(rune(v))
				p.i += 9
			case 'n':
				b.WriteByte('\n')
				p.i++
			case 't':
				b.WriteByte('\t')
				p.i++
			default:
				b.WriteByte(p.s[p.i])
				p.i++
			}
			continue
		}
		b.WriteByte(c)
		p.i++
	}
	p.i++
}

func write(path string, data []byte) {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(data)
	zw.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%s: %d bytes", path, buf.Len())
}
