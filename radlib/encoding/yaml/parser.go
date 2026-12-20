package yaml

import "strings"

// The parser turns tokens into events with libyaml's state machine,
// adjusted to YAML 1.2 (bare documents after "...", empty keys in flow
// mappings, directive rules).

type eventType int

const (
	eNone eventType = iota
	eStreamStart
	eStreamEnd
	eDocumentStart
	eDocumentEnd
	eAlias
	eScalar
	eSequenceStart
	eSequenceEnd
	eMappingStart
	eMappingEnd
)

type event struct {
	typ        eventType
	start, end Mark
	anchor     string
	tag        string // resolved tag; "" for none, "!" for the non-specific tag
	value      string
	implicit   bool // document start/end without marker
	style      ScalarStyle
	flow       bool
}

type parseState int

const (
	psStreamStart parseState = iota
	psImplicitDocumentStart
	psDocumentStart
	psDocumentContent
	psDocumentEnd
	psBlockNode
	psBlockSequenceFirstEntry
	psBlockSequenceEntry
	psIndentlessSequenceEntry
	psBlockMappingFirstKey
	psBlockMappingKey
	psBlockMappingValue
	psFlowSequenceFirstEntry
	psFlowSequenceEntry
	psFlowSequenceEntryMappingKey
	psFlowSequenceEntryMappingValue
	psFlowSequenceEntryMappingEnd
	psFlowMappingFirstKey
	psFlowMappingKey
	psFlowMappingValue
	psFlowMappingEmptyValue
	psEnd
)

type parser struct {
	s      scanner
	state  parseState
	states []parseState
	tags   map[string]string // tag handles of the current document
	done   bool

	// lastDocExplicitEnd: the previous document ended with "...", so a
	// bare document or directives may follow.
	lastDocExplicitEnd bool
	docStartLine       int // line of the current document's "---"
	depth              int
	pushPairStart      bool // "[ : x ]": the empty key is still to come
}

func newParser(src []rune) *parser {
	return &parser{s: scanner{src: src}}
}

func (p *parser) fail(m Mark, msg string) {
	p.s.fail(m, "%s", msg)
}

func (p *parser) push(st parseState) {
	p.states = append(p.states, st)
	if len(p.states) > 2*maxDepth+16 {
		p.fail(p.s.mark, "collections nested too deeply")
	}
}

func (p *parser) pop() parseState {
	st := p.states[len(p.states)-1]
	p.states = p.states[:len(p.states)-1]
	return st
}

// next returns the next event; after the stream end it returns eNone.
func (p *parser) next() event {
	if p.done {
		return event{}
	}
	e := p.step()
	if e.typ == eStreamEnd {
		p.done = true
	}
	return e
}

func (p *parser) step() event {
	switch p.state {
	case psStreamStart:
		t := p.s.next()
		if t.typ != tStreamStart {
			p.fail(t.start, "did not find expected <stream-start>")
		}
		p.state = psImplicitDocumentStart
		p.lastDocExplicitEnd = true
		return event{typ: eStreamStart, start: t.start, end: t.end}
	case psImplicitDocumentStart:
		return p.documentStart(true)
	case psDocumentStart:
		return p.documentStart(false)
	case psDocumentContent:
		return p.documentContent()
	case psDocumentEnd:
		return p.documentEnd()
	case psBlockNode:
		return p.node(true, false)
	case psBlockSequenceFirstEntry:
		return p.blockSequenceEntry(true)
	case psBlockSequenceEntry:
		return p.blockSequenceEntry(false)
	case psIndentlessSequenceEntry:
		return p.indentlessSequenceEntry()
	case psBlockMappingFirstKey:
		return p.blockMappingKey(true)
	case psBlockMappingKey:
		return p.blockMappingKey(false)
	case psBlockMappingValue:
		return p.blockMappingValue()
	case psFlowSequenceFirstEntry:
		return p.flowSequenceEntry(true)
	case psFlowSequenceEntry:
		return p.flowSequenceEntry(false)
	case psFlowSequenceEntryMappingKey:
		return p.flowSequenceEntryMappingKey()
	case psFlowSequenceEntryMappingValue:
		return p.flowSequenceEntryMappingValue()
	case psFlowSequenceEntryMappingEnd:
		t := p.s.peek()
		p.state = psFlowSequenceEntry
		return event{typ: eMappingEnd, start: t.start, end: t.start}
	case psFlowMappingFirstKey:
		return p.flowMappingKey(true)
	case psFlowMappingKey:
		return p.flowMappingKey(false)
	case psFlowMappingValue:
		return p.flowMappingValue(false)
	case psFlowMappingEmptyValue:
		return p.flowMappingValue(true)
	}
	return event{}
}

