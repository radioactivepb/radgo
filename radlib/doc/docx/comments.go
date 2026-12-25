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
func (rd *reader) textBoxes(e *elem, ctx *paraCtx, base Run, fallback *elem) {
	if ctx.inInstr() {
		return
	}
	// A drawing or shape with one text box gives the box its place and
	// size; the boxes of a group do not have their own.
	var shape TextBox
	if countTextBoxes(e) == 1 {
		var th themed
		shape, th = boxGeometry(e)
		if pict := fallback.child("pict"); pict != nil && (th.fill || th.line) && countTextBoxes(pict) == 1 {
			vml := vmlBox(pict)
			if th.fill {
				shape.Fill = vml.Fill
			}
			if th.line {
				shape.Outline, shape.NoOutline = vml.Outline, vml.NoOutline
			}
		}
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
			box := shape
			if box.Float != nil {
				f := *box.Float
				box.Float = &f
			}
			box.Blocks = blocks
			ctx.pushMarker(Run{TextBox: &box, Link: base.Link})
		}
	}
	walk(e)
}

// readComments reads the comments part into Document.Comments and
// returns the comment IDs by the paraId of their last paragraph.
func (rd *reader) readComments(part string) map[string]int {
	root, err := rd.tree(part)
	if err != nil {
		return nil
	}
	cs := root.child("comments")
	if cs == nil {
		return nil
	}
	rels, _ := rd.pkg.Rels(part)
	relMap := map[string]opc.Rel{}
	for _, r := range rels {
		relMap[r.ID] = r
	}
	out := map[int]*Comment{}
	paraIDs := map[string]int{}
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
		if pid := lastParaID(c); pid != "" {
			paraIDs[pid] = id
		}
	}
	// Anchors in comments themselves are not comments of the document.
	rd.pending = nil
	if len(out) > 0 {
		rd.doc.Comments = out
	}
	return paraIDs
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
	if id := r.CommentStart; id != 0 {
		fmt.Fprintf(b, `<w:commentRangeStart w:id="%d"/>`, id)
		// Replies without markers of their own cover the same text.
		// Once, however often the comment is marked.
		if dw.thread.unstarted[id] {
			for _, re := range dw.thread.unmarked[id] {
				fmt.Fprintf(b, `<w:commentRangeStart w:id="%d"/>`, re)
			}
			delete(dw.thread.unstarted, id)
		}
	}
	if id := r.CommentEnd; id != 0 {
		end := func(id int) {
			fmt.Fprintf(b, `<w:commentRangeEnd w:id="%d"/><w:r><w:commentReference w:id="%d"/></w:r>`, id, id)
		}
		end(id)
		if !dw.thread.unstarted[id] {
			for _, re := range dw.thread.unmarked[id] {
				end(re)
			}
			delete(dw.thread.unmarked, id)
		}
	}
}

// commentThreads is what Write needs to know about replies.
type commentThreads struct {
	// root is each reply's first comment, the one Word files it under.
	root map[int]int
	// unmarked lists, for a first comment, the replies that no run marks;
	// unstarted holds those comments until their range starts.
	unmarked  map[int][]int
	unstarted map[int]bool
}

// commentRoots returns the first comment of each reply. A reply in, or to
// one in, a chain that returns to itself has none and is not listed.
func commentRoots(comments map[int]*Comment) map[int]int {
	roots := map[int]int{}
	resolved := map[int]int{}
	for id := range comments {
		var chain []int
		seen := map[int]bool{}
		cur, top := id, 0
		for {
			if r, ok := resolved[cur]; ok {
				top = r
				break
			}
			c := comments[cur]
			if c == nil || seen[cur] {
				break
			}
			seen[cur] = true
			chain = append(chain, cur)
			if c.Parent == 0 || comments[c.Parent] == nil {
				top = cur
				break
			}
			cur = c.Parent
		}
		for _, x := range chain {
			resolved[x] = top
		}
		if top != 0 && top != id && comments[id] != nil {
			roots[id] = top
		}
	}
	return roots
}

// commentThreads resolves the replies of d and finds those without
// markers.
func (d *Document) commentThreads() commentThreads {
	t := commentThreads{root: commentRoots(d.Comments), unmarked: map[int][]int{}, unstarted: map[int]bool{}}
	if len(t.root) == 0 {
		return t
	}
	marked := map[int]bool{}
	markedIn(d.Blocks, marked, 0)
	for _, notes := range []map[int][]Block{d.Footnotes, d.Endnotes} {
		for id, blocks := range notes {
			if id > 0 {
				markedIn(blocks, marked, 0)
			}
		}
	}
	replies := make([]int, 0, len(t.root))
	for id := range t.root {
		replies = append(replies, id)
	}
	sort.Ints(replies)
	for _, id := range replies {
		if !marked[id] {
			t.unmarked[t.root[id]] = append(t.unmarked[t.root[id]], id)
			t.unstarted[t.root[id]] = true
		}
	}
	return t
}

