package mimesniff

import (
	"bytes"
	"encoding/binary"
)

// HeaderSize is the number of leading bytes of a resource the sniffing
// algorithms look at (the "resource header").
const HeaderSize = 1445

type pattern struct {
	pat, mask []byte
	ws        bool // skip leading whitespace bytes
	mime      string
}

func p(pat, mask string, mime string) pattern {
	return pattern{pat: []byte(pat), mask: []byte(mask), mime: mime}
}

func isWS(b byte) bool { return b == 0x09 || b == 0x0A || b == 0x0C || b == 0x0D || b == 0x20 }

func (pt *pattern) match(in []byte) bool {
	s := 0
	if pt.ws {
		for s < len(in) && isWS(in[s]) {
			s++
		}
	}
	if len(in)-s < len(pt.pat) {
		return false
	}
	for i := range pt.pat {
		if in[s+i]&pt.mask[i] != pt.pat[i] {
			return false
		}
	}
	return true
}

func matchTable(in []byte, table []pattern) string {
	for i := range table {
		if table[i].match(in) {
			return table[i].mime
		}
	}
	return ""
}

// htmlTag builds a case-insensitive "<TAG" pattern followed by a
// tag-terminating byte (space or '>'). The terminator is checked
// separately.
func htmlTag(tag string) pattern {
	pat := []byte(tag)
	mask := make([]byte, len(pat))
	for i, c := range pat {
		if c >= 'A' && c <= 'Z' {
			mask[i] = 0xDF
		} else {
			mask[i] = 0xFF
		}
	}
	return pattern{pat: pat, mask: mask, ws: true, mime: "text/html"}
}

var htmlTags = func() []pattern {
	var out []pattern
	for _, t := range []string{"<!DOCTYPE HTML", "<HTML", "<HEAD", "<SCRIPT", "<IFRAME", "<H1", "<DIV",
		"<FONT", "<TABLE", "<A", "<STYLE", "<TITLE", "<B", "<BODY", "<BR", "<P", "<!--"} {
		out = append(out, htmlTag(t))
	}
	return out
}()

func matchHTML(in []byte) bool {
	for i := range htmlTags {
		pt := &htmlTags[i]
		if !pt.match(in) {
			continue
		}
		s := 0
		for s < len(in) && isWS(in[s]) {
			s++
		}
		e := s + len(pt.pat)
		if e < len(in) && (in[e] == ' ' || in[e] == '>') {
			return true
		}
	}
	return false
}

const ff4 = "\xff\xff\xff\xff"

var imageTable = []pattern{
	p("\x00\x00\x01\x00", ff4, "image/x-icon"),
	p("\x00\x00\x02\x00", ff4, "image/x-icon"),
	p("BM", "\xff\xff", "image/bmp"),
	p("GIF87a", "\xff\xff\xff\xff\xff\xff", "image/gif"),
	p("GIF89a", "\xff\xff\xff\xff\xff\xff", "image/gif"),
	p("RIFF\x00\x00\x00\x00WEBPVP", ff4+"\x00\x00\x00\x00"+"\xff\xff\xff\xff\xff\xff", "image/webp"),
	p("\x89PNG\r\n\x1a\n", ff4+ff4, "image/png"),
	p("\xff\xd8\xff", "\xff\xff\xff", "image/jpeg"),
}

var avTable = []pattern{
	p("FORM\x00\x00\x00\x00AIFF", ff4+"\x00\x00\x00\x00"+ff4, "audio/aiff"),
	p("ID3", "\xff\xff\xff", "audio/mpeg"),
	p("OggS\x00", ff4+"\xff", "application/ogg"),
	p("MThd\x00\x00\x00\x06", ff4+ff4, "audio/midi"),
	p("RIFF\x00\x00\x00\x00AVI ", ff4+"\x00\x00\x00\x00"+ff4, "video/avi"),
	p("RIFF\x00\x00\x00\x00WAVE", ff4+"\x00\x00\x00\x00"+ff4, "audio/wave"),
}

var fontTable = []pattern{
	p(string(make([]byte, 34))+"LP", string(make([]byte, 34))+"\xff\xff", "application/vnd.ms-fontobject"),
	p("\x00\x01\x00\x00", ff4, "font/ttf"),
	p("OTTO", ff4, "font/otf"),
	p("ttcf", ff4, "font/collection"),
	p("wOFF", ff4, "font/woff"),
	p("wOF2", ff4, "font/woff2"),
}

var archiveTable = []pattern{
	p("\x1f\x8b\x08", "\xff\xff\xff", "application/x-gzip"),
	p("PK\x03\x04", ff4, "application/zip"),
	p("Rar \x1a\x07\x00", ff4+"\xff\xff\xff", "application/x-rar-compressed"),
}

