package xlsx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Comment is a cell comment (a note in Excel 365, which shows it when
// the pointer is over the cell).
type Comment struct {
	Col, Row int // 0-based
	Author   string
	// Text is the comment's text; rich text is read as plain text.
	// Excel starts a note with its author's name and a colon on the
	// first line; that is part of Text as read.
	Text string
}

// maxCommentText caps the text of one comment read (Excel allows 32767
// characters).
const maxCommentText = 1 << 20

// Comments returns the sheet's comments, in file order. Excel 365 saves a
// plain comment with each threaded one; it is returned too, with an Author
// that starts with "tc=" (see Threads for the messages themselves). The
// comments part is read on each call. Past 65,536
// comments, 1 MiB of text or author name in one, or Options.MaxPartSize bytes of text in
// all, Comments returns an error wrapping ErrTooLarge. On any error, the
// comments read before it are returned with it.
//
// A comments part belongs to one sheet. In a file whose sheets share so
// many comments, threads or drawing parts that reading them for each sheet
// means parsing 64 MiB again, only the first sheet referring to a part gets
// it: Comments, Threads and Images return ErrTooLarge for the others.
func (s *Sheet) Comments() ([]Comment, error) {
	pkg := s.wb.pkg
	rels, err := pkg.Rels(s.part)
	if err != nil {
		return nil, partErr("part", err)
	}
	// A sheet has one comments part; others are read too, once each,
	// sharing the limits.
	seen := map[string]bool{}
	var out []Comment
	budget := s.wb.maxPart
	for _, rel := range rels {
		if rel.External || !rel.HasType("/comments") || !pkg.Has(rel.Target) || seen[partKey(rel.Target)] {
			continue
		}
		seen[partKey(rel.Target)] = true
		if err := s.sharedPart(rel.Target); err != nil {
			return out, err
		}
		if out, err = readComments(pkg, rel.Target, out, &budget); err != nil {
			return out, err
		}
	}
	return out, nil
}

// readComments appends the comments of a comments part to out, at
// most maxImages in all; budget is the text bytes still allowed. Past a
// limit it returns ErrTooLarge.
func readComments(pkg *opc.Reader, part string, out []Comment, budget *int64) ([]Comment, error) {
	rc, err := pkg.OpenXML(part)
	if err != nil {
		return out, partErr("part", err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var (
		authors []string     // the first maxImages
		nauthor int          // all of them
		longBy  map[int]bool // authors with names over the limit
		author  *strings.Builder
		cur     *Comment
		text    strings.Builder
		inT     bool
		skip    int // inside rPh (phonetic text)
	)
	fail := func(err error) ([]Comment, error) {
		return out, partErr("comments", err)
	}
	// add appends text to b within the limit for one comment.
	add := func(b *strings.Builder, t []byte) error {
		if b.Len()+len(t) > maxCommentText {
			return fmt.Errorf("%w: a comment over %d bytes", ErrTooLarge, maxCommentText)
		}
		b.Write(t)
		return nil
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "author":
				if cur == nil {
					author = &strings.Builder{}
				}
			case "comment":
				ref, err := ParseRange(attr(t, "ref"))
				if err != nil {
					if err := d.Skip(); err != nil {
						return fail(err)
					}
					continue
				}
				if len(out) >= maxImages {
					return out, fmt.Errorf("%w: more than %d comments", ErrTooLarge, maxImages)
				}
				cur = &Comment{Col: ref.FromCol, Row: ref.FromRow}
				if id, err := strconv.Atoi(attr(t, "authorId")); err == nil && id >= 0 && id < nauthor {
					if id >= len(authors) {
						return out, fmt.Errorf("%w: more than %d comment authors", ErrTooLarge, maxImages)
					}
					if longBy[id] {
						return out, fmt.Errorf("%w: a comment author's name over %d bytes", ErrTooLarge, maxCommentText)
					}
					cur.Author = authors[id]
				}
				text.Reset()
			case "rPh":
				skip++
			case "t":
				inT = skip == 0
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "author":
				if author != nil {
					if nauthor++; len(authors) < maxImages {
						authors = append(authors, unescapeX(author.String()))
					}
					author = nil
				}
			case "comment":
				if cur != nil {
					cur.Text = unescapeX(text.String())
					if *budget -= int64(len(cur.Text) + len(cur.Author)); *budget < 0 {
						return out, fmt.Errorf("%w: comment text", ErrTooLarge)
					}
					out = append(out, *cur)
					cur = nil
				}
			case "rPh":
				skip--
			case "t":
				inT = false
			}
		case xml.CharData:
			switch {
			case author != nil:
				if add(author, t) != nil {
					// An error only when a comment has this author.
					if longBy == nil {
						longBy = map[int]bool{}
					}
					longBy[nauthor] = true
				}
			case cur != nil && inT:
				if err := add(&text, t); err != nil {
					return out, err
				}
			}
		}
	}
	return out, nil
}

// AddComment adds a comment (an Excel note) to a cell. A cell has at
// most one comment, a sheet at most 65,536, and Text at most 32,767
// characters; AddComment returns an error past that.
func (s *SheetWriter) AddComment(c Comment) error {
	if s.w.closed {
		return ErrClosed
	}
	if c.Col < 0 || c.Col >= MaxCols || c.Row < 0 || c.Row >= MaxRows {
		return fmt.Errorf("xlsx: comment cell %d,%d out of range", c.Col, c.Row)
	}
	if len(s.comments) >= maxImages {
		return fmt.Errorf("%w: too many comments", ErrTooLarge)
	}
	if utf16Len(c.Text) > 32767 {
		return errors.New("xlsx: comment longer than 32767 characters")
	}
	cell := [2]int{c.Col, c.Row}
	if s.commented[cell] {
		return fmt.Errorf("xlsx: cell %s already has a comment", CellName(c.Col, c.Row))
	}
	if s.commented == nil {
		s.commented = map[[2]int]bool{}
	}
	s.commented[cell] = true
	s.comments = append(s.comments, c)
	return nil
}

// writeComments writes the sheet's comments part and the VML drawing
// Excel needs to show them, and returns their part names. Shape IDs come
// from blocks of 1024 numbered across the workbook.
func (s *SheetWriter) writeComments(p *opc.Writer, n int) (comments, vml string, err error) {
	comments = fmt.Sprintf("xl/comments%d.xml", n)
	vml = fmt.Sprintf("xl/drawings/vmlDrawing%d.vml", n)
	cs := append([]Comment(nil), s.comments...)
	// Excel lists comments by row, then column.
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].Row != cs[j].Row {
			return cs[i].Row < cs[j].Row
		}
		return cs[i].Col < cs[j].Col
	})
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<comments xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><authors>`)
	authors := map[string]int{}
	for _, c := range cs {
		if _, ok := authors[c.Author]; !ok {
			authors[c.Author] = len(authors)
			b.WriteString("<author>" + escapeCellText(c.Author) + "</author>")
		}
	}
	b.WriteString("</authors><commentList>")
	for _, c := range cs {
		fmt.Fprintf(&b, `<comment ref="%s" authorId="%d"><text><t xml:space="preserve">%s</t></text></comment>`,
			CellName(c.Col, c.Row), authors[c.Author], escapeCellText(c.Text))
	}
	b.WriteString("</commentList></comments>")
	if err := create(p, comments, "application/vnd.openxmlformats-officedocument.spreadsheetml.comments+xml", b.Bytes()); err != nil {
		return "", "", err
	}

	// Block k holds shapes k*1024+1 to k*1024+1023, as Excel numbers
	// them.
	first := s.w.shapeBlocks + 1
	blocks := (len(cs) + 1022) / 1023
	s.w.shapeBlocks += blocks
	b.Reset()
	b.WriteString(`<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office" xmlns:x="urn:schemas-microsoft-com:office:excel">`)
	ids := make([]string, blocks)
	for i := range ids {
		ids[i] = fmt.Sprint(first + i)
	}
	fmt.Fprintf(&b, `<o:shapelayout v:ext="edit"><o:idmap v:ext="edit" data="%s"/></o:shapelayout>`, strings.Join(ids, ","))
	b.WriteString(`<v:shapetype id="_x0000_t202" coordsize="21600,21600" o:spt="202" path="m,l,21600r21600,l21600,xe"><v:stroke joinstyle="miter"/><v:path gradientshapeok="t" o:connecttype="rect"/></v:shapetype>`)
	for i, c := range cs {
		id := (first+i/1023)*1024 + i%1023 + 1
		top := max(c.Row-1, 0)
		fmt.Fprintf(&b, `<v:shape id="_x0000_s%d" type="#_x0000_t202" style="position:absolute;margin-left:59.25pt;margin-top:1.5pt;width:108pt;height:59.25pt;z-index:%d;visibility:hidden" fillcolor="#ffffe1" o:insetmode="auto">`, id, i+1)
		b.WriteString(`<v:fill color2="#ffffe1"/><v:shadow on="t" color="black" obscured="t"/><v:path o:connecttype="none"/><v:textbox style="mso-direction-alt:auto"><div style="text-align:left"></div></v:textbox>`)
		fmt.Fprintf(&b, `<x:ClientData ObjectType="Note"><x:MoveWithCells/><x:SizeWithCells/><x:Anchor>%d, 15, %d, 10, %d, 15, %d, 4</x:Anchor><x:AutoFill>False</x:AutoFill><x:Row>%d</x:Row><x:Column>%d</x:Column></x:ClientData></v:shape>`,
			min(c.Col+1, MaxCols-1), top, min(c.Col+3, MaxCols-1), min(top+4, MaxRows-1), c.Row, c.Col)
	}
	b.WriteString(`</xml>`)
	if err := create(p, vml, "application/vnd.openxmlformats-officedocument.vmlDrawing", b.Bytes()); err != nil {
		return "", "", err
	}
	return comments, vml, nil
}
