//go:build ignore

// gen.go writes the word lists in data/ from ICU's dictionary sources.
//
//	git clone --depth 1 --branch release-78.3 https://github.com/unicode-org/icu.git /tmp/icu
//	go run gen.go -icu /tmp/icu -tag release-78.3
//
// It reads icu4c/source/data/brkitr/dictionaries/{thai,lao,khmer,burmese}dict.txt
// the way ICU's gendict tool does (text from '#' on is a comment, trailing
// space is dropped, the word ends at the first space), maps each code point
// to one byte as ICU's offset transform does (code point minus the block
// base; ZWNJ is 0xFE and ZWJ 0xFF), sorts and deduplicates the words, and
// writes each list front-coded and gzipped. It needs no network: point it
// at a checkout. See SOURCES.md for the file format.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Must match scripts in dict.go.
var lists = []struct {
	src, out string
	base     rune
}{
	{"thaidict.txt", "thai.gz", 0x0E00},
	{"laodict.txt", "lao.gz", 0x0E80},
	{"khmerdict.txt", "khmer.gz", 0x1780},
	{"burmesedict.txt", "mymr.gz", 0x1000},
}

const (
	magic   = "RLBD"
	version = 1
)

func main() {
	icu := flag.String("icu", "/tmp/icu", "ICU source checkout (the repository root)")
	tag := flag.String("tag", "", "ICU release tag of the checkout, such as release-78.3 (required)")
	flag.Parse()
	if *tag == "" || len(*tag) > 255 {
		log.Fatal("gen: -tag is required")
	}
	dir := filepath.Join(*icu, "icu4c", "source", "data", "brkitr", "dictionaries")
	total := 0
	for _, l := range lists {
		words, err := read(filepath.Join(dir, l.src), l.base)
		if err != nil {
			log.Fatal(err)
		}
		var raw bytes.Buffer
		raw.WriteString(magic)
		raw.WriteByte(version)
		raw.Write(binary.LittleEndian.AppendUint32(nil, uint32(l.base)))
		raw.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(words))))
		raw.WriteByte(byte(len(*tag)))
		raw.WriteString(*tag)
		var prev []byte
		for _, w := range words {
			p := 0
			for p < len(prev) && p < len(w) && prev[p] == w[p] {
				p++
			}
			raw.WriteByte(byte(p))
			raw.WriteByte(byte(len(w) - p))
			raw.Write(w[p:])
			prev = w
		}
		var z bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		zw.Write(raw.Bytes())
		if err := zw.Close(); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("data", l.out), z.Bytes(), 0o644); err != nil {
			log.Fatal(err)
		}
		total += z.Len()
		fmt.Printf("| %s | %d | %d | %d |\n", l.src, len(words), raw.Len(), z.Len())
	}
	fmt.Printf("total %d bytes\n", total)
}

// read returns the words of an ICU dictionary source as transformed
// bytes, sorted, without duplicates.
func read(path string, base rune) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	seen := map[string]bool{}
	var words [][]byte
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" {
			continue
		}
		word := line
		if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
			// gendict reads "word value"; these lists have no values.
			return nil, fmt.Errorf("%s:%d: unexpected value after the word", path, n)
		}
		var w []byte
		for _, r := range word {
			switch d := r - base; {
			case r == 0x200C:
				w = append(w, 0xFE)
			case r == 0x200D:
				w = append(w, 0xFF)
			case d >= 0 && d <= 0xFD:
				w = append(w, byte(d))
			default:
				return nil, fmt.Errorf("%s:%d: %U is outside the block at %U", path, n, r, base)
			}
		}
		if len(w) > 255 {
			return nil, fmt.Errorf("%s:%d: word too long", path, n)
		}
		if !seen[string(w)] {
			seen[string(w)] = true
			words = append(words, w)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(words, bytes.Compare)
	return words, nil
}