// SniffImage implements "image type pattern matching". It returns "" when
// nothing matches.
func SniffImage(b []byte) string { return matchTable(b, imageTable) }

// SniffAudioVideo implements "audio or video type pattern matching".
func SniffAudioVideo(b []byte) string {
	if m := matchTable(b, avTable); m != "" {
		return m
	}
	switch {
	case isMP4(b):
		return "video/mp4"
	case isWebM(b):
		return "video/webm"
	case isMP3NoID3(b):
		return "audio/mpeg"
	}
	return ""
}

// SniffFont implements "font type pattern matching".
func SniffFont(b []byte) string { return matchTable(b, fontTable) }

// SniffArchive implements "archive type pattern matching".
func SniffArchive(b []byte) string { return matchTable(b, archiveTable) }

func isMP4(b []byte) bool {
	if len(b) < 12 {
		return false
	}
	// Compare as uint64: on 32-bit platforms int(uint32) turns a size of
	// 2^31 and over negative, which would pass "len(b) < size" (#170).
	size32 := binary.BigEndian.Uint32(b)
	if uint64(len(b)) < uint64(size32) || size32%4 != 0 || string(b[4:8]) != "ftyp" {
		return false
	}
	size := int(size32) // safe: size32 <= len(b)
	if string(b[8:11]) == "mp4" {
		return true
	}
	for i := 16; i < size && i+3 <= len(b); i += 4 {
		if string(b[i:i+3]) == "mp4" {
			return true
		}
	}
	return false
}