func (p *parser) documentStart(implicit bool) event {
	t := p.s.peek()
	if !implicit || p.lastDocExplicitEnd {
		for t.typ == tDocumentEnd {
			p.s.next()
			t = p.s.peek()
			p.lastDocExplicitEnd = true
		}
	}
	switch {
	case t.typ == tStreamEnd:
		p.state = psEnd
		tt := p.s.next()
		return event{typ: eStreamEnd, start: tt.start, end: tt.end}
	case implicit && t.typ != tVersionDirective && t.typ != tTagDirective && t.typ != tReservedDirective && t.typ != tDocumentStart:
		p.defaultTags()
		p.push(psDocumentEnd)
		p.state = psBlockNode
		p.docStartLine = -1
		return event{typ: eDocumentStart, start: t.start, end: t.start, implicit: true}
	}
	if (t.typ == tVersionDirective || t.typ == tTagDirective || t.typ == tReservedDirective) && !p.lastDocExplicitEnd {
		p.fail(t.start, "directives must follow a document end marker \"...\"")
	}
	start := t.start
	p.directives()
	t = p.s.peek()
	if t.typ != tDocumentStart {
		p.fail(t.start, "did not find expected <document start>")
	}
	tt := p.s.next()
	p.docStartLine = tt.start.Line
	p.push(psDocumentEnd)
	p.state = psDocumentContent
	return event{typ: eDocumentStart, start: start, end: tt.end}
}

func (p *parser) defaultTags() {
	p.tags = map[string]string{"!": "!", "!!": "tag:yaml.org,2002:"}
}

func (p *parser) directives() {
	p.defaultTags()
	seenVersion := false
	custom := map[string]bool{}
	for {
		t := p.s.peek()
		switch t.typ {
		case tVersionDirective:
			if seenVersion {
				p.fail(t.start, "found duplicate %YAML directive")
			}
			if t.major != 1 {
				p.fail(t.start, "found incompatible YAML document")
			}
			seenVersion = true
		case tTagDirective:
			if custom[t.handle] {
				p.fail(t.start, "found duplicate %TAG directive")
			}
			custom[t.handle] = true
			p.tags[t.handle] = t.value
		case tReservedDirective:
		default:
			return
		}
		p.s.next()
	}
}

func (p *parser) documentContent() event {
	t := p.s.peek()
	switch t.typ {
	case tVersionDirective, tTagDirective, tReservedDirective, tDocumentStart, tDocumentEnd, tStreamEnd:
		p.state = p.pop()
		return p.emptyScalar(t.start)
	}
	if (t.typ == tBlockMappingStart || t.typ == tBlockSequenceStart) && t.start.Line == p.docStartLine {
		p.fail(t.start, "a block collection cannot start on the \"---\" line")
	}
	return p.node(true, false)
}

func (p *parser) documentEnd() event {
	t := p.s.peek()
	start, end := t.start, t.start
	implicit := true
	if t.typ == tDocumentEnd {
		tt := p.s.next()
		end = tt.end
		implicit = false
		// Only a comment may follow "..." on its line.
		if n := p.s.peek(); n.typ != tStreamEnd && n.start.Line == tt.start.Line {
			p.fail(n.start, "content after document end marker")
		}
	} else if t.typ != tDocumentStart && t.typ != tStreamEnd {
		p.fail(t.start, "did not find expected <document end> or <document start>")
	}
	p.lastDocExplicitEnd = !implicit
	p.state = psDocumentStart
	if !implicit {
		p.state = psImplicitDocumentStart
	}
	return event{typ: eDocumentEnd, start: start, end: end, implicit: implicit}
}

func (p *parser) emptyScalar(m Mark) event {
	return event{typ: eScalar, start: m, end: m, style: PlainStyle}
}