// markedIn records the comments that runs of blocks mark, leaving out text
// boxes, whose markers are not written.
func markedIn(blocks []Block, marked map[int]bool, depth int) {
	if depth > 64 {
		return
	}
	for _, bl := range blocks {
		switch x := bl.(type) {
		case *Paragraph:
			for _, r := range x.Runs {
				if r.CommentStart != 0 {
					marked[r.CommentStart] = true
				}
				if r.CommentEnd != 0 {
					marked[r.CommentEnd] = true
				}
			}
		case *Table:
			for _, row := range x.Rows {
				for _, c := range row.Cells {
					markedIn(c.Blocks, marked, depth+1)
				}
			}
		}
	}
}

const (
	ctCommentsEx  = "application/vnd.openxmlformats-officedocument.wordprocessingml.commentsExtended+xml"
	relCommentsEx = "http://schemas.microsoft.com/office/2011/relationships/commentsExtended"
	nsW14         = "http://schemas.microsoft.com/office/word/2010/wordml"
	nsW15         = "http://schemas.microsoft.com/office/word/2012/wordml"
)

// comments writes the comments part, and into ex the commentsExtended
// part ([MS-DOCX] 2.5.3) when the document has replies or resolved
// comments.
func (dw *docWriter) comments(b, ex *bytes.Buffer) {
	threaded := len(dw.thread.root) > 0
	for _, c := range dw.doc.Comments {
		threaded = threaded || c != nil && c.Done
	}
	b.WriteString(xmlHead + `<w:comments ` + nsDecl)
	if threaded {
		b.WriteString(` xmlns:w14="` + nsW14 + `" mc:Ignorable="w14"`)
	}
	b.WriteString(">")
	saved := dw.part
	dw.part, dw.noMarks, dw.flat = "word/comments.xml", true, true
	var ids []int
	// paraIds tie a comment to its entry in commentsExtended.
	paraID := map[int]string{}
	for _, id := range sortedCommentIDs(dw.doc.Comments) {
		c := dw.doc.Comments[id]
		if c == nil {
			continue
		}
		ids = append(ids, id)
		paraID[id] = fmt.Sprintf("%08X", 0x10000000+len(ids))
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
		// Word identifies a comment by its last paragraph's paraId; when
		// the comment does not end with a plain paragraph, one is added.
		last := -1
		if threaded {
			if p, ok := blocks[len(blocks)-1].(*Paragraph); ok && !hasTextBox(p) {
				last = len(blocks) - 1
			}
		}
		for i, bl := range blocks {
			if i == last {
				dw.paraID = paraID[id]
			}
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
				k = strings.IndexByte(s, '>') + 1
				s = s[:k] + mark + s[k:]
			}
			b.WriteString(s)
			dw.textBoxes(b, p)
		}
		if threaded && last < 0 {
			b.WriteString(`<w:p w14:paraId="` + paraID[id] + `"/>`)
		}
		b.WriteString("</w:comment>")
	}
	b.WriteString("</w:comments>")
	dw.part, dw.noMarks, dw.flat = saved, false, false
	if !threaded {
		return
	}
	ex.WriteString(xmlHead + `<w15:commentsEx xmlns:w15="` + nsW15 + `" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" mc:Ignorable="w15">`)
	for _, id := range ids {
		ex.WriteString(`<w15:commentEx w15:paraId="` + paraID[id] + `"`)
		if root := dw.thread.root[id]; root != 0 && paraID[root] != "" {
			ex.WriteString(` w15:paraIdParent="` + paraID[root] + `"`)
		}
		done := "0"
		if dw.doc.Comments[id].Done {
			done = "1"
		}
		ex.WriteString(` w15:done="` + done + `"/>`)
	}
	ex.WriteString("</w15:commentsEx>")
}

func hasTextBox(p *Paragraph) bool {
	for _, r := range p.Runs {
		if r.TextBox != nil {
			return true
		}
	}
	return false
}

// readCommentsExtended sets the replies and resolved state of the comments
// read, from the commentsExtended part; paraIDs maps the paraId of each
// comment's last paragraph to its ID.
func (rd *reader) readCommentsExtended(part string, paraIDs map[string]int) {
	root, err := rd.tree(part)
	if err != nil {
		return
	}
	for _, e := range root.path("commentsEx").children() {
		if e.name != "commentEx" {
			continue
		}
		id := paraIDs[strings.ToUpper(e.attr("paraId"))]
		c := rd.doc.Comments[id]
		if c == nil {
			continue
		}
		c.Done = xmlTrue(e.attr("done"))
		if parent := paraIDs[strings.ToUpper(e.attr("paraIdParent"))]; parent != id && rd.doc.Comments[parent] != nil {
			c.Parent = parent
		}
	}
	// A program following Parent must reach a first comment.
	roots := commentRoots(rd.doc.Comments)
	for id, c := range rd.doc.Comments {
		if roots[id] == 0 {
			c.Parent = 0
		}
	}
}

// lastParaID returns the paraId of the last paragraph below e.
func lastParaID(e *elem) string {
	for i := len(e.kids) - 1; i >= 0; i-- {
		k := e.kids[i]
		if k.name == "p" {
			return strings.ToUpper(k.attr("paraId"))
		}
		if id := lastParaID(k); id != "" {
			return id
		}
	}
	return ""
}

func sortedCommentIDs(m map[int]*Comment) []int {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}
