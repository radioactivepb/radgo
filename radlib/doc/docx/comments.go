package docx

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

const (
	commentStarted = 1 << iota
	commentEnded

	// maxPending bounds the comment markers kept between paragraphs.
	maxPending = 1024
	// maxComments bounds the comment IDs a document may use; markers and
	// comments past it are ignored (Document.Comments says so).
	maxComments = 1 << 16
	// maxTextBoxDepth is how deep text boxes nest before deeper ones
	// are skipped (Word allows none inside another).
	maxTextBoxDepth = 8
)

// commentID returns the Document.Comments ID for a file's comment ID,
// numbering new ones in order, or 0 past maxComments.
func (rd *reader) commentID(fileID string) int {
	if id, ok := rd.commentIDs[fileID]; ok {
		return id
	}
	if rd.commentIDs == nil {
		rd.commentIDs = map[string]int{}
		rd.commentState = map[int]uint8{}
	}
	if len(rd.commentIDs) >= maxComments {
		return 0
	}
	id := len(rd.commentIDs) + 1
	rd.commentIDs[fileID] = id
	return id
}

// commentMarker returns the marker run of a commentRangeStart or
// commentRangeEnd element.
func (rd *reader) commentMarker(e *elem) (Run, bool) {
	fid := e.attr("id")
	if fid == "" {
		return Run{}, false
	}
	id := rd.commentID(fid)
	if id == 0 {
		return Run{}, false
	}
	if e.name == "commentRangeStart" {
		rd.commentState[id] |= commentStarted
		return Run{CommentStart: id}, true
	}
	rd.commentState[id] |= commentEnded
	return Run{CommentEnd: id}, true
}

// commentReference reads the mark Word puts after a comment's range. A
// comment with no range is anchored at the mark; one whose range has not
// ended ends here.
func (rd *reader) commentReference(e *elem, ctx *paraCtx, link string) {
	fid := e.attr("id")
	if fid == "" {
		return
	}
	id := rd.commentID(fid)
	if id == 0 {
		return
	}
	st := rd.commentState[id]
	if st&commentStarted == 0 {
		ctx.pushMarker(Run{CommentStart: id, Link: link})
	}
	if st&commentEnded == 0 {
		ctx.pushMarker(Run{CommentEnd: id, Link: link})
	}
	rd.commentState[id] = commentStarted | commentEnded
}

// textBoxes reads the text boxes of a drawing or VML shape: each
// txbxContent not inside another one becomes a TextBox run.
func (rd *reader) textBoxes(e *elem, ctx *paraCtx, base Run) {
	if ctx.inInstr() {
		return
	}
	var walk func(e *elem)
	walk = func(e *elem) {
		for _, k := range e.kids {
			if k.name != "txbxContent" {
				walk(k)
				continue
			}
			if rd.tbDepth >= maxTextBoxDepth {
				continue
			}
			rd.tbDepth++
			blocks := rd.blocks(k, ctx.rels)
			rd.tbDepth--
			ctx.pushMarker(Run{TextBox: &TextBox{Blocks: blocks}, Link: base.Link})
		}
	}
	walk(e)
}

// readComments reads the comments part into Document.Comments.
func (rd *reader) readComments(part string) {
	root, err := rd.tree(part)
	if err != nil {
		return
	}
	cs := root.child("comments")
	if cs == nil {
		return
	}
	rels, _ := rd.pkg.Rels(part)
	relMap := map[string]opc.Rel{}
	for _, r := range rels {
		relMap[r.ID] = r
	}
	out := map[int]*Comment{}
	for _, c := range cs.kids {
		if c.name != "comment" || c.attr("id") == "" {
			continue
		}
		id := rd.commentID(c.attr("id"))
		if _, dup := out[id]; dup || id == 0 {
			continue
		}
		cm := &Comment{Author: c.attr("author"), Initials: c.attr("initials")}
		if d := c.attr("date"); d != "" {
			if t, err := time.Parse(time.RFC3339, d); err == nil {
				cm.Date = t
			} else if t, err := time.Parse("2006-01-02T15:04:05", d); err == nil {
				cm.Date = t
			}
		}
		cm.Blocks = rd.blocks(c, relMap)
		out[id] = cm
	}
	// Anchors in comments themselves are not comments of the document.
	rd.pending = nil
	if len(out) > 0 {
		rd.doc.Comments = out
	}
}

// Writing.

const ctComments = "application/vnd.openxmlformats-officedocument.wordprocessingml.comments+xml"

// commentMarks writes the comment markers of a run: a range start, and a
// range end with its reference mark. Markers of comments the document
// does not have are left out: Word refuses a reference to a missing
// comment.
func (dw *docWriter) commentMarks(b *bytes.Buffer, r Run) {
	if dw.doc.Comments[r.CommentStart] == nil {
		r.CommentStart = 0
	}
	if dw.doc.Comments[r.CommentEnd] == nil {
		r.CommentEnd = 0
	}
	if r.CommentStart != 0 {
		fmt.Fprintf(b, `<w:commentRangeStart w:id="%d"/>`, r.CommentStart)
	}
	if r.CommentEnd != 0 {
		fmt.Fprintf(b, `<w:commentRangeEnd w:id="%d"/><w:r><w:commentReference w:id="%d"/></w:r>`, r.CommentEnd, r.CommentEnd)
	}
}

// comments writes the comments part.
func (dw *docWriter) comments(b *bytes.Buffer) {
	b.WriteString(xmlHead + `<w:comments ` + nsDecl + `>`)
	saved := dw.part
	dw.part, dw.noMarks = "word/comments.xml", true
	for _, id := range sortedCommentIDs(dw.doc.Comments) {
		c := dw.doc.Comments[id]
		if c == nil {
			continue
		}
		fmt.Fprintf(b, `<w:comment w:id="%d" w:author="%s"`, id, esc(c.Author))
		if !c.Date.IsZero() {
			fmt.Fprintf(b, ` w:date="%s"`, c.Date.UTC().Format("2006-01-02T15:04:05Z"))
		}
		if c.Initials != "" {
			fmt.Fprintf(b, ` w:initials="%s"`, esc(c.Initials))
		}
		b.WriteString(">")
		blocks := c.Blocks
		if len(blocks) == 0 {
			blocks = []Block{&Paragraph{}}
		}
		for i, bl := range blocks {
			p, ok := bl.(*Paragraph)
			if !ok || i > 0 {
				dw.blocks(b, []Block{bl})
				continue
			}
			// The comment's mark comes first in its first paragraph.
			var pb bytes.Buffer
			dw.paragraph(&pb, p)
			s := pb.String()
			const mark = `<w:r><w:annotationRef/></w:r>`
			if k := strings.Index(s, "</w:pPr>"); k >= 0 {
				s = s[:k+8] + mark + s[k+8:]
			} else {
				s = "<w:p>" + mark + s[5:]
			}
			b.WriteString(s)
		}
		b.WriteString("</w:comment>")
	}
	b.WriteString("</w:comments>")
	dw.part, dw.noMarks = saved, false
}

func sortedCommentIDs(m map[int]*Comment) []int {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}