func (p *parser) node(block, indentlessSequence bool) event {
	t := p.s.peek()
	if t.typ == tAlias {
		p.state = p.pop()
		tt := p.s.next()
		return event{typ: eAlias, start: tt.start, end: tt.end, anchor: tt.value}
	}
	start := t.start
	var anchor, tag string
	hasTag := false
	tagLine := -1
	for i := 0; i < 2; i++ {
		t = p.s.peek()
		if t.typ == tAnchor && anchor == "" {
			anchor = p.s.next().value
		} else if t.typ == tTag && !hasTag {
			tt := p.s.next()
			tagLine = tt.start.Line
			hasTag = true
			switch tt.handle {
			case "":
				tag = tt.value
			default:
				prefix, ok := p.tags[tt.handle]
				if !ok {
					p.fail(tt.start, "found undefined tag handle "+tt.handle)
				}
				tag = prefix + tt.value
			}
			if strings.HasPrefix(tag, "!!") {
				// Node.Tag writes the core namespace as "!!name"; a local tag
				// of that shape (from "!%21x") would be ambiguous.
				p.fail(tt.start, "local tags starting with \"!!\" are not supported")
			}
		}
	}
	_ = tagLine
	t = p.s.peek()
	switch {
	case indentlessSequence && t.typ == tBlockEntry:
		p.state = psIndentlessSequenceEntry
		return event{typ: eSequenceStart, start: start, end: t.end, anchor: anchor, tag: tag}
	case t.typ == tScalar:
		p.state = p.pop()
		tt := p.s.next()
		return event{typ: eScalar, start: start, end: tt.end, anchor: anchor, tag: tag, value: tt.value, style: tt.style}
	case t.typ == tFlowSequenceStart:
		p.enter(t.start)
		p.state = psFlowSequenceFirstEntry
		return event{typ: eSequenceStart, start: start, end: t.end, anchor: anchor, tag: tag, flow: true}
	case t.typ == tFlowMappingStart:
		p.enter(t.start)
		p.state = psFlowMappingFirstKey
		return event{typ: eMappingStart, start: start, end: t.end, anchor: anchor, tag: tag, flow: true}
	case block && t.typ == tBlockSequenceStart:
		p.enter(t.start)
		p.state = psBlockSequenceFirstEntry
		return event{typ: eSequenceStart, start: start, end: t.end, anchor: anchor, tag: tag}
	case block && t.typ == tBlockMappingStart:
		p.enter(t.start)
		p.state = psBlockMappingFirstKey
		return event{typ: eMappingStart, start: start, end: t.end, anchor: anchor, tag: tag}
	case anchor != "" || hasTag:
		p.state = p.pop()
		return event{typ: eScalar, start: start, end: start, anchor: anchor, tag: tag, style: PlainStyle}
	}
	p.fail(t.start, "did not find expected node content")
	return event{}
}

func (p *parser) enter(m Mark) {
	p.depth++
	if p.depth > maxDepth {
		p.fail(m, "collections nested too deeply")
	}
}

func (p *parser) leave() { p.depth-- }

func (p *parser) blockSequenceEntry(first bool) event {
	if first {
		p.s.next()
	}
	t := p.s.peek()
	switch t.typ {
	case tBlockEntry:
		m := t.end
		p.s.next()
		t = p.s.peek()
		if t.typ != tBlockEntry && t.typ != tBlockEnd {
			p.push(psBlockSequenceEntry)
			return p.node(true, false)
		}
		p.state = psBlockSequenceEntry
		return p.emptyScalar(m)
	case tBlockEnd:
		p.state = p.pop()
		p.s.next()
		p.leave()
		return event{typ: eSequenceEnd, start: t.start, end: t.end}
	}
	p.fail(t.start, "did not find expected '-' indicator")
	return event{}
}

func (p *parser) indentlessSequenceEntry() event {
	t := p.s.peek()
	if t.typ == tBlockEntry {
		m := t.end
		p.s.next()
		t = p.s.peek()
		if t.typ != tBlockEntry && t.typ != tKey && t.typ != tValue && t.typ != tBlockEnd {
			p.push(psIndentlessSequenceEntry)
			return p.node(true, false)
		}
		p.state = psIndentlessSequenceEntry
		return p.emptyScalar(m)
	}
	p.state = p.pop()
	return event{typ: eSequenceEnd, start: t.start, end: t.start}
}

func (p *parser) blockMappingKey(first bool) event {
	if first {
		p.s.next()
	}
	t := p.s.peek()
	switch t.typ {
	case tKey:
		m := t.end
		p.s.next()
		t = p.s.peek()
		if t.typ != tKey && t.typ != tValue && t.typ != tBlockEnd {
			p.push(psBlockMappingValue)
			return p.node(true, true)
		}
		p.state = psBlockMappingValue
		return p.emptyScalar(m)
	case tBlockEnd:
		p.state = p.pop()
		p.s.next()
		p.leave()
		return event{typ: eMappingEnd, start: t.start, end: t.end}
	case tValue:
		p.state = psBlockMappingValue
		return p.emptyScalar(t.start)
	}
	p.fail(t.start, "did not find expected key")
	return event{}
}

