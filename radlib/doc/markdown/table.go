package markdown

import "bytes"

type cell struct {
	text []byte
	src  int    // source offset of text[0]
	m    []span // text offset -> source offset (more than one span after "\\|")
}

// splitRow splits a table row on unescaped pipes. A leading and a
// trailing pipe are optional. "\|" becomes "|" in the cell text.
func splitRow(line []byte, src int) (cells []cell, pipes bool) {
	i := 0
	for i < len(line) && isSpaceOrTab(line[i]) {
		i++
	}
	end := len(line)
	for end > i && (isSpaceOrTab(line[end-1]) || line[end-1] == '\n' || line[end-1] == '\r') {
		end--
	}
	if i < end && line[i] == '|' {
		i++
		pipes = true
	}
	trailing := false
	if end > i && line[end-1] == '|' && (end-2 < i || line[end-2] != '\\') {
		end--
		trailing = true
		pipes = true
	}
	if i >= end && pipes {
		return nil, pipes // a lone pipe has no cells
	}
	start := i
	var cur []byte
	// esc holds, for each "|" in cur that came from "\\|", its cur
	// offset and the source offset of its backslash. A cell's content map gets
	// two spans per escape: the "|" maps to the backslash and the byte
	// after it to the byte after the "|", so a range over the "|" covers
	// "\\|" and later offsets are not one byte early (radlib-go #223).
	var esc []span
	flush := func(at int) {
		t := cur
		lead := 0
		for lead < len(t) && isSpaceOrTab(t[lead]) {
			lead++
		}
		t = bytes.TrimRight(t[lead:], " \t")
		c := cell{text: append([]byte(nil), t...), src: src + start + lead}
		c.m = []span{{0, c.src}}
		add := func(s span) {
			if last := &c.m[len(c.m)-1]; last.at == s.at {
				*last = s
				return
			}
			c.m = append(c.m, s)
		}
		for _, e := range esc {
			at := e.at - lead // lead is spaces, so e.at >= lead
			add(span{at, e.src})
			add(span{at + 1, e.src + 2})
		}
		cells = append(cells, c)
		cur, esc = cur[:0], esc[:0]
	}
	for i < end {
		c := line[i]
		if c == '\\' && i+1 < end && line[i+1] == '|' {
			esc = append(esc, span{len(cur), src + i})
			cur = append(cur, '|')
			i += 2
			continue
		}
		if c == '|' {
			flush(i)
			pipes = true
			i++
			start = i
			continue
		}
		cur = append(cur, c)
		i++
	}
	if len(cur) > 0 || !trailing || len(cells) == 0 {
		flush(i)
	}
	return cells, pipes
}

func parseAlign(c []byte) (Align, bool) {
	if len(c) == 0 {
		return 0, false
	}
	left, right := c[0] == ':', c[len(c)-1] == ':'
	inner := c
	if left {
		inner = inner[1:]
	}
	if right && len(inner) > 0 {
		inner = inner[:len(inner)-1]
	}
	if len(inner) == 0 {
		return 0, false
	}
	for _, b := range inner {
		if b != '-' {
			return 0, false
		}
	}
	switch {
	case left && right:
		return AlignCenter, true
	case left:
		return AlignLeft, true
	case right:
		return AlignRight, true
	}
	return AlignNone, true
}

func (p *blockParser) tryTable(para *Node, rest []byte) bool {
	delims, dpipes := splitRow(rest, 0)
	if len(delims) == 0 {
		return false
	}
	aligns := make([]Align, len(delims))
	for i, d := range delims {
		a, ok := parseAlign(d.text)
		if !ok {
			return false
		}
		aligns[i] = a
	}
	content := para.content
	if len(content) == 0 {
		return false
	}
	body := content[:len(content)-1] // drop the final newline
	lastStart := bytes.LastIndexByte(body, '\n') + 1
	headerLine := body[lastStart:]
	hsrc := mapOffset(para.contentMap, lastStart)
	header, hpipes := splitRow(headerLine, hsrc)
	if len(header) != len(delims) || (!dpipes && !hpipes) {
		return false
	}
	p.spend(2+len(header)*blockCost(TableCell), p.lineStart+p.nextNonspace)
	p.closeUnmatched()
	t := &Node{Kind: Table, open: true, Align: aligns, Start: hsrc, Line: para.Line + bytes.Count(body[:lastStart], []byte{'\n'})}
	if lastStart == 0 {
		para.InsertAfter(t)
		para.Unlink()
		p.tip = t
	} else {
		para.content = content[:lastStart]
		para.End = hsrc - 1
		p.finalize(para, p.lineNum-1)
		p.tip.AppendChild(t)
		p.tip = t
	}
	t.AppendChild(p.tableRow(header, len(aligns), aligns, hsrc, t.Line))
	t.End = p.lineStart + len(p.line)
	p.advanceOffset(len(p.line)-p.offset, false)
	p.tableStarted = true
	return true
}

func (p *blockParser) tableRow(cells []cell, n int, aligns []Align, start, line int) *Node {
	row := &Node{Kind: TableRow, Start: start, Line: line}
	for i := 0; i < n; i++ {
		c := &Node{Kind: TableCell, Line: line, Align: aligns[i : i+1]}
		if i < len(cells) {
			c.content = cells[i].text
			c.contentMap = cells[i].m
			c.Start = cells[i].src
			c.End = mapOffset(c.contentMap, len(cells[i].text))
		} else {
			c.Start, c.End = row.Start, row.Start
		}
		row.AppendChild(c)
		row.End = max(row.End, c.End)
	}
	return row
}

func (p *blockParser) addTableRow(t *Node) {
	line := p.line[min(p.offset, len(p.line)):]
	cells, _ := splitRow(line, p.lineStart+p.offset)
	if pad := len(t.Align) - len(cells); pad > 0 {
		if pad > p.maxPadded-p.padded {
			// Over the padding budget: the table ends here and the
			// line starts a paragraph, so a hostile table of many
			// columns and short rows stays linear in the input.
			p.padCut = true
			p.addChild(Paragraph, p.offset)
			p.advanceNextNonspace()
			p.addLine()
			return
		}
		p.padded += pad
	}
	p.spend(1+len(t.Align)*blockCost(TableCell), p.lineStart+p.offset)
	row := p.tableRow(cells, len(t.Align), t.Align, p.lineStart+p.offset, p.lineNum)
	row.End = p.lineStart + len(p.line)
	t.AppendChild(row)
	t.End = row.End
}

// mapOffset converts a content offset to a source offset.
func mapOffset(m []span, at int) int {
	if len(m) == 0 {
		return 0
	}
	lo, hi := 0, len(m)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if m[mid].at <= at {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return m[lo].src + at - m[lo].at
}
