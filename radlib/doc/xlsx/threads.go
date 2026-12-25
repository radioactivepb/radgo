package xlsx

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Thread is a threaded comment on a cell: what Excel 365 calls a comment,
// with replies (the older kind, Comment, it calls a note). [MS-XLSX]
// describes the parts that hold them.
type Thread struct {
	Col, Row int // 0-based
	// Posts are the comment and the replies to it, the replies in the order
	// of the file, which Excel keeps oldest first.
	Posts []Post
	// Done marks the thread as resolved.
	Done bool
}

// Post is one message of a Thread.
type Post struct {
	// Author is the name shown with the message. Threads gives "" when the
	// file does not name the person; AddThread needs a name, of at most
	// 255 characters.
	Author string
	// Date is when it was written; zero when not recorded. A time without
	// a zone, as Excel writes it, reads as UTC. AddThread stores it in UTC,
	// to hundredths of a second.
	Date time.Time
	// Text is the message, plain text; mentions read as their names.
	// AddThread needs one, of at most 32,767 characters.
	Text string
}

const (
	nsThreads    = "http://schemas.microsoft.com/office/spreadsheetml/2018/threadedcomments"
	relThreads   = "http://schemas.microsoft.com/office/2017/10/relationships/threadedComment"
	relPersons   = "http://schemas.microsoft.com/office/2017/10/relationships/person"
	ctThreads    = "application/vnd.ms-excel.threadedcomments+xml"
	ctPersons    = "application/vnd.ms-excel.person+xml"
	threadDate   = "2006-01-02T15:04:05.00"
	threadNotice = "[Threaded comment]\n\nYour version of Excel allows you to read this threaded comment; however, any edits to it will get removed if the file is opened in a newer version of Excel. Learn more: https://go.microsoft.com/fwlink/?linkid=870924\n\n"
	// maxAuthor is the longest author name of a post, in UTF-16 units.
	maxAuthor = 255
	// maxThreadID is the longest ID of a message or person read; a GUID in
	// braces takes 38.
	maxThreadID = 64
)

// AddThread adds a threaded comment to a cell. A cell has one thread or
// one comment (AddComment), not both. Programs without threaded comments,
// older Excel and LibreOffice among them, show the plain note that is
// written with each thread, holding its messages, cut at the 32,767
// characters a note can have.
func (s *SheetWriter) AddThread(t Thread) error {
	if s.w.closed {
		return ErrClosed
	}
	if t.Col < 0 || t.Col >= MaxCols || t.Row < 0 || t.Row >= MaxRows {
		return fmt.Errorf("xlsx: thread cell %d,%d out of range", t.Col, t.Row)
	}
	if len(t.Posts) == 0 {
		return errors.New("xlsx: thread without posts")
	}
	if s.nPosts+len(t.Posts) > maxImages {
		return fmt.Errorf("%w: too many comments", ErrTooLarge)
	}
	var note strings.Builder
	note.WriteString(threadNotice)
	for i, p := range t.Posts {
		if p.Author == "" || utf16Len(p.Author) > maxAuthor {
			return fmt.Errorf("xlsx: thread post needs an author name of at most %d characters", maxAuthor)
		}
		if p.Text == "" || utf16Len(p.Text) > 32767 {
			return errors.New("xlsx: thread post needs a text of at most 32767 characters")
		}
		head := "Comment:"
		if i > 0 {
			head = "\nReply:"
		}
		if note.Len() < 64<<10 {
			note.WriteString(head + "\n    " + p.Text)
		}
	}
	// The note is what fits in a comment.
	text := note.String()
	for n, i := 0, 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if n += utf16.RuneLen(r); n > 32767 {
			text = text[:i]
			break
		}
		i += size
	}
	th := Thread{Col: t.Col, Row: t.Row, Done: t.Done, Posts: append([]Post(nil), t.Posts...)}
	id := guid("thread", s.name, CellName(t.Col, t.Row))
	if err := s.AddComment(Comment{Col: t.Col, Row: t.Row, Author: "tc=" + id, Text: text}); err != nil {
		return err
	}
	s.nPosts += len(th.Posts)
	s.threads = append(s.threads, th)
	return nil
}

