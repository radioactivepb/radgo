package mimeinfo

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"strings"
)

const (
	maxXMLTokens   = 1 << 16 // tokens of one type's XML file
	maxCommentLen  = 4096    // bytes of one description
	maxCommentLang = 1024    // descriptions per type
)

// Comment returns the type's description in language lang, as the
// package-level Comment does, from the per-type XML files (such as
// text/x-go.xml) of this database's folders; the first folder that has
// the type's file is used. It reads that file on the first call for a
// type and keeps the result.
func (db *DB) Comment(mime, lang string) string {
	m := db.canonical(mime)
	if m == "" || strings.HasSuffix(m, "/*") {
		return ""
	}
	set := db.commentSet(m)
	for _, l := range langCandidates(lang) {
		if s, ok := set[l]; ok {
			return s
		}
	}
	return set[""]
}

func (db *DB) commentSet(m string) map[string]string {
	k := strings.ToLower(m)
	db.mu.Lock()
	set, ok := db.comments[k]
	db.mu.Unlock()
	if ok {
		return set
	}
	media, sub, _ := strings.Cut(m, "/")
	// update-mime-database names some of these files in lower case
	// (".../vnd.ms-excel.sheet.macroenabled.12.xml") while globs and
	// aliases keep the type's own spelling.
	for _, dir := range db.dirs {
		b, err := readFile(filepath.Join(dir, media, sub+".xml"), maxXMLSize)
		if err != nil {
			b, err = readFile(filepath.Join(dir, strings.ToLower(media), strings.ToLower(sub)+".xml"), maxXMLSize)
		}
		if err != nil {
			continue
		}
		set, _ = parseComments(b)
		break
	}
	db.mu.Lock()
	if db.comments == nil || len(db.comments) >= maxCommentSets {
		db.comments = map[string]map[string]string{}
	}
	db.comments[k] = set
	db.mu.Unlock()
	return set
}

// parseComments reads the <comment> elements of a <mime-type> element,
// keyed by xml:lang ("" for the untranslated one). On an error it
// returns what it read before.
func parseComments(b []byte) (map[string]string, error) {
	out := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(b))
	depth, tokens := 0, 0
	var lang string
	var text []byte
	in := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		if tokens++; tokens > maxXMLTokens {
			return out, ErrTooLarge
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 && t.Name.Local != "mime-type" {
				return out, errors.New("mimeinfo: not a mime-type file")
			}
			if depth == 2 && t.Name.Local == "comment" {
				in, lang, text = true, "", text[:0]
				for _, a := range t.Attr {
					if a.Name.Local == "lang" && (a.Name.Space == "xml" || a.Name.Space == "http://www.w3.org/XML/1998/namespace") {
						lang = normLang(a.Value)
					}
				}
			}
		case xml.EndElement:
			if depth == 2 && in {
				in = false
				if _, dup := out[lang]; !dup && len(out) < maxCommentLang {
					out[lang] = strings.TrimSpace(string(text))
				}
			}
			depth--
		case xml.CharData:
			if in && depth == 2 && len(text)+len(t) <= maxCommentLen {
				text = append(text, t...)
			}
		}
	}
}

// normLang turns "pt-BR" into "pt_BR"; the database uses POSIX names.
func normLang(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "-", "_")
}

// langCandidates lists the names to try for a language, best first:
// "pt_BR.UTF-8@x" gives pt_BR@x, pt_BR, pt@x, pt.
func langCandidates(lang string) []string {
	lang = normLang(lang)
	if lang == "" {
		return nil
	}
	lang, mod, _ := strings.Cut(lang, "@")
	lang, _, _ = strings.Cut(lang, ".")
	base, terr, _ := strings.Cut(lang, "_")
	var out []string
	add := func(s string) {
		if s != "" && (len(out) == 0 || out[len(out)-1] != s) {
			out = append(out, s)
		}
	}
	if terr != "" {
		// BCP 47 script subtags such as zh-Hant-TW keep only the
		// region here; the database uses zh_TW.
		if i := strings.LastIndexByte(terr, '_'); i >= 0 {
			terr = terr[i+1:]
		}
		if mod != "" {
			add(base + "_" + terr + "@" + mod)
		}
		add(base + "_" + terr)
	}
	if mod != "" {
		add(base + "@" + mod)
	}
	add(base)
	return out
}