func isWebM(b []byte) bool {
	n := len(b)
	if n < 4 || !bytes.Equal(b[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return false
	}
	for i := 4; i < n && i < 38; i++ {
		if i+1 < n && b[i] == 0x42 && b[i+1] == 0x82 {
			i += 2
			if i >= n {
				break
			}
			// Size of the variable-length integer starting at i.
			mask, size := byte(0x80), 1
			for size < 8 && size < n && b[i]&mask == 0 {
				mask >>= 1
				size++
			}
			i += size
			if i >= n-4 {
				break
			}
			j := i
			for j < n && b[j] == 0 {
				j++
			}
			if j+4 <= n && string(b[j:j+4]) == "webm" {
				return true
			}
		}
	}
	return false
}

var (
	mp3Rates1 = [16]int{0, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 160000, 192000, 224000, 256000, 320000, 0}
	mp3Rates2 = [16]int{0, 8000, 16000, 24000, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 144000, 160000, 0}
	mp3Freqs  = [3]int{44100, 48000, 32000}
)

// mp3Frame validates an MPEG audio frame header at s and returns the
// frame size.
func mp3Frame(b []byte, s int) (int, bool) {
	if len(b) < s+4 || b[s] != 0xFF || b[s+1]&0xE0 != 0xE0 {
		return 0, false
	}
	layer := (b[s+1] & 0x06) >> 1
	if layer == 0 {
		return 0, false
	}
	br := (b[s+2] & 0xF0) >> 4
	if br == 15 {
		return 0, false
	}
	sr := (b[s+2] & 0x0C) >> 2
	if sr == 3 {
		return 0, false
	}
	version := (b[s+1] & 0x18) >> 3
	freq := mp3Freqs[sr]
	if version == 2 {
		freq >>= 1
	} else if version == 0 {
		freq >>= 2
	}
	pad := int(b[s+2]&0x02) >> 1
	rate := mp3Rates2[br]
	scale := 72
	if version == 3 {
		rate = mp3Rates1[br]
		scale = 144
	}
	if rate == 0 || freq == 0 {
		return 0, false
	}
	return scale*rate/freq + pad, true
}

func isMP3NoID3(b []byte) bool {
	size, ok := mp3Frame(b, 0)
	if !ok || size < 4 || size > len(b) {
		return false
	}
	_, ok = mp3Frame(b, size)
	return ok
}

func hasBinary(b []byte) bool {
	for _, c := range b {
		if c <= 0x08 || c == 0x0B || c >= 0x0E && c <= 0x1A || c >= 0x1C && c <= 0x1F {
			return true
		}
	}
	return false
}

func hasBOM(b []byte) bool {
	return bytes.HasPrefix(b, []byte{0xFE, 0xFF}) || bytes.HasPrefix(b, []byte{0xFF, 0xFE}) ||
		bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

// SniffUnknown implements "rules for identifying an unknown MIME type".
// With sniffScriptable set it may return HTML, XML or PDF.
func SniffUnknown(b []byte, sniffScriptable bool) string {
	if len(b) > HeaderSize {
		b = b[:HeaderSize]
	}
	if sniffScriptable {
		if matchHTML(b) {
			return "text/html"
		}
		ws := pattern{pat: []byte("<?xml"), mask: []byte("\xff\xff\xff\xff\xff"), ws: true}
		if ws.match(b) {
			return "text/xml"
		}
		if bytes.HasPrefix(b, []byte("%PDF-")) {
			return "application/pdf"
		}
	}
	if bytes.HasPrefix(b, []byte("%!PS-Adobe-")) {
		return "application/postscript"
	}
	if hasBOM(b) {
		return "text/plain"
	}
	if m := SniffImage(b); m != "" {
		return m
	}
	if m := SniffAudioVideo(b); m != "" {
		return m
	}
	if m := SniffArchive(b); m != "" {
		return m
	}
	if !hasBinary(b) {
		return "text/plain"
	}
	return "application/octet-stream"
}

// SniffTextOrBinary implements "rules for distinguishing if a resource
// is text or binary".
func SniffTextOrBinary(b []byte) string {
	if len(b) > HeaderSize {
		b = b[:HeaderSize]
	}
	if hasBOM(b) || !hasBinary(b) {
		return "text/plain"
	}
	return SniffUnknown(b, false)
}

// IsApacheBugType reports whether a Content-Type header value is one of
// those that set the check-for-apache-bug flag.
func IsApacheBugType(contentType string) bool {
	switch contentType {
	case "text/plain", "text/plain; charset=ISO-8859-1", "text/plain; charset=iso-8859-1", "text/plain; charset=UTF-8":
		return true
	}
	return false
}

// Options are the inputs to Sniff besides the resource header.
type Options struct {
	NoSniff        bool // X-Content-Type-Options: nosniff
	CheckApacheBug bool // see IsApacheBugType
}

// Sniff implements the "MIME type sniffing algorithm" for a resource
// loaded in a browsing context. supplied is the Content-Type header value
// ("" if absent). It returns the computed MIME type, serialized.
func Sniff(header []byte, supplied string, opt Options) string {
	if len(header) > HeaderSize {
		header = header[:HeaderSize]
	}
	var m *MIMEType
	if supplied != "" {
		m, _ = ParseMIMEType(supplied)
	}
	if m == nil {
		return SniffUnknown(header, !opt.NoSniff)
	}
	switch m.Essence() {
	case "unknown/unknown", "application/unknown", "*/*":
		return SniffUnknown(header, !opt.NoSniff)
	}
	if opt.NoSniff {
		return m.String()
	}
	if opt.CheckApacheBug {
		return SniffTextOrBinary(header)
	}
	if m.IsXML() {
		return m.String()
	}
	if m.IsHTML() {
		if f := sniffFeed(header); f != "" {
			return f
		}
		return m.String()
	}
	if m.IsImage() {
		if s := SniffImage(header); s != "" {
			return s
		}
	}
	if m.IsAudioOrVideo() {
		if s := SniffAudioVideo(header); s != "" {
			return s
		}
	}
	return m.String()
}

// sniffFeed implements "sniff a mislabeled feed", returning "" for HTML.
func sniffFeed(b []byte) string {
	s := 0
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		s = 3
	}
	at := func(lit string) bool { return bytes.HasPrefix(b[s:], []byte(lit)) }
	skipPast := func(lit string) bool {
		i := bytes.Index(b[s:], []byte(lit))
		if i < 0 {
			return false
		}
		s += i + len(lit)
		return true
	}
	for s < len(b) {
		// Find the next '<', allowing only whitespace before it.
		for s < len(b) && b[s] != '<' {
			if !isWS(b[s]) {
				return ""
			}
			s++
		}
		if s >= len(b) {
			return ""
		}
		s++
		switch {
		case at("!--"):
			s += 3
			if !skipPast("-->") {
				return ""
			}
		case at("!"):
			s++
			if !skipPast(">") {
				return ""
			}
		case at("?"):
			s++
			if !skipPast("?>") {
				return ""
			}
		case at("rss"):
			return "application/rss+xml"
		case at("feed"):
			return "application/atom+xml"
		case at("rdf:RDF"):
			rest := b[s+7:]
			if bytes.Contains(rest, []byte("http://purl.org/rss/1.0/")) &&
				bytes.Contains(rest, []byte("http://www.w3.org/1999/02/22-rdf-syntax-ns#")) {
				return "application/rss+xml"
			}
			return ""
		default:
			return ""
		}
	}
	return ""
}