// guid returns an identifier made from parts, so that a workbook written
// twice is the same.
func guid(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	b := h.Sum(nil)[:16]
	b[6] = b[6]&0x0F | 0x40 // version 4
	b[8] = b[8]&0x3F | 0x80
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// writeThreads writes the sheet's threaded comments part, the n-th.
func (s *SheetWriter) writeThreads(p *opc.Writer, n int, persons *[]string, seen map[string]bool) error {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<ThreadedComments xmlns="` + nsThreads + `" xmlns:x="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, t := range s.threads {
		ref := CellName(t.Col, t.Row)
		root := guid("thread", s.name, ref)
		for i, post := range t.Posts {
			if !seen[post.Author] {
				seen[post.Author] = true
				*persons = append(*persons, post.Author)
			}
			id := root
			if i > 0 {
				id = guid("post", s.name, ref, fmt.Sprint(i))
			}
			fmt.Fprintf(&b, `<threadedComment ref="%s"`, ref)
			if !post.Date.IsZero() {
				fmt.Fprintf(&b, ` dT="%s"`, post.Date.UTC().Format(threadDate))
			}
			fmt.Fprintf(&b, ` personId="%s" id="%s"`, guid("person", post.Author), id)
			if i > 0 {
				b.WriteString(` parentId="` + root + `"`)
			} else if t.Done {
				b.WriteString(` done="1"`)
			}
			b.WriteString("><text>" + escapeCellText(post.Text) + "</text></threadedComment>")
		}
	}
	b.WriteString("</ThreadedComments>")
	return create(p, fmt.Sprintf("xl/threadedComments/threadedComment%d.xml", n), ctThreads, b.Bytes())
}

// writePersons writes the workbook's part naming the authors of threads.
func writePersons(p *opc.Writer, persons []string) error {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<personList xmlns="` + nsThreads + `" xmlns:x="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, name := range persons {
		n := opc.Escape(escapeXString(name))
		fmt.Fprintf(&b, `<person displayName="%s" id="%s" userId="%s" providerId="None"/>`, n, guid("person", name), n)
	}
	b.WriteString("</personList>")
	return create(p, "xl/persons/person.xml", ctPersons, b.Bytes())
}

// Threads returns the sheet's threaded comments, in the order of their
// first messages in the file. Excel saves a plain note with each thread,
// which Comments returns too (its author starts with "tc="). The parts
// are read on each call, with the limits of Comments: past 65,536
// messages, 1 MiB of text in one, or Options.MaxPartSize bytes of text in
// all, Threads returns an error wrapping ErrTooLarge and the threads read
// before it.
//
// To copy a sheet's comments, leave out those of Comments whose Author
// starts with "tc=": AddThread writes them itself.
func (s *Sheet) Threads() ([]Thread, error) {
	pkg := s.wb.pkg
	rels, err := pkg.Rels(s.part)
	if err != nil {
		return nil, partErr("part", err)
	}
	var parts []string
	seen := map[string]bool{}
	for _, rel := range rels {
		if !rel.External && rel.HasType("/threadedComment") && pkg.Has(rel.Target) && !seen[partKey(rel.Target)] {
			seen[partKey(rel.Target)] = true
			if err := s.sharedPart(rel.Target); err != nil {
				return nil, err
			}
			parts = append(parts, rel.Target)
		}
	}
	if len(parts) == 0 {
		return nil, nil
	}
	rd := &threadReader{byID: map[string]int{}, budget: s.wb.maxPart}
	if rd.names, err = s.wb.persons(); err != nil {
		return nil, err
	}
	for _, part := range parts {
		if err = rd.read(pkg, part); err != nil {
			break
		}
	}
	// Without the replies that joined their first message.
	return slices.DeleteFunc(rd.out, func(t Thread) bool { return t.Posts == nil }), err
}