func (p *parser) blockMappingValue() event {
	t := p.s.peek()
	if t.typ == tValue {
		m := t.end
		p.s.next()
		t = p.s.peek()
		if t.typ != tKey && t.typ != tValue && t.typ != tBlockEnd {
			p.push(psBlockMappingKey)
			return p.node(true, true)
		}
		p.state = psBlockMappingKey
		return p.emptyScalar(m)
	}
	p.state = psBlockMappingKey
	return p.emptyScalar(t.start)
}

func (p *parser) flowSequenceEntry(first bool) event {
	if first {
		p.s.next()
	}
	t := p.s.peek()
	if t.typ != tFlowSequenceEnd {
		if !first {
			if t.typ != tFlowEntry {
				p.fail(t.start, "did not find expected ',' or ']'")
			}
			p.s.next()
			t = p.s.peek()
		}
		if t.typ == tKey {
			p.state = psFlowSequenceEntryMappingKey
			tt := p.s.next()
			return event{typ: eMappingStart, start: tt.start, end: tt.end, flow: true}
		}
		if t.typ == tValue {
			// "[ : x ]": a single pair with an empty key.
			p.state = psFlowSequenceEntryMappingValue
			p.pushPairStart = true
			return event{typ: eMappingStart, start: t.start, end: t.start, flow: true}
		}
		if t.typ != tFlowSequenceEnd {
			p.push(psFlowSequenceEntry)
			return p.node(false, false)
		}
	}
	p.state = p.pop()
	p.s.next()
	p.leave()
	return event{typ: eSequenceEnd, start: t.start, end: t.end}
}

func (p *parser) flowSequenceEntryMappingKey() event {
	t := p.s.peek()
	if t.typ != tValue && t.typ != tFlowEntry && t.typ != tFlowSequenceEnd {
		p.push(psFlowSequenceEntryMappingValue)
		return p.node(false, false)
	}
	p.state = psFlowSequenceEntryMappingValue
	return p.emptyScalar(t.start)
}

func (p *parser) flowSequenceEntryMappingValue() event {
	if p.pushPairStart {
		// Emit the empty key of "[ : x ]" first.
		p.pushPairStart = false
		return p.emptyScalar(p.s.peek().start)
	}
	t := p.s.peek()
	if t.typ == tValue {
		p.s.next()
		t = p.s.peek()
		if t.typ != tFlowEntry && t.typ != tFlowSequenceEnd {
			p.push(psFlowSequenceEntryMappingEnd)
			return p.node(false, false)
		}
	}
	p.state = psFlowSequenceEntryMappingEnd
	return p.emptyScalar(t.start)
}

func (p *parser) flowMappingKey(first bool) event {
	if first {
		p.s.next()
	}
	t := p.s.peek()
	if t.typ != tFlowMappingEnd {
		if !first {
			if t.typ != tFlowEntry {
				p.fail(t.start, "did not find expected ',' or '}'")
			}
			p.s.next()
			t = p.s.peek()
		}
		switch {
		case t.typ == tKey:
			p.s.next()
			t = p.s.peek()
			if t.typ != tValue && t.typ != tFlowEntry && t.typ != tFlowMappingEnd {
				p.push(psFlowMappingValue)
				return p.node(false, false)
			}
			p.state = psFlowMappingValue
			return p.emptyScalar(t.start)
		case t.typ == tValue:
			p.state = psFlowMappingValue
			return p.emptyScalar(t.start)
		case t.typ != tFlowMappingEnd:
			p.push(psFlowMappingEmptyValue)
			return p.node(false, false)
		}
	}
	p.state = p.pop()
	p.s.next()
	p.leave()
	return event{typ: eMappingEnd, start: t.start, end: t.end}
}

func (p *parser) flowMappingValue(empty bool) event {
	t := p.s.peek()
	if empty {
		p.state = psFlowMappingKey
		return p.emptyScalar(t.start)
	}
	if t.typ == tValue {
		p.s.next()
		t = p.s.peek()
		if t.typ != tFlowEntry && t.typ != tFlowMappingEnd {
			p.push(psFlowMappingKey)
			return p.node(false, false)
		}
	}
	p.state = psFlowMappingKey
	return p.emptyScalar(t.start)
}
