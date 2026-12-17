//go:build ignore

// genmachines.go writes syllabic_tables.go from HarfBuzz's sources: the
// Ragel-generated syllable machines of the Indic, Khmer, Myanmar and USE
// shapers (hb-ot-shaper-*-machine.hh) and the Indic and USE category tables
// (hb-ot-shaper-indic-table.cc, hb-ot-shaper-use-table.hh).
//
//	go run genmachines.go -hb /path/to/harfbuzz/src
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var hbDir = flag.String("hb", "", "HarfBuzz src directory")

func read(name string) string {
	b, err := os.ReadFile(filepath.Join(*hbDir, name))
	if err != nil {
		log.Fatal(err)
	}
	// Drop #line directives.
	return regexp.MustCompile(`(?m)^#line .*\n`).ReplaceAllString(string(b), "")
}

func camel(s string) string {
	parts := strings.Split(s, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

func numbers(body string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(body, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		out = append(out, strings.TrimSuffix(f, "u"))
	}
	return out
}

var out bytes.Buffer

func pf(format string, args ...any) { fmt.Fprintf(&out, format, args...) }

func emitArray(name, typ string, vals []string) {
	pf("var %s = [...]%s{", name, typ)
	for i, v := range vals {
		if i%16 == 0 {
			pf("\n")
		}
		pf("%s,", v)
	}
	pf("\n}\n\n")
}

// machine emits one syllable machine. prefix is the Go prefix for its
// category constants.
func machine(name, prefix string) {
	src := read("hb-ot-shaper-" + name + "-machine.hh")
	m := name + "_syllable_machine"

	// Syllable types.
	em := regexp.MustCompile(`enum ` + name + `_syllable_type_t \{([^}]*)\}`).FindStringSubmatch(src)
	pf("const (\n")
	for i, f := range strings.FieldsFunc(em[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if i == 0 {
			pf("\t%s = iota\n", camel(f))
		} else {
			pf("\t%s\n", camel(f))
		}
	}
	pf(")\n\n")

	// Categories.
	type cat struct {
		name string
		val  string
	}
	var cats []cat
	for _, c := range regexp.MustCompile(`#define `+m+`_ex_(\w+) (\d+)u`).FindAllStringSubmatch(src, -1) {
		cats = append(cats, cat{c[1], c[2]})
	}
	pf("// %s syllable machine categories.\nconst (\n", name)
	for _, c := range cats {
		pf("\t%s%s = %s\n", prefix, c.name, c.val)
	}
	pf(")\n\n")

	// Tables.
	arrays := map[string][]string{}
	for _, a := range regexp.MustCompile(`static const [\w ]+ _`+m+`_(\w+)\[\] = \{([^}]*)\};`).FindAllStringSubmatch(src, -1) {
		arrays[a[1]] = numbers(a[2])
	}
	start := regexp.MustCompile(`static const int ` + m + `_start = (\d+);`).FindStringSubmatch(src)[1]
	fromAct := regexp.MustCompile(`switch \( _` + m + `_from_state_actions\[cs\] \) \{\s*case (\d+):\s*\{ts = p;\}`).FindStringSubmatch(src)[1]
	toAct := regexp.MustCompile(`switch \( _` + m + `_to_state_actions\[cs\] \) \{\s*case (\d+):\s*\{ts = 0;\}`).FindStringSubmatch(src)[1]
	g := camel(name) + "Machine"
	pf("var %s = &ragelMachine{\n", g)
	for _, f := range []struct{ c, g string }{
		{"trans_keys", "transKeys"}, {"key_spans", "keySpans"}, {"index_offsets", "indexOffsets"},
		{"indicies", "indicies"}, {"trans_targs", "transTargs"}, {"trans_actions", "transActions"},
		{"to_state_actions", "toStateActions"}, {"from_state_actions", "fromStateActions"}, {"eof_trans", "eofTrans"},
	} {
		vals, ok := arrays[f.c]
		if !ok {
			log.Fatalf("%s: no %s", name, f.c)
		}
		typ := "uint16"
		if f.c == "trans_keys" {
			typ = "uint8"
		}
		pf("\t%s: []%s{", f.g, typ)
		for i, v := range vals {
			if i%20 == 0 {
				pf("\n\t\t")
			}
			pf("%s,", v)
		}
		pf("\n\t},\n")
	}
	pf("\tstart: %s, tsAction: %s, ts0Action: %s,\n\taction: %sAction,\n}\n\n", start, fromAct, toAct, camel(name))

	// Actions.
	sw := regexp.MustCompile(`(?s)switch \( _` + m + `_trans_actions\[_trans\] \) \{(.*?)\n_again:`).FindStringSubmatch(src)[1]
	sw = strings.TrimSpace(sw)
	sw = strings.TrimSuffix(sw, "}") // the switch's own brace
	tok := regexp.MustCompile(`^(?:case (\d+):|switch\( act \) \{|te = p\+1;|te = p;|p--;|p = \(\(te\)\)-1;|found_syllable \((\w+)\);|found_joiner_run \((\w+)\);|buffer->scratch_flags \|= HB_BUFFER_SCRATCH_FLAG_HAS_BROKEN_SYLLABLE;|act = (\d+);|break;|\{|\})`)
	pf("func %sAction(s *ragelScan, a int) {\n\tswitch a {\n", camel(name))
	var stack []bool // true: a switch
	rest := sw
	for {
		rest = strings.TrimLeft(rest, " \t\n")
		if rest == "" {
			break
		}
		mm := tok.FindStringSubmatchIndex(rest)
		if mm == nil {
			log.Fatalf("%s: cannot translate %.60q", name, rest)
		}
		t := rest[:mm[1]]
		sub := func(i int) string {
			if mm[2*i] < 0 {
				return ""
			}
			return rest[mm[2*i]:mm[2*i+1]]
		}
		switch {
		case strings.HasPrefix(t, "case "):
			pf("\tcase %s:\n", sub(1))
		case strings.HasPrefix(t, "switch"):
			pf("\t\tswitch s.act {\n")
			stack = append(stack, true)
		case t == "te = p+1;":
			pf("\t\ts.te = s.p + 1\n")
		case t == "te = p;":
			pf("\t\ts.te = s.p\n")
		case t == "p--;":
			pf("\t\ts.p--\n")
		case strings.HasPrefix(t, "p = "):
			pf("\t\ts.p = s.te - 1\n")
		case strings.HasPrefix(t, "found_syllable"):
			pf("\t\ts.found(%s)\n", camel(sub(2)))
		case strings.HasPrefix(t, "found_joiner_run"):
			pf("\t\ts.joinerRun(%s)\n", camel(sub(3)))
		case strings.HasPrefix(t, "buffer->"):
			pf("\t\ts.broken = true\n")
		case strings.HasPrefix(t, "act = "):
			pf("\t\ts.act = %s\n", sub(4))
		case t == "break;":
		case t == "{":
			stack = append(stack, false)
		case t == "}":
			if len(stack) == 0 {
				log.Fatalf("%s: unbalanced braces", name)
			}
			if stack[len(stack)-1] {
				pf("\t\t}\n")
			}
			stack = stack[:len(stack)-1]
		}
		rest = rest[mm[1]:]
	}
	if len(stack) != 0 {
		log.Fatalf("%s: unbalanced braces", name)
	}
	pf("\t}\n}\n\n")
}

// cExpr turns a packtab lookup expression into Go: unsigned suffixes go,
// casts go, and array reads are widened to uint.
func cExpr(e string) string {
	e = regexp.MustCompile(`\b(\d+)u\b`).ReplaceAllString(e, "$1")
	e = strings.ReplaceAll(e, "(uint8_t)", "")
	var b strings.Builder
	var stack []bool
	for i := 0; i < len(e); i++ {
		c := e[i]
		if isIdentStart(c) {
			j := i
			for j < len(e) && isIdent(e[j]) {
				j++
			}
			id := e[i:j]
			if j < len(e) && e[j] == '[' {
				b.WriteString("uint(" + id + "[")
				stack = append(stack, true)
				i = j
				continue
			}
			b.WriteString(id)
			i = j - 1
			continue
		}
		switch c {
		case '[':
			stack = append(stack, false)
			b.WriteByte(c)
		case ']':
			b.WriteByte(c)
			if stack[len(stack)-1] {
				b.WriteByte(')')
			}
			stack = stack[:len(stack)-1]
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isIdentStart(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isIdent(c byte) bool      { return isIdentStart(c) || c >= '0' && c <= '9' }

func indicTable() {
	src := read("hb-ot-shaper-indic-table.cc")
	ot := map[string]string{} // OT_X -> Go constant
	for _, d := range regexp.MustCompile(`#define OT_(\w+) ([IKM])_Cat\((\w+)\)`).FindAllStringSubmatch(src, -1) {
		ot[d[1]] = map[string]string{"I": "ic", "K": "kc", "M": "mc"}[d[2]] + d[3]
	}
	// static_assert'd aliases: Myanmar VAbv etc. equal Khmer's.
	short := map[string]string{}
	for _, d := range regexp.MustCompile(`#define _OT_(\w+)\s+OT_(\w+)`).FindAllStringSubmatch(src, -1) {
		g, ok := ot[d[2]]
		if !ok {
			log.Fatalf("indic table: unknown OT_%s", d[2])
		}
		short[d[1]] = g
	}
	pos := map[string]string{}
	for _, d := range regexp.MustCompile(`#define _POS_(\w+)\s+POS_(\w+)`).FindAllStringSubmatch(src, -1) {
		pos[d[1]] = "pos" + camel(strings.ToLower("x_" + d[2]))[1:]
	}
	vals := regexp.MustCompile(`(?s)_hb_indic_values\[\d+\]=\s*\{(.*?)\};`).FindStringSubmatch(src)[1]
	var gv []string
	for _, v := range regexp.MustCompile(`_\((\w+),(\w+)\)`).FindAllStringSubmatch(vals, -1) {
		c, ok1 := short[v[1]]
		p, ok2 := pos[v[2]]
		if !ok1 || !ok2 {
			log.Fatalf("indic table: unknown %v", v)
		}
		gv = append(gv, fmt.Sprintf("%s | %s<<8", c, p))
	}
	pf("var hbIndicValues = [...]uint16{\n")
	for _, v := range gv {
		pf("\t%s,\n", v)
	}
	pf("}\n\n")
	u8 := regexp.MustCompile(`(?s)_hb_indic_u8\[\d+\]=\s*\{(.*?)\};`).FindStringSubmatch(src)[1]
	emitArray("_hb_indic_u8", "uint8", numbers(u8))
	fn := regexp.MustCompile(`return u<(\d+)u \? \(uint8_t\)\((.*)\) : (\d+);`).FindStringSubmatch(src)
	pf("// indicCategories returns a character's Indic category | position<<8.\n")
	pf("func indicCategories(r rune) uint16 {\n\tu := uint(r)\n\tif u < %s {\n\t\treturn hbIndicValues[%s]\n\t}\n\treturn hbIndicValues[%s]\n}\n\n", fn[1], cExpr(fn[2]), fn[3])
}

func useTable() {
	src := read("hb-ot-shaper-use-table.hh")
	// Only the speed-optimized tables (before #else).
	src = src[:strings.Index(src, "#else")]
	for _, n := range []string{"hb_use_u8", "hb_use_u16"} {
		body := regexp.MustCompile(`(?s)` + n + `\[\d+\]=\s*\{(.*?)\};`).FindStringSubmatch(src)[1]
		typ := "uint8"
		if strings.HasSuffix(n, "16") {
			typ = "uint16"
		}
		vals := numbers(body)
		for i, v := range vals {
			if v != "" && !(v[0] >= '0' && v[0] <= '9') {
				vals[i] = "uc" + v
			}
		}
		emitArray(n, typ, vals)
	}
	fn := regexp.MustCompile(`return u<(\d+)u \? \(uint8_t\)\((.*)\) : (\w+);`).FindStringSubmatch(src)
	pf("// useCategory returns a character's USE category.\n")
	pf("func useCategory(r rune) uint8 {\n\tu := uint(r)\n\tif u < %s {\n\t\treturn uint8(%s)\n\t}\n\treturn uc%s\n}\n\n", fn[1], cExpr(fn[2]), fn[3])
}

// vowelConstraints turns the generated switch statements (and the single
// if of a script with one rule) of hb-ot-shaper-vowel-constraints.cc into
// data.
func vowelConstraints() {
	src := read("hb-ot-shaper-vowel-constraints.cc")
	iso := map[string]string{
		"DEVANAGARI": "Deva", "BENGALI": "Beng", "GURMUKHI": "Guru", "GUJARATI": "Gujr",
		"ORIYA": "Orya", "TAMIL": "Taml", "TELUGU": "Telu", "KANNADA": "Knda",
		"MALAYALAM": "Mlym", "SINHALA": "Sinh", "BRAHMI": "Brah", "KHOJKI": "Khoj",
		"KHUDAWADI": "Sind", "TIRHUTA": "Tirh", "MODI": "Modi", "TAKRI": "Takr",
	}
	blocks := regexp.MustCompile(`\n    case HB_SCRIPT_(\w+):`).Split(src, -1)
	names := regexp.MustCompile(`\n    case HB_SCRIPT_(\w+):`).FindAllStringSubmatch(src, -1)
	hex := regexp.MustCompile(`0x([0-9A-F]+)u`)
	first := regexp.MustCompile(`\n\t  ((?:case 0x[0-9A-F]+u: ?)+)`)
	single := regexp.MustCompile(`\n\tif \(0x([0-9A-F]+)u == _vowel_constraint_glyph \(buffer, 0\) &&\s*0x([0-9A-F]+)u == _vowel_constraint_glyph \(buffer, 1\)\)`)
	pf("// vowelConstraints lists, per script, vowel sequences that look like\n")
	pf("// another vowel and get a dotted circle between them.\n")
	pf("var vowelConstraints = map[string]map[rune]vowelConstraint{\n")
	for i, n := range names {
		code, ok := iso[n[1]]
		if !ok {
			log.Fatalf("vowel constraints: unknown script %s", n[1])
		}
		block := blocks[i+1]
		block = block[:strings.Index(block, "\n      break;\n")]
		pf("\t%q: {\n", code)
		heads := first.FindAllStringSubmatchIndex(block, -1)
		if len(heads) == 0 {
			// A script with a single rule has no switch, only
			// "if (A == glyph (buffer, 0) && B == glyph (buffer, 1))"
			// (Tamil, #352).
			m := single.FindStringSubmatch(block)
			if m == nil {
				log.Fatalf("vowel constraints: no rule found for %s", n[1])
			}
			pf("\t\t0x%s: {second: []rune{0x%s}},\n", m[1], m[2])
		}
		for j, h := range heads {
			end := len(block)
			if j+1 < len(heads) {
				end = heads[j+1][0]
			}
			chunk := block[h[1]:end]
			vals := hex.FindAllStringSubmatch(chunk, -1)
			for _, f := range hex.FindAllStringSubmatch(block[h[2]:h[3]], -1) {
				if strings.Contains(chunk, "buffer, 2)") {
					if len(vals) != 2 {
						log.Fatalf("vowel constraints: odd three-glyph case %q", chunk)
					}
					pf("\t\t0x%s: {second: []rune{0x%s}, third: 0x%s},\n", f[1], vals[0][1], vals[1][1])
					continue
				}
				pf("\t\t0x%s: {second: []rune{", f[1])
				for _, v := range vals {
					pf("0x%s, ", v[1])
				}
				pf("}},\n")
			}
		}
		pf("\t},\n")
	}
	pf("}\n\n")
}

func main() {
	flag.Parse()
	if *hbDir == "" {
		log.Fatal("need -hb")
	}
	pf("// Code generated by genmachines.go from HarfBuzz's sources; DO NOT EDIT.\n\npackage shape\n\n")
	machine("indic", "ic")
	machine("khmer", "kc")
	machine("myanmar", "mc")
	machine("use", "uc")
	indicTable()
	useTable()
	vowelConstraints()
	src, err := format.Source(out.Bytes())
	if err != nil {
		os.WriteFile("syllabic_tables.go", out.Bytes(), 0o644)
		log.Fatal(err)
	}
	if err := os.WriteFile("syllabic_tables.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}
