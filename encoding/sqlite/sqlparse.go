package sqlite

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A small tokenizer and parser for the CREATE TABLE and CREATE INDEX
// statements stored in the schema. SQLite writes these itself, so the input
// is regular, but hostile files can hold anything, so nothing here recurses
// on input depth or allocates beyond the statement's length.

type tokKind uint8

const (
	tkEOF    tokKind = iota
	tkWord           // bare identifier or keyword
	tkQuoted         // "x", `x` or [x]
	tkString         // 'x'
	tkNumber
	tkPunct
)

type token struct {
	kind       tokKind
	text       string // unquoted for quoted identifiers and strings
	start, end int    // byte span in the source
}

func (t token) is(kw string) bool {
	return t.kind == tkWord && strings.EqualFold(t.text, kw)
}

func (t token) isPunct(c byte) bool {
	return t.kind == tkPunct && t.text[0] == c
}

func tokenize(s string) []token {
	var out []token
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < len(s) && s[i+1] == '-':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				i = len(s)
			} else {
				i += j + 4
			}
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			var b strings.Builder
			for j < len(s) {
				if s[j] == c {
					if j+1 < len(s) && s[j+1] == c {
						b.WriteByte(c)
						j += 2
						continue
					}
					break
				}
				b.WriteByte(s[j])
				j++
			}
			k := tkQuoted
			if c == '\'' {
				k = tkString
			}
			if j < len(s) {
				j++
			}
			out = append(out, token{k, b.String(), i, j})
			i = j
		case c == '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				out = append(out, token{tkQuoted, s[i+1:], i, len(s)})
				i = len(s)
			} else {
				out = append(out, token{tkQuoted, s[i+1 : i+j], i, i + j + 1})
				i += j + 1
			}
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			j := i + 1
			for j < len(s) && (isWordByte(s[j]) || s[j] == '.' ||
				(s[j] == '+' || s[j] == '-') && (s[j-1] == 'e' || s[j-1] == 'E') && !strings.HasPrefix(s[i:], "0x")) {
				j++
			}
			out = append(out, token{tkNumber, s[i:j], i, j})
			i = j
		case isWordByte(c) || c >= 0x80:
			j := i + 1
			for j < len(s) && (isWordByte(s[j]) || s[j] >= 0x80) {
				j++
			}
			out = append(out, token{tkWord, s[i:j], i, j})
			i = j
		default:
			out = append(out, token{tkPunct, s[i : i+1], i, i + 1})
			i++
		}
	}
	return out
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// matching returns the index of the token closing the "(" at toks[i], or -1.
func matching(toks []token, i int) int {
	depth := 0
	for j := i; j < len(toks); j++ {
		switch {
		case toks[j].isPunct('('):
			depth++
		case toks[j].isPunct(')'):
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// splitTop splits toks at commas outside parentheses.
func splitTop(toks []token) [][]token {
	var out [][]token
	depth, start := 0, 0
	for i, t := range toks {
		switch {
		case t.isPunct('('):
			depth++
		case t.isPunct(')'):
			depth--
		case t.isPunct(',') && depth == 0:
			out = append(out, toks[start:i])
			start = i + 1
		}
	}
	return append(out, toks[start:])
}

// Column describes a table column.
type Column struct {
	Name       string
	Type       string // the declared type, quotes removed as SQLite does (may be empty)
	Affinity   string // "INTEGER", "TEXT", "BLOB", "REAL" or "NUMERIC"
	NotNull    bool
	PrimaryKey bool // part of the primary key
	// Generated is "", "stored" or "virtual". Virtual columns are not in the
	// file and read as nil.
	Generated string
	// Default is the literal default, when the column has a literal DEFAULT;
	// it is what rows written before the column existed read as.
	Default any
	// RowidAlias is true for an INTEGER PRIMARY KEY column, whose value is
	// the row's rowid.
	RowidAlias bool

	desc bool
}

func isQuote(c byte) bool { return c == '"' || c == '\'' || c == '`' || c == '[' }

// dequoteType removes the quotes from a declared type the way SQLite does
// when it stores a column's type: first a quoted token with no other quote
// characters inside loses its first and last byte ("INTEGER", [INTEGER]),
// then a type that still starts with a quote keeps only the first quoted
// name ("VAR" CHAR is VAR). So x "INTEGER" PRIMARY KEY is a rowid alias,
// as in SQLite.
func dequoteType(z string) string {
	if len(z) >= 2 && isQuote(z[0]) && strings.IndexAny(z[1:len(z)-1], "\"'`[") < 0 {
		z = z[1 : len(z)-1]
	}
	if z == "" || !isQuote(z[0]) {
		return z
	}
	q := z[0]
	if q == '[' {
		q = ']'
	}
	var b strings.Builder
	for i := 1; i < len(z); i++ {
		if z[i] == q {
			if i+1 < len(z) && z[i+1] == q {
				b.WriteByte(q)
				i++
				continue
			}
			break
		}
		b.WriteByte(z[i])
	}
	return b.String()
}

func affinity(typ string) string {
	u := strings.ToUpper(typ)
	switch {
	case strings.Contains(u, "INT"):
		return "INTEGER"
	case strings.Contains(u, "CHAR"), strings.Contains(u, "CLOB"), strings.Contains(u, "TEXT"):
		return "TEXT"
	case u == "", strings.Contains(u, "BLOB"):
		return "BLOB"
	case strings.Contains(u, "REAL"), strings.Contains(u, "FLOA"), strings.Contains(u, "DOUB"):
		return "REAL"
	}
	return "NUMERIC"
}

type tableDef struct {
	name         string
	cols         []Column
	pk           []int // primary key column indexes, in key order
	withoutRowid bool
	strict       bool
	autoinc      bool
}

var constraintStart = map[string]bool{
	"CONSTRAINT": true, "PRIMARY": true, "NOT": true, "NULL": true, "UNIQUE": true, "CHECK": true,
	"DEFAULT": true, "COLLATE": true, "REFERENCES": true, "GENERATED": true, "AS": true,
}

func identName(t token) (string, bool) {
	if t.kind == tkWord || t.kind == tkQuoted || t.kind == tkString {
		return t.text, true
	}
	return "", false
}

// foldKey returns a string that is the same for exactly the names that
// strings.EqualFold calls equal: each character is replaced by the
// smallest one of its case-folding orbit.
func foldKey(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		// The smallest of an ASCII letter's orbit is its upper case.
		return strings.ToUpper(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		b.WriteRune(m)
	}
	return b.String()
}

// parseCreateTable parses a stored CREATE TABLE statement.
func parseCreateTable(sql string) (*tableDef, error) {
	toks := tokenize(sql)
	i := 0
	next := func() token {
		if i < len(toks) {
			i++
			return toks[i-1]
		}
		return token{}
	}
	peek := func() token {
		if i < len(toks) {
			return toks[i]
		}
		return token{}
	}
	if !next().is("CREATE") {
		return nil, corrupt("not a CREATE statement")
	}
	if t := peek(); t.is("TEMP") || t.is("TEMPORARY") {
		next()
	}
	if !next().is("TABLE") {
		return nil, corrupt("not a CREATE TABLE statement")
	}
	if peek().is("IF") {
		next()
		next()
		next()
	}
	td := &tableDef{}
	name, ok := identName(next())
	if !ok {
		return nil, corrupt("CREATE TABLE has no name")
	}
	if peek().isPunct('.') {
		next()
		if name, ok = identName(next()); !ok {
			return nil, corrupt("CREATE TABLE has no name")
		}
	}
	td.name = name
	if !peek().isPunct('(') {
		return nil, corrupt("CREATE TABLE %q has no column list", name)
	}
	end := matching(toks, i)
	if end < 0 {
		return nil, corrupt("CREATE TABLE %q: unbalanced parentheses", name)
	}
	items := splitTop(toks[i+1 : end])
	rest := toks[end+1:]
	for j := 0; j < len(rest); j++ {
		switch {
		case rest[j].is("WITHOUT") && j+1 < len(rest) && rest[j+1].is("ROWID"):
			td.withoutRowid = true
			j++
		case rest[j].is("STRICT"):
			td.strict = true
		}
	}
	var tablePK []int
	colIndex := map[string]int{} // foldKey(name) to the last column of that name
	for _, it := range items {
		if len(it) == 0 {
			return nil, corrupt("CREATE TABLE %q: empty column definition", name)
		}
		switch {
		case it[0].is("CONSTRAINT") || it[0].is("PRIMARY") || it[0].is("UNIQUE") ||
			it[0].is("CHECK") || it[0].is("FOREIGN"):
			k := 0
			if it[0].is("CONSTRAINT") {
				k = 2
			}
			if k+1 < len(it) && it[k].is("PRIMARY") && it[k+1].is("KEY") {
				k += 2
				if k < len(it) && it[k].isPunct('(') {
					e := matching(it, k)
					if e < 0 {
						return nil, corrupt("CREATE TABLE %q: unbalanced primary key", name)
					}
					for _, part := range splitTop(it[k+1 : e]) {
						if len(part) == 0 {
							continue
						}
						n, _ := identName(part[0])
						// The last column of that name so far, by a map: a
						// walk over the columns for every key part made a
						// schema row cost columns x key parts (#421).
						idx, ok := colIndex[foldKey(n)]
						if !ok {
							idx = -1
						}
						// ASC or DESC here does not matter: unlike the
						// column constraint "INTEGER PRIMARY KEY DESC", a
						// table constraint PRIMARY KEY(x DESC) still makes
						// x the rowid alias (lang_createtable.html, "ROWIDs
						// and the INTEGER PRIMARY KEY").
						tablePK = append(tablePK, idx)
					}
				}
			}
		default:
			col, err := parseColumn(sql, it)
			if err != nil {
				return nil, err
			}
			if col.PrimaryKey {
				td.pk = append(td.pk, len(td.cols))
			}
			colIndex[foldKey(col.Name)] = len(td.cols)
			td.cols = append(td.cols, col)
			if len(it) > 0 {
				for _, t := range it {
					if t.is("AUTOINCREMENT") {
						td.autoinc = true
					}
				}
			}
		}
	}
	if len(tablePK) > 0 {
		// A table-level PRIMARY KEY replaces any column-level one.
		td.pk = nil
		for _, idx := range tablePK {
			if idx < 0 {
				return nil, corrupt("CREATE TABLE %q: primary key names an unknown column", name)
			}
			td.cols[idx].PrimaryKey = true
			td.cols[idx].desc = false
			td.pk = append(td.pk, idx)
		}
	}
	if !td.withoutRowid && len(td.pk) == 1 {
		c := &td.cols[td.pk[0]]
		if strings.EqualFold(c.Type, "INTEGER") && !c.desc {
			c.RowidAlias = true
		}
	}
	if td.withoutRowid && len(td.pk) == 0 {
		return nil, corrupt("WITHOUT ROWID table %q has no primary key", name)
	}
	return td, nil
}

func parseColumn(sql string, it []token) (Column, error) {
	var c Column
	name, ok := identName(it[0])
	if !ok {
		return c, corrupt("bad column name %q", it[0].text)
	}
	c.Name = name
	i := 1
	typeStart := -1
	typeEnd := 0
	for i < len(it) {
		t := it[i]
		if t.kind == tkWord && constraintStart[strings.ToUpper(t.text)] {
			break
		}
		if t.isPunct('(') {
			e := matching(it, i)
			if e < 0 {
				return c, corrupt("column %q: unbalanced parentheses", name)
			}
			if typeStart >= 0 {
				typeEnd = it[e].end
			}
			i = e + 1
			continue
		}
		if typeStart < 0 {
			typeStart = t.start
		}
		typeEnd = t.end
		i++
	}
	if typeStart >= 0 {
		c.Type = dequoteType(sql[typeStart:typeEnd])
	}
	c.Affinity = affinity(c.Type)
	for i < len(it) {
		t := it[i]
		switch {
		case t.is("CONSTRAINT"):
			i += 2
		case t.is("PRIMARY"):
			c.PrimaryKey = true
			i += 2
			if i < len(it) && (it[i].is("ASC") || it[i].is("DESC")) {
				c.desc = it[i].is("DESC")
				i++
			}
		case t.is("NOT") && i+1 < len(it) && it[i+1].is("NULL"):
			c.NotNull = true
			i += 2
		case t.is("DEFAULT"):
			i++
			if i >= len(it) {
				break
			}
			start := i
			if it[i].isPunct('(') {
				e := matching(it, i)
				if e < 0 {
					return c, corrupt("column %q: unbalanced default", name)
				}
				i = e + 1
			} else {
				for i < len(it) && (it[i].isPunct('-') || it[i].isPunct('+')) {
					i++
				}
				if blobLiteral(it, i) {
					i += 2
				} else if i < len(it) {
					i++
				}
			}
			c.Default = defaultValue(it[start:i], c.Affinity)
		case t.is("AS") || t.is("GENERATED"):
			if t.is("GENERATED") {
				for i < len(it) && !it[i].is("AS") {
					i++
				}
			}
			i++
			if i < len(it) && it[i].isPunct('(') {
				e := matching(it, i)
				if e < 0 {
					return c, corrupt("column %q: unbalanced generated expression", name)
				}
				i = e + 1
			}
			c.Generated = "virtual"
			if i < len(it) && it[i].is("STORED") {
				c.Generated = "stored"
				i++
			} else if i < len(it) && it[i].is("VIRTUAL") {
				i++
			}
		case t.is("REFERENCES"):
			i++
			for i < len(it) {
				u := it[i]
				if u.kind == tkWord && (u.is("CONSTRAINT") || u.is("PRIMARY") || u.is("UNIQUE") ||
					u.is("CHECK") || u.is("DEFAULT") || u.is("COLLATE") || u.is("GENERATED") || u.is("AS") ||
					u.is("NOT") && i+1 < len(it) && it[i+1].is("NULL")) {
					break
				}
				if u.isPunct('(') {
					if e := matching(it, i); e > 0 {
						i = e
					}
				}
				i++
			}
		case t.isPunct('('):
			e := matching(it, i)
			if e < 0 {
				return c, corrupt("column %q: unbalanced parentheses", name)
			}
			i = e + 1
		default:
			i++
		}
	}
	return c, nil
}

// blobLiteral reports whether it[i] and it[i+1] are a blob literal x'..':
// the tokenizer reads it as the word x followed by a string.
func blobLiteral(it []token, i int) bool {
	return i+1 < len(it) && it[i].kind == tkWord && (it[i].text == "x" || it[i].text == "X") &&
		it[i+1].kind == tkString && it[i+1].start == it[i].end
}

// defaultValue evaluates a literal DEFAULT the way SQLite does when it
// reads a row that predates an added column: parentheses at any depth and
// signs around one literal, then the column's affinity. Anything else,
// such as CURRENT_TIMESTAMP or an expression, is nil.
func defaultValue(t []token, aff string) any {
	neg, bare := false, true
	for len(t) > 0 {
		switch {
		case t[0].isPunct('(') && t[len(t)-1].isPunct(')') && len(t) > 1:
			t = t[1 : len(t)-1]
			bare = false
		case t[0].isPunct('-'):
			neg = !neg
			t = t[1:]
		case t[0].isPunct('+'):
			t = t[1:]
		default:
			goto term
		}
	}
term:
	if blobLiteral(t, 0) && len(t) == 2 {
		h := t[1].text
		if neg || len(h)%2 != 0 {
			return nil
		}
		b := make([]byte, len(h)/2)
		for i := range b {
			hi, lo := unhex(h[2*i]), unhex(h[2*i+1])
			if hi < 0 || lo < 0 {
				return nil
			}
			b[i] = byte(hi<<4 | lo)
		}
		return b
	}
	if len(t) != 1 {
		return nil
	}
	var v any
	switch x := t[0]; x.kind {
	case tkNumber:
		txt := strings.ReplaceAll(x.text, "_", "")
		n, ok := parseNumber(txt)
		if !ok {
			return nil
		}
		if aff == "TEXT" {
			// SQLite keeps a real's source text (1.50 stays "1.50");
			// an integer that fits in 64 bits is written in decimal.
			if i, isInt := n.(int64); isInt {
				if neg {
					i = -i
				}
				return strconv.FormatInt(i, 10)
			}
			if neg {
				return "-" + txt
			}
			return txt
		}
		if neg && txt == "9223372036854775808" {
			return numAffinity(int64(math.MinInt64), aff)
		}
		v = n
	case tkString, tkQuoted:
		// A double-quoted (or bracketed) name in a DEFAULT is a string,
		// as in SQLite.
		if !neg {
			return applyAffinity(x.text, aff)
		}
		n, ok := textNumber(x.text)
		if !ok {
			return nil
		}
		v = n
	case tkWord:
		switch strings.ToUpper(x.text) {
		case "NULL", "CURRENT_TIME", "CURRENT_DATE", "CURRENT_TIMESTAMP":
			return nil
		case "TRUE":
			v = int64(1)
		case "FALSE":
			v = int64(0)
		default:
			if !bare || neg {
				return nil
			}
			return applyAffinity(x.text, aff) // DEFAULT abc is the string 'abc'
		}
	default:
		return nil
	}
	if neg {
		switch n := v.(type) {
		case int64:
			v = -n
		case float64:
			v = -n
		}
	}
	return numAffinity(v, aff)
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
