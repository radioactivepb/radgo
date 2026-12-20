//go:build ignore

// gen.go writes tables.go: Unicode property sets for \p{...} and the case
// mappings RegExp uses, from the Unicode Character Database.
//
//	../../internal/ucd/fetch.sh /tmp/ucd 18.0.0
//	go run gen.go -ucd /tmp/ucd -version 18.0.0
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/rtable"
	"git.radon.win/radon/radgo/radlib/internal/ucd"
)

// Binary properties ECMAScript supports (table-binary-unicode-properties).
var binary = []string{
	"ASCII", "ASCII_Hex_Digit", "Alphabetic", "Any", "Assigned", "Bidi_Control", "Bidi_Mirrored",
	"Case_Ignorable", "Cased", "Changes_When_Casefolded", "Changes_When_Casemapped",
	"Changes_When_Lowercased", "Changes_When_NFKC_Casefolded", "Changes_When_Titlecased",
	"Changes_When_Uppercased", "Dash", "Default_Ignorable_Code_Point", "Deprecated", "Diacritic",
	"Emoji", "Emoji_Component", "Emoji_Modifier", "Emoji_Modifier_Base", "Emoji_Presentation",
	"Extended_Pictographic", "Extender", "Grapheme_Base", "Grapheme_Extend", "Hex_Digit",
	"IDS_Binary_Operator", "IDS_Trinary_Operator", "ID_Continue", "ID_Start", "Ideographic",
	"Join_Control", "Logical_Order_Exception", "Lowercase", "Math", "Noncharacter_Code_Point",
	"Pattern_Syntax", "Pattern_White_Space", "Quotation_Mark", "Radical", "Regional_Indicator",
	"Sentence_Terminal", "Soft_Dotted", "Terminal_Punctuation", "Unified_Ideograph", "Uppercase",
	"Variation_Selector", "White_Space", "XID_Continue", "XID_Start",
}

type set map[rune]bool

func (s set) addRange(lo, hi rune) {
	for r := lo; r <= hi; r++ {
		s[r] = true
	}
}

func ranges(s set) [][2]rune {
	var rs []rune
	for r := range s {
		rs = append(rs, r)
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i] < rs[j] })
	var out [][2]rune
	for _, r := range rs {
		if n := len(out); n > 0 && out[n-1][1] == r-1 {
			out[n-1][1] = r
		} else {
			out = append(out, [2]rune{r, r})
		}
	}
	return out
}