// readPersons returns the names of the persons part by ID.
func readPersons(pkg *opc.Reader, part string) (map[string]string, error) {
	rc, err := pkg.OpenXML(part)
	if err != nil {
		return nil, partErr("part", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	names := map[string]string{}
	for len(names) < maxImages {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, partErr("persons", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "person" {
			// Longer names than Write takes are not real. An escape in
			// the file takes up to 7 bytes a character.
			if name, id := attr(se, "displayName"), threadID(attr(se, "id")); len(name) <= 7*maxAuthor && id != "" {
				if name = unescapeX(name); len(name) <= 4*maxAuthor {
					names[id] = name
				}
			}
		}
	}
	return names, nil
}

// threadID returns an ID in upper case, or "" for one too long to be real
// (they are GUIDs): IDs are kept while reading, outside the text budget.
func threadID(s string) string {
	if len(s) > maxThreadID {
		return ""
	}
	return strings.ToUpper(s)
}

type threadReader struct {
	out    []Thread
	byID   map[string]int // thread index by its first message's ID
	early  map[string][]earlyReply
	names  map[string]string
	posts  int
	budget int64
}

// earlyReply is a reply that stands before the message it replies to. It
// is a thread of its own until that message comes.
type earlyReply struct {
	at int    // its thread in out
	id string // its own ID, or ""
}

func (rd *threadReader) read(pkg *opc.Reader, part string) error {
	rc, err := pkg.OpenXML(part)
	if err != nil {
		return partErr("part", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var (
		se    xml.StartElement // the message being read
		open  bool
		inT   bool
		text  strings.Builder
		place Range
	)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return partErr("threaded comments", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch {
			case t.Name.Local == "threadedComment":
				ref, err := ParseRange(attr(t, "ref"))
				if err != nil {
					if err := d.Skip(); err != nil {
						return partErr("threaded comments", err)
					}
					continue
				}
				se, place, open = t.Copy(), ref, true
				text.Reset()
			case t.Name.Local == "text" && open:
				inT = true
			case open:
				// Mentions and extensions.
				if err := d.Skip(); err != nil {
					return partErr("threaded comments", err)
				}
			}
		case xml.CharData:
			if inT {
				if text.Len()+len(t) > maxCommentText {
					return fmt.Errorf("%w: a comment over %d bytes", ErrTooLarge, maxCommentText)
				}
				text.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "text":
				inT = false
			case "threadedComment":
				if !open {
					continue
				}
				open = false
				if rd.posts >= maxImages {
					return fmt.Errorf("%w: more than %d comments", ErrTooLarge, maxImages)
				}
				rd.posts++
				post := Post{Author: rd.names[threadID(attr(se, "personId"))], Text: unescapeX(text.String())}
				if dt := attr(se, "dT"); dt != "" {
					for _, layout := range []string{"2006-01-02T15:04:05.999999999", time.RFC3339Nano} {
						if at, err := time.Parse(layout, dt); err == nil {
							post.Date = at
							break
						}
					}
				}
				if rd.budget -= int64(len(post.Text) + len(post.Author)); rd.budget < 0 {
					return fmt.Errorf("%w: comment text", ErrTooLarge)
				}
				rd.add(post, place, threadID(attr(se, "id")), threadID(attr(se, "parentId")), xmlBool(attr(se, "done")))
			}
		}
	}
}

// add puts a message into its thread: a reply after the messages there,
// a first message before the replies that came ahead of it.
func (rd *threadReader) add(post Post, place Range, id, parent string, done bool) {
	if i, ok := rd.byID[parent]; ok && parent != "" {
		rd.out[i].Posts = append(rd.out[i].Posts, post)
		return
	}
	n := len(rd.out)
	t := Thread{Col: place.FromCol, Row: place.FromRow, Posts: []Post{post}, Done: done}
	if id != "" {
		rd.byID[id] = n
	}
	switch {
	case parent != "":
		if rd.early == nil {
			rd.early = map[string][]earlyReply{}
		}
		rd.early[parent] = append(rd.early[parent], earlyReply{n, id})
	case id != "":
		for _, e := range rd.early[id] {
			t.Posts = append(t.Posts, rd.out[e.at].Posts...)
			rd.out[e.at].Posts = nil
			if e.id != "" && e.id != id {
				rd.byID[e.id] = n
			}
		}
		delete(rd.early, id)
	}
	rd.out = append(rd.out, t)
}
