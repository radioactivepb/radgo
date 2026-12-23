package dict

import (
	"embed"
	"sync"
)

//go:embed data/*.gz
var data embed.FS

// script is one bundled word list, built on first use.
type script struct {
	code string // ISO 15924
	file string // in data/
	base rune   // first code point of the block
	last rune   // last code point of the block
	load func() *dafsa
}

// Must match lists in gen.go.
var scripts = [...]*script{
	{code: "Thai", file: "thai.gz", base: 0x0E00, last: 0x0E7F},
	{code: "Laoo", file: "lao.gz", base: 0x0E80, last: 0x0EFF},
	{code: "Khmr", file: "khmer.gz", base: 0x1780, last: 0x17FF},
	{code: "Mymr", file: "mymr.gz", base: 0x1000, last: 0x109F},
}

func init() {
	for _, s := range scripts {
		s.load = sync.OnceValue(func() *dafsa {
			gz, err := data.ReadFile("data/" + s.file)
			if err != nil {
				panic(err)
			}
			d, err := build(gz)
			if err != nil {
				panic("dict: " + s.file + ": " + err.Error())
			}
			return d
		})
	}
}

// scriptOf returns the bundled script whose block holds r, or nil.
func scriptOf(r rune) *script {
	for _, s := range scripts {
		if r >= s.base && r <= s.last {
			return s
		}
	}
	return nil
}

// Dictionary holds the word lists of Thai, Lao, Khmer and Myanmar. Use
// [Default]. It is safe for concurrent use.
//
// Each script's list is decompressed and built the first time text in
// that script is broken or looked up, then kept for the life of the
// program (see the package doc for the cost).
type Dictionary struct {
	_ [0]func() // not comparable; only Default makes one
}

var defaultDict = &Dictionary{}

// Default returns the bundled dictionary for Thai, Lao, Khmer and
// Myanmar. Every call returns the same value.
func Default() *Dictionary { return defaultDict }

// Contains reports whether word is in the word list of its script (the
// script of its first character). It loads that script's list if
// needed. Words are compared code point by code point, with no
// normalization.
func (d *Dictionary) Contains(word string) bool {
	if word == "" {
		return false
	}
	rs := []rune(word)
	s := scriptOf(rs[0])
	if s == nil {
		return false
	}
	t := s.load()
	for _, r := range rs {
		if r != 0x200C && r != 0x200D && (r < t.base || r > t.base+0xFD) {
			return false
		}
	}
	return t.contains(rs)
}

// Scripts returns the ISO 15924 codes of the bundled scripts, sorted:
// "Khmr", "Laoo", "Mymr", "Thai".
func Scripts() []string {
	return []string{"Khmr", "Laoo", "Mymr", "Thai"}
}