func main() {
	dir := flag.String("ucd", "/tmp/ucd", "directory holding the UCD files")
	version := flag.String("version", "", "Unicode version of the files, such as 18.0.0 (required)")
	flag.Parse()
	if *version == "" {
		log.Fatal("gen: -version is required")
	}
	p := func(n string) string { return filepath.Join(*dir, n) }

	props := map[string]set{} // canonical key -> set
	get := func(k string) set {
		if props[k] == nil {
			props[k] = set{}
		}
		return props[k]
	}
	wanted := map[string]bool{}
	for _, b := range binary {
		wanted[b] = true
	}
	for _, f := range []string{"PropList.txt", "DerivedCoreProperties.txt", "emoji-data.txt",
		"DerivedBinaryProperties.txt", "DerivedNormalizationProps.txt"} {
		for _, l := range ucd.Must(ucd.Parse(p(f))) {
			if name := l.Fields[0]; wanted[name] && len(l.Fields) == 1 {
				get("bin="+name).addRange(l.Lo, l.Hi)
			}
		}
	}
	get("bin=Any").addRange(0, 0x10FFFF)
	get("bin=ASCII").addRange(0, 0x7F)
	gc := map[rune]string{}
	for _, l := range ucd.Must(ucd.Parse(p("DerivedGeneralCategory.txt"))) {
		for r := l.Lo; r <= l.Hi; r++ {
			gc[r] = l.Fields[0]
		}
	}
	groups := map[string][]string{
		"L": {"Lu", "Ll", "Lt", "Lm", "Lo"}, "LC": {"Lu", "Ll", "Lt"}, "M": {"Mn", "Mc", "Me"},
		"N": {"Nd", "Nl", "No"}, "P": {"Pc", "Pd", "Ps", "Pe", "Pi", "Pf", "Po"},
		"S": {"Sm", "Sc", "Sk", "So"}, "Z": {"Zs", "Zl", "Zp"}, "C": {"Cc", "Cf", "Cs", "Co", "Cn"},
	}
	for r := rune(0); r <= 0x10FFFF; r++ {
		c, ok := gc[r]
		if !ok {
			c = "Cn"
		}
		get("gc=" + c)[r] = true
		for g, members := range groups {
			for _, m := range members {
				if m == c {
					get("gc=" + g)[r] = true
				}
			}
		}
		if c != "Cn" {
			get("bin=Assigned")[r] = true
		}
	}
	sc := map[rune]string{}
	for _, l := range ucd.Must(ucd.Parse(p("Scripts.txt"))) {
		for r := l.Lo; r <= l.Hi; r++ {
			sc[r] = l.Fields[0] // long name
		}
	}

	// Aliases.
	gcAlias := map[string]string{}  // any name -> short gc
	scAlias := map[string]string{}  // any name -> short sc
	binAlias := map[string]string{} // any name -> long binary name
	scLongToShort := map[string]string{}
	f, err := os.Open(p("PropertyValueAliases.txt"))
	if err != nil {
		panic(err)
	}
	sc2 := bufio.NewScanner(f)
	for sc2.Scan() {
		line := sc2.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fs := strings.Split(line, ";")
		for i := range fs {
			fs[i] = strings.TrimSpace(fs[i])
		}
		if len(fs) < 3 {
			continue
		}
		switch fs[0] {
		case "gc":
			for _, a := range fs[1:] {
				gcAlias[a] = fs[1]
			}
		case "sc":
			scLongToShort[fs[2]] = fs[1]
			for _, a := range fs[1:] {
				scAlias[a] = fs[1]
			}
		}
	}
	f.Close()
	f, err = os.Open(p("PropertyAliases.txt"))
	if err != nil {
		panic(err)
	}
	sc3 := bufio.NewScanner(f)
	for sc3.Scan() {
		line := sc3.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fs := strings.Split(line, ";")
		for i := range fs {
			fs[i] = strings.TrimSpace(fs[i])
		}
		if len(fs) < 2 {
			continue
		}
		if wanted[fs[1]] {
			for _, a := range fs {
				binAlias[a] = fs[1]
			}
		}
	}
	f.Close()
	for _, b := range binary {
		binAlias[b] = b
	}
	binAlias["space"] = "White_Space"
	for r, long := range sc {
		get("sc=" + scLongToShort[long])[r] = true
	}
	// Script_Extensions defaults to Script.
	scx := map[rune][]string{}
	for _, l := range ucd.Must(ucd.Parse(p("ScriptExtensions.txt"))) {
		for r := l.Lo; r <= l.Hi; r++ {
			scx[r] = strings.Fields(l.Fields[0])
		}
	}
	for r := rune(0); r <= 0x10FFFF; r++ {
		if xs, ok := scx[r]; ok {
			for _, x := range xs {
				get("scx=" + x)[r] = true
			}
			continue
		}
		long, ok := sc[r]
		if !ok {
			long = "Unknown"
		}
		get("scx=" + scLongToShort[long])[r] = true
	}
	for long := range scLongToShort {
		get("sc=" + scLongToShort[long])
	}
	for r := rune(0); r <= 0x10FFFF; r++ {
		if _, ok := sc[r]; !ok {
			get("sc=Zzzz")[r] = true
		}
	}

	// Pack ranges.
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var data bytes.Buffer
	var idx bytes.Buffer
	for _, k := range keys {
		rs := ranges(props[k])
		fmt.Fprintf(&idx, "\t%q: {%d, %d},\n", k, data.Len()/6, len(rs))
		for _, r := range rs {
			for _, v := range r {
				data.WriteByte(byte(v >> 16))
				data.WriteByte(byte(v >> 8))
				data.WriteByte(byte(v))
			}
		}
	}

	// Case mappings. Simple case folding (C and S) for Unicode mode.
	var foldPairs [][2]rune
	for _, l := range ucd.Must(ucd.Parse(p("CaseFolding.txt"))) {
		if l.Fields[0] == "C" || l.Fields[0] == "S" {
			to := ucd.Must(ucd.ParseCodePoints(l.Fields[1]))[0]
			foldPairs = append(foldPairs, [2]rune{l.Lo, to})
		}
	}
	// Non-Unicode Canonicalize: toUppercase when it is one code unit, not
	// mapping non-ASCII to ASCII.
	multiUpper := map[rune]bool{}
	for _, l := range ucd.Must(ucd.Parse(p("SpecialCasing.txt"))) {
		if len(l.Fields) >= 4 && strings.TrimSpace(l.Fields[3]) != "" {
			continue // conditional mapping
		}
		if len(strings.Fields(l.Fields[2])) != 1 {
			multiUpper[l.Lo] = true
		}
	}
	var upperPairs [][2]rune
	for _, d := range ucd.Must(ucd.ParseUnicodeData(p("UnicodeData.txt"))) {
		if d.Lo > 0xFFFF || d.Upper < 0 || multiUpper[d.Lo] || d.Upper > 0xFFFF {
			continue
		}
		if d.Lo >= 128 && d.Upper < 128 {
			continue
		}
		upperPairs = append(upperPairs, [2]rune{d.Lo, d.Upper})
	}
	enc := func(ps [][2]rune) string {
		sort.Slice(ps, func(i, j int) bool { return ps[i][0] < ps[j][0] })
		var b bytes.Buffer
		for _, pr := range ps {
			for _, v := range pr {
				b.WriteByte(byte(v >> 16))
				b.WriteByte(byte(v >> 8))
				b.WriteByte(byte(v))
			}
		}
		return b.String()
	}
	writeMap := func(out *bytes.Buffer, name string, m map[string]string) {
		ks := make([]string, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		fmt.Fprintf(out, "var %s = map[string]string{\n", name)
		for _, k := range ks {
			fmt.Fprintf(out, "\t%q: %q,\n", k, m[k])
		}
		out.WriteString("}\n\n")
	}

	// Properties of strings (UTS #51 ED-27 and its parts).
	strProps := map[string]set{}
	strSeqs := map[string][]string{}
	for _, f := range []string{"emoji-sequences.txt", "emoji-zwj-sequences.txt"} {
		raw, err := os.ReadFile(p(f))
		if err != nil {
			panic(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if i := strings.IndexByte(line, '#'); i >= 0 {
				line = line[:i]
			}
			fs := strings.Split(line, ";")
			if len(fs) < 2 {
				continue
			}
			cps, typ := strings.TrimSpace(fs[0]), strings.TrimSpace(fs[1])
			for _, name := range []string{typ} { // RGI_Emoji is their union, built at run time
				if strProps[name] == nil {
					strProps[name] = set{}
				}
				if lo, hi, ok := strings.Cut(cps, ".."); ok {
					a, _ := strconv.ParseUint(lo, 16, 32)
					b, _ := strconv.ParseUint(hi, 16, 32)
					strProps[name].addRange(rune(a), rune(b))
					continue
				}
				var seq []rune
				for _, h := range strings.Fields(cps) {
					v, _ := strconv.ParseUint(h, 16, 32)
					seq = append(seq, rune(v))
				}
				if len(seq) == 1 {
					strProps[name][seq[0]] = true
				} else {
					strSeqs[name] = append(strSeqs[name], string(seq))
				}
			}
		}
	}
	strNames := make([]string, 0, len(strProps))
	for n := range strProps {
		strNames = append(strNames, n)
	}
	sort.Strings(strNames)
	var strIdx bytes.Buffer
	var strData strings.Builder
	for _, n := range strNames {
		rs := ranges(strProps[n])
		fmt.Fprintf(&idx, "\t%q: {%d, %d},\n", "str="+n, data.Len()/6, len(rs))
		for _, r := range rs {
			for _, v := range r {
				data.WriteByte(byte(v >> 16))
				data.WriteByte(byte(v >> 8))
				data.WriteByte(byte(v))
			}
		}
		seqs := strSeqs[n]
		sort.Strings(seqs)
		start := strData.Len()
		strData.WriteString(strings.Join(seqs, "\n"))
		fmt.Fprintf(&strIdx, "\t%q: {%d, %d},\n", n, start, strData.Len())
	}

	var out bytes.Buffer
	fmt.Fprintf(&out, "// Code generated by gen.go from Unicode %s; DO NOT EDIT.\n\npackage regex\n\n", *version)
	fmt.Fprintf(&out, "// UnicodeVersion is the Unicode version of the property and case data.\nconst UnicodeVersion = %q\n\n", *version)
	out.WriteString("// propIndex maps \"gc=Lu\", \"sc=Latn\", \"scx=Latn\" and \"bin=Alphabetic\" to\n// (first range, range count) in propData.\nvar propIndex = map[string][2]int{\n")
	out.Write(idx.Bytes())
	out.WriteString("}\n\n")
	out.WriteString("// strIndex maps each property of strings to the byte span in strData of its\n// multi-character sequences (UTF-8, newline separated). Its single code\n// points are in propIndex under \"str=<name>\". RGI_Emoji is their union.\nvar strIndex = map[string][2]int{\n")
	out.Write(strIdx.Bytes())
	out.WriteString("}\n\n")
	fmt.Fprintf(&out, "const strData = %q\n\n", strData.String())
	writeMap(&out, "gcAlias", gcAlias)
	writeMap(&out, "scAlias", scAlias)
	writeMap(&out, "binAlias", binAlias)
	fmt.Fprintf(&out, "// propData holds ranges as pairs of 3-byte code points.\nconst propData = %s\n\n", rtable.Quote(data.String()))
	fmt.Fprintf(&out, "// foldData holds sorted simple case folding pairs (C+S), 3 bytes each.\nconst foldData = %s\n\n", rtable.Quote(enc(foldPairs)))
	fmt.Fprintf(&out, "// upperData holds sorted (code unit, Canonicalize) pairs for non-Unicode\n// ignoreCase matching, 3 bytes each.\nconst upperData = %s\n", rtable.Quote(enc(upperPairs)))
	src, err := format.Source(out.Bytes())
	if err != nil {
		os.WriteFile("tables.go", out.Bytes(), 0o644)
		panic(err)
	}
	if err := os.WriteFile("tables.go", src, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("%d properties, %d range bytes, %d folds, %d uppers\n", len(keys), data.Len(), len(foldPairs), len(upperPairs))
}
