package html

import (
	"strings"
)

// insertionMode is one of the tree construction insertion modes.
type insertionMode uint8

const (
	initialIM insertionMode = iota
	beforeHTMLIM
	beforeHeadIM
	inHeadIM
	inHeadNoscriptIM
	afterHeadIM
	inBodyIM
	textIM
	inTableIM
	inTableTextIM
	inCaptionIM
	inColumnGroupIM
	inTableBodyIM
	inRowIM
	inCellIM
	inTemplateIM
	afterBodyIM
	inFramesetIM
	afterFramesetIM
	afterAfterBodyIM
	afterAfterFramesetIM
)

// marker is the scope marker in the list of active formatting elements.
var marker = &Node{Type: ElementNode, Data: "#marker"}

// treeBuilder implements HTML Standard section 13.2.6.
type treeBuilder struct {
	z   *Tokenizer
	tok Token
	doc *Node

	oe  []*Node // stack of open elements
	afe []*Node // list of active formatting elements; marker entries

	mode, origMode insertionMode
	tmplModes      []insertionMode

	head, form *Node
	framesetOK bool
	foster     bool
	scripting  bool
	srcdoc     bool
	context    *Node // fragment context element
	done       bool

	tableText strings.Builder
	ignoreLF  bool
	// metaCharset is the first encoding label a <meta> element declared,
	// for "changing the encoding while parsing".
	metaCharset string

	// open counts the HTML elements on the stack by local name, so that
	// scope checks for elements that are not open cost nothing. Without
	// it, deeply nested markup makes each check walk the whole stack.
	open            map[string]int
	selState        map[*Node]*selectState
	selectedContent bool // a selectedcontent element was created
	// maxDepth bounds the stack of open elements and the list of active
	// formatting elements (0: unbounded); credit is the number of
	// elements that reconstructing the list may still create.
	maxDepth int
	credit   int
	// textNode is the text node whose content textBuf holds.
	textNode *Node
	textBuf  strings.Builder
	// mergeNode and mergeSeen index the attribute names of the element
	// that mergeAttrs last added to.
	mergeNode *Node
	mergeSeen map[string]struct{}
	// fmtCount counts formatting elements in afe by local name.
	fmtCount map[string]int
}

func (p *treeBuilder) afeDel(i int) {
	if e := p.afe[i]; e != marker {
		p.fmtCount[e.Data]--
	}
	p.afe = append(p.afe[:i], p.afe[i+1:]...)
}

func (p *treeBuilder) afeIns(i int, n *Node) {
	p.afe = append(p.afe[:i], append([]*Node{n}, p.afe[i:]...)...)
	if n != marker {
		p.fmtCount[n.Data]++
	}
}

func (p *treeBuilder) track(n *Node, d int) {
	n.onStack += int32(d)
	if n.Namespace == HTMLNS {
		p.open[n.Data] += d
	}
}

func newTreeBuilder(src string, scripting bool) *treeBuilder {
	p := &treeBuilder{
		z:          NewTokenizerString(src),
		doc:        &Node{Type: DocumentNode},
		framesetOK: true,
		scripting:  scripting,
		open:       map[string]int{},
		fmtCount:   map[string]int{},
	}
	p.z.allowCDATA = func() bool {
		n := p.adjustedCurrent()
		return n != nil && n.Namespace != HTMLNS
	}
	return p
}

func (p *treeBuilder) run() {
	for !p.done {
		p.tok = p.z.Next()
		if p.ignoreLF {
			p.ignoreLF = false
			if p.tok.Type == TextToken && strings.HasPrefix(p.tok.Data, "\n") {
				p.tok.Data = p.tok.Data[1:]
				if p.tok.Data == "" {
					continue
				}
			}
		}
		if p.maxDepth > 0 {
			p.credit += reconstructCredit
			if p.tok.Type == StartTagToken && len(p.oe) >= p.maxDepth && !p.opensNothing() {
				continue // too deep: ignore the tag
			}
		}
		p.process()
		if p.tok.Type == EOFToken {
			p.done = true
		}
	}
	for len(p.oe) > 0 {
		p.pop()
	}
}

// reconstructCredit is how many elements each token pays for when
// elements in the list of active formatting elements are re-opened.
const reconstructCredit = 8

// opensNothing reports whether the start tag in p.tok leaves the stack of
// open elements as it was: void elements and self-closing foreign
// elements, which are popped at once, and <html> and <body>, which only
// merge attributes.
func (p *treeBuilder) opensNothing() bool {
	if p.tok.SelfClosing {
		return true
	}
	switch p.tok.Data {
	case "html", "body", "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr",
		"basefont", "bgsound", "frame", "keygen", "param":
		return true
	}
	return false
}

// process runs the tree construction dispatcher until the token is
// consumed.
func (p *treeBuilder) process() {
	for !p.dispatch() {
	}
}

func (p *treeBuilder) dispatch() bool {
	n := p.adjustedCurrent()
	if n == nil || n.Namespace == HTMLNS || p.tok.Type == EOFToken {
		return p.step(p.mode)
	}
	t := p.tok.Type
	if isMathMLTextIntegrationPoint(n) {
		if t == StartTagToken && p.tok.Data != "mglyph" && p.tok.Data != "malignmark" || t == TextToken {
			return p.step(p.mode)
		}
	}
	if n.Namespace == MathMLNS && n.Data == "annotation-xml" && t == StartTagToken && p.tok.Data == "svg" {
		return p.step(p.mode)
	}
	if isHTMLIntegrationPoint(n) && (t == StartTagToken || t == TextToken) {
		return p.step(p.mode)
	}
	return p.foreign()
}

func (p *treeBuilder) step(m insertionMode) bool {
	switch m {
	case initialIM:
		return p.initial()
	case beforeHTMLIM:
		return p.beforeHTML()
	case beforeHeadIM:
		return p.beforeHead()
	case inHeadIM:
		return p.inHead()
	case inHeadNoscriptIM:
		return p.inHeadNoscript()
	case afterHeadIM:
		return p.afterHead()
	case inBodyIM:
		return p.inBody()
	case textIM:
		return p.text()
	case inTableIM:
		return p.inTable()
	case inTableTextIM:
		return p.inTableText()
	case inCaptionIM:
		return p.inCaption()
	case inColumnGroupIM:
		return p.inColumnGroup()
	case inTableBodyIM:
		return p.inTableBody()
	case inRowIM:
		return p.inRow()
	case inCellIM:
		return p.inCell()
	case inTemplateIM:
		return p.inTemplate()
	case afterBodyIM:
		return p.afterBody()
	case inFramesetIM:
		return p.inFrameset()
	case afterFramesetIM:
		return p.afterFrameset()
	case afterAfterBodyIM:
		return p.afterAfterBody()
	case afterAfterFramesetIM:
		return p.afterAfterFrameset()
	}
	panic("html: bad insertion mode")
}

// using processes the current token with the rules of mode m without
// changing the insertion mode (unless m's rules do).
func (p *treeBuilder) using(m insertionMode) bool { return p.step(m) }

// ---- stack of open elements ----

func (p *treeBuilder) current() *Node {
	if len(p.oe) == 0 {
		return nil
	}
	return p.oe[len(p.oe)-1]
}

func (p *treeBuilder) adjustedCurrent() *Node {
	if p.context != nil && len(p.oe) == 1 {
		return p.context
	}
	return p.current()
}

func (p *treeBuilder) push(n *Node) {
	p.oe = append(p.oe, n)
	p.track(n, 1)
}

func (p *treeBuilder) pop() *Node {
	n := p.oe[len(p.oe)-1]
	p.oe = p.oe[:len(p.oe)-1]
	p.track(n, -1)
	p.childrenParsed(n)
	return n
}

// popUntil pops elements until an HTML element with one of the names has
// been popped.
func (p *treeBuilder) popUntil(names ...string) {
	for len(p.oe) > 0 {
		if p.pop().IsHTML(names...) {
			return
		}
	}
}

func (p *treeBuilder) popUntilNode(n *Node) {
	for len(p.oe) > 0 {
		if p.pop() == n {
			return
		}
	}
}

func (p *treeBuilder) indexOE(n *Node) int {
	for i := len(p.oe) - 1; i >= 0; i-- {
		if p.oe[i] == n {
			return i
		}
	}
	return -1
}

func (p *treeBuilder) removeOE(n *Node) {
	if i := p.indexOE(n); i >= 0 {
		p.oe = append(p.oe[:i], p.oe[i+1:]...)
		p.track(n, -1)
		p.childrenParsed(n)
	}
}

// parsingTemplateContents is true when a template element is on the stack
// or the fragment context is a template.
func (p *treeBuilder) parsingTemplateContents() bool {
	return p.hasTemplate() || p.context.IsHTML("template")
}

func (p *treeBuilder) hasTemplate() bool { return p.open["template"] > 0 }

type scope uint8

const (
	defaultScope scope = iota
	listItemScope
	buttonScope
	tableScope
)

func isScopeBoundary(n *Node, s scope) bool {
	switch n.Namespace {
	case HTMLNS:
		switch n.Data {
		case "html", "table", "template":
			return true
		}
		if s == tableScope {
			return false
		}
		switch n.Data {
		case "applet", "caption", "td", "th", "marquee", "object", "select":
			return true
		case "ol", "ul":
			return s == listItemScope
		case "button":
			return s == buttonScope
		}
	case MathMLNS:
		if s == tableScope {
			return false
		}
		switch n.Data {
		case "mi", "mo", "mn", "ms", "mtext", "annotation-xml":
			return true
		}
	case SVGNS:
		if s == tableScope {
			return false
		}
		switch n.Data {
		case "foreignObject", "desc", "title":
			return true
		}
	}
	return false
}

// inScope reports whether an HTML element with one of the names is in
// the given scope.
func (p *treeBuilder) inScope(s scope, names ...string) bool {
	any := false
	for _, n := range names {
		any = any || p.open[n] > 0
	}
	if !any {
		return false
	}
	for i := len(p.oe) - 1; i >= 0; i-- {
		n := p.oe[i]
		if n.IsHTML(names...) {
			return true
		}
		if isScopeBoundary(n, s) {
			return false
		}
	}
	return false
}

func (p *treeBuilder) nodeInScope(target *Node) bool {
	for i := len(p.oe) - 1; i >= 0; i-- {
		n := p.oe[i]
		if n == target {
			return true
		}
		if isScopeBoundary(n, defaultScope) {
			return false
		}
	}
	return false
}

func isSpecial(n *Node) bool {
	switch n.Namespace {
	case HTMLNS:
		switch n.Data {
		case "address", "applet", "area", "article", "aside", "base", "basefont", "bgsound",
			"blockquote", "body", "br", "button", "caption", "center", "col", "colgroup",
			"dd", "details", "dir", "div", "dl", "dt", "embed", "fieldset", "figcaption",
			"figure", "footer", "form", "frame", "frameset", "h1", "h2", "h3", "h4",
			"h5", "h6", "head", "header", "hgroup", "hr", "html", "iframe", "img", "input",
			"keygen", "li", "link", "listing", "main", "marquee", "menu", "meta", "nav",
			"noembed", "noframes", "noscript", "object", "ol", "p", "param", "plaintext",
			"pre", "script", "search", "section", "select", "source", "style", "summary",
			"table", "tbody", "td", "template", "textarea", "tfoot", "th", "thead", "title",
			"tr", "track", "ul", "wbr", "xmp":
			return true
		}
	case MathMLNS:
		switch n.Data {
		case "mi", "mo", "mn", "ms", "mtext", "annotation-xml":
			return true
		}
	case SVGNS:
		switch n.Data {
		case "foreignObject", "desc", "title":
			return true
		}
	}
	return false
}

func isMathMLTextIntegrationPoint(n *Node) bool {
	if n.Namespace != MathMLNS {
		return false
	}
	switch n.Data {
	case "mi", "mo", "mn", "ms", "mtext":
		return true
	}
	return false
}

func isHTMLIntegrationPoint(n *Node) bool {
	switch n.Namespace {
	case MathMLNS:
		if n.Data == "annotation-xml" {
			v, _ := n.Attrib("encoding")
			return strings.EqualFold(v, "text/html") || strings.EqualFold(v, "application/xhtml+xml")
		}
	case SVGNS:
		switch n.Data {
		case "foreignObject", "desc", "title":
			return true
		}
	}
	return false
}

func (p *treeBuilder) generateImpliedEndTags(except string) {
	for {
		n := p.current()
		if n == nil || !n.IsHTML("dd", "dt", "li", "optgroup", "option", "p", "rb", "rp", "rt", "rtc") || n.Data == except {
			return
		}
		p.pop()
	}
}

func (p *treeBuilder) generateAllImpliedEndTags() {
	for {
		n := p.current()
		if n == nil || !n.IsHTML("caption", "colgroup", "dd", "dt", "li", "optgroup", "option", "p",
			"rb", "rp", "rt", "rtc", "tbody", "td", "tfoot", "th", "thead", "tr") {
			return
		}
		p.pop()
	}
}

func (p *treeBuilder) resetInsertionMode() {
	for i := len(p.oe) - 1; i >= 0; i-- {
		n := p.oe[i]
		last := i == 0
		if last && p.context != nil {
			n = p.context
		}
		if n.Namespace == HTMLNS {
			switch n.Data {
			case "td", "th":
				if !last {
					p.mode = inCellIM
					return
				}
			case "tr":
				p.mode = inRowIM
				return
			case "tbody", "thead", "tfoot":
				p.mode = inTableBodyIM
				return
			case "caption":
				p.mode = inCaptionIM
				return
			case "colgroup":
				p.mode = inColumnGroupIM
				return
			case "table":
				p.mode = inTableIM
				return
			case "template":
				p.mode = p.tmplModes[len(p.tmplModes)-1]
				return
			case "head":
				if last {
					p.mode = inBodyIM
				} else {
					p.mode = inHeadIM
				}
				return
			case "body":
				p.mode = inBodyIM
				return
			case "frameset":
				p.mode = inFramesetIM
				return
			case "html":
				if p.head == nil {
					p.mode = beforeHeadIM
				} else {
					p.mode = afterHeadIM
				}
				return
			}
		}
		if last {
			p.mode = inBodyIM
			return
		}
	}
	p.mode = inBodyIM
}

// ---- active formatting elements ----

func (p *treeBuilder) pushAFE(n *Node) {
	count, first := 0, -1
	for i := len(p.afe) - 1; i >= 0; i-- {
		e := p.afe[i]
		if e == marker {
			break
		}
		if e.Data == n.Data && e.Namespace == n.Namespace && sameAttrs(e.Attr, n.Attr) {
			count++
			first = i
		}
	}
	if count >= 3 {
		p.afeDel(first)
	}
	p.afeIns(len(p.afe), n)
	if p.maxDepth > 0 && len(p.afe) > p.maxDepth {
		// Forget the oldest formatting element.
		for i, e := range p.afe {
			if e != marker {
				p.afeDel(i)
				break
			}
		}
	}
}

func sameAttrs(a, b []Attribute) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) >= attrSetMin {
		type key struct{ ns, k string }
		m := make(map[key]string, len(a))
		for _, x := range a {
			m[key{x.Namespace, x.Key}] = x.Val
		}
		for _, y := range b {
			if v, ok := m[key{y.Namespace, y.Key}]; !ok || v != y.Val {
				return false
			}
		}
		return true
	}
outer:
	for _, x := range a {
		for _, y := range b {
			if x.Key == y.Key && x.Namespace == y.Namespace {
				if x.Val != y.Val {
					return false
				}
				continue outer
			}
		}
		return false
	}
	return true
}

func (p *treeBuilder) indexAFE(n *Node) int {
	for i := len(p.afe) - 1; i >= 0; i-- {
		if p.afe[i] == n {
			return i
		}
	}
	return -1
}

func (p *treeBuilder) removeAFE(n *Node) {
	if i := p.indexAFE(n); i >= 0 {
		p.afeDel(i)
	}
}

func (p *treeBuilder) reconstructAFE() {
	if len(p.afe) == 0 {
		return
	}
	i := len(p.afe) - 1
	if e := p.afe[i]; e == marker || e.onStack > 0 {
		return
	}
	for i > 0 {
		e := p.afe[i-1]
		if e == marker || e.onStack > 0 {
			break
		}
		i--
	}
	if p.maxDepth > 0 {
		k := len(p.afe) - i
		if k > p.credit || len(p.oe)+k > p.maxDepth {
			return // hostile markup: leave the elements closed
		}
		p.credit -= k
	}
	for ; i < len(p.afe); i++ {
		e := p.afe[i]
		n := p.insertElement(e.Data, HTMLNS, e.Attr)
		p.afe[i] = n
	}
}

func (p *treeBuilder) clearAFEToMarker() {
	for len(p.afe) > 0 {
		e := p.afe[len(p.afe)-1]
		p.afeDel(len(p.afe) - 1)
		if e == marker {
			return
		}
	}
}

// ---- inserting nodes ----

// insertionPlace is "the appropriate place for inserting a node".
func (p *treeBuilder) insertionPlace(override *Node) (parent, ref *Node) {
	target := override
	if target == nil {
		target = p.current()
	}
	if p.foster && target.IsHTML("table", "tbody", "tfoot", "thead", "tr") {
		var last *Node
		li := -1
		for i := len(p.oe) - 1; i >= 0; i-- {
			if p.oe[i].IsHTML("template", "table") {
				last, li = p.oe[i], i
				break
			}
		}
		switch {
		case last == nil:
			return p.oe[0], nil
		case last.Data == "template":
			target = last
		case last.Parent != nil:
			target, ref = last.Parent, last
		default:
			target = p.oe[li-1]
		}
	}
	if target.IsHTML("template") && target.Content != nil {
		return target.Content, nil
	}
	return target, ref
}

func (p *treeBuilder) createElement(name, ns string, attr []Attribute) *Node {
	n := &Node{Type: ElementNode, Data: name, Namespace: ns}
	if name == "selectedcontent" && ns == HTMLNS {
		p.selectedContent = true
	}
	if len(attr) > 0 {
		n.Attr = append([]Attribute(nil), attr...)
	}
	if ns == HTMLNS && name == "template" {
		n.Content = &Node{Type: DocumentFragmentNode}
	}
	if ns == HTMLNS && name == "noscript" && !p.scripting {
		n.noscriptMarkup = true
	}
	return n
}

func (p *treeBuilder) insertElement(name, ns string, attr []Attribute) *Node {
	n := p.createElement(name, ns, attr)
	parent, ref := p.insertionPlace(nil)
	if !(parent.Type == DocumentNode && hasElementChild(parent)) {
		parent.InsertBefore(n, ref)
	}
	p.push(n)
	return n
}

func hasElementChild(n *Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == ElementNode {
			return true
		}
	}
	return false
}

// insertHTML inserts an HTML element for the current token.
func (p *treeBuilder) insertHTML() *Node {
	return p.insertElement(p.tok.Data, HTMLNS, p.tok.Attr)
}

func (p *treeBuilder) insertText(s string) {
	if s == "" {
		return
	}
	parent, ref := p.insertionPlace(nil)
	if parent.Type == DocumentNode {
		return
	}
	prev := parent.LastChild
	if ref != nil {
		prev = ref.PrevSibling
	}
	if prev != nil && prev.Type == TextNode {
		// Text that keeps growing (fostered characters around a
		// table, say) appends to a builder, not by concatenation.
		if p.textNode != prev || p.textBuf.Len() != len(prev.Data) {
			p.textNode = prev
			p.textBuf.Reset()
			p.textBuf.WriteString(prev.Data)
		}
		p.textBuf.WriteString(s)
		prev.Data = p.textBuf.String()
		return
	}
	parent.InsertBefore(&Node{Type: TextNode, Data: s}, ref)
}

func (p *treeBuilder) insertComment(parent *Node) {
	n := &Node{Type: CommentNode, Data: p.tok.Data}
	if p.tok.Type == ProcessingInstructionToken {
		n = &Node{Type: ProcessingInstructionNode, Data: p.tok.Data, Value: p.tok.Value}
	}
	if parent != nil {
		parent.AppendChild(n)
		return
	}
	par, ref := p.insertionPlace(nil)
	par.InsertBefore(n, ref)
}

// genericText implements the generic raw text and RCDATA element parsing
// algorithms.
func (p *treeBuilder) genericText(s State) {
	p.insertHTML()
	p.z.SetState(s)
	p.origMode = p.mode
	p.mode = textIM
}

// ---- helpers for character tokens ----

func isSpaceByte(c byte) bool { return c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' ' }

// splitSpace returns the leading whitespace of s and the rest.
func splitSpace(s string) (string, string) {
	i := 0
	for i < len(s) && isSpaceByte(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

func onlySpace(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if isSpaceByte(s[i]) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func allSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isSpaceByte(s[i]) {
			return false
		}
	}
	return true
}

// leadingSpace handles a text token whose leading whitespace is inserted
// and whose remainder is "anything else". It returns true when nothing
// remains.
func (p *treeBuilder) leadingSpace(insert bool) bool {
	ws, rest := splitSpace(p.tok.Data)
	if insert {
		p.insertText(ws)
	}
	if rest == "" {
		return true
	}
	p.tok.Data = rest
	return false
}

func (p *treeBuilder) isStart(names ...string) bool {
	if p.tok.Type != StartTagToken {
		return false
	}
	for _, n := range names {
		if p.tok.Data == n {
			return true
		}
	}
	return false
}

func (p *treeBuilder) isEnd(names ...string) bool {
	if p.tok.Type != EndTagToken {
		return false
	}
	for _, n := range names {
		if p.tok.Data == n {
			return true
		}
	}
	return false
}

// fake replaces the current token with a synthesized tag and processes
// it, restoring the original afterwards.
func (p *treeBuilder) fakeStart(name string) {
	saved := p.tok
	p.tok = Token{Type: StartTagToken, Data: name}
	p.process()
	p.tok = saved
}

func (p *treeBuilder) fakeEnd(name string) {
	saved := p.tok
	p.tok = Token{Type: EndTagToken, Data: name}
	p.process()
	p.tok = saved
}

// ---- the insertion modes ----

func (p *treeBuilder) initial() bool {
	switch p.tok.Type {
	case TextToken:
		if p.leadingSpace(false) {
			return true
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(p.doc)
		return true
	case DoctypeToken:
		t := p.tok
		if !hasElementChild(p.doc) {
			p.doc.AppendChild(&Node{Type: DoctypeNode, Data: t.Data, PublicID: t.PublicID, SystemID: t.SystemID})
		}
		if !p.srcdoc {
			p.doc.Mode = doctypeMode(t)
		}
		p.mode = beforeHTMLIM
		return true
	}
	if !p.srcdoc {
		p.doc.Mode = Quirks
	}
	p.mode = beforeHTMLIM
	return false
}

func (p *treeBuilder) beforeHTML() bool {
	switch p.tok.Type {
	case DoctypeToken:
		return true
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(p.doc)
		return true
	case TextToken:
		if p.leadingSpace(false) {
			return true
		}
	case StartTagToken:
		if p.tok.Data == "html" {
			n := p.createElement("html", HTMLNS, p.tok.Attr)
			p.doc.AppendChild(n)
			p.push(n)
			p.mode = beforeHeadIM
			return true
		}
	case EndTagToken:
		if !p.isEnd("head", "body", "html", "br") {
			return true
		}
	}
	n := p.createElement("html", HTMLNS, nil)
	p.doc.AppendChild(n)
	p.push(n)
	p.mode = beforeHeadIM
	return false
}

func (p *treeBuilder) beforeHead() bool {
	switch p.tok.Type {
	case TextToken:
		if p.leadingSpace(false) {
			return true
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "head":
			p.head = p.insertHTML()
			p.mode = inHeadIM
			return true
		}
	case EndTagToken:
		if !p.isEnd("head", "body", "html", "br") {
			return true
		}
	}
	p.head = p.insertElement("head", HTMLNS, nil)
	p.mode = inHeadIM
	return false
}

func (p *treeBuilder) inHead() bool {
	switch p.tok.Type {
	case TextToken:
		if p.leadingSpace(true) {
			return true
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "base", "basefont", "bgsound", "link", "meta":
			n := p.insertHTML()
			p.pop()
			if n.Data == "meta" && p.metaCharset == "" {
				p.metaCharset = metaEncoding(n)
			}
			return true
		case "title":
			p.genericText(RCDATAState)
			return true
		case "noscript":
			if p.scripting {
				p.genericText(RAWTEXTState)
			} else {
				p.insertHTML()
				p.mode = inHeadNoscriptIM
			}
			return true
		case "noframes", "style":
			p.genericText(RAWTEXTState)
			return true
		case "script":
			parent, ref := p.insertionPlace(nil)
			n := p.createElement("script", HTMLNS, p.tok.Attr)
			parent.InsertBefore(n, ref)
			p.push(n)
			p.z.SetState(ScriptDataState)
			p.origMode = p.mode
			p.mode = textIM
			return true
		case "template":
			p.insertHTML()
			p.afe = append(p.afe, marker)
			p.framesetOK = false
			p.mode = inTemplateIM
			p.tmplModes = append(p.tmplModes, inTemplateIM)
			return true
		case "head":
			return true
		}
	case EndTagToken:
		switch p.tok.Data {
		case "head":
			p.pop()
			p.mode = afterHeadIM
			return true
		case "body", "html", "br":
		case "template":
			if !p.hasTemplate() {
				return true
			}
			p.generateAllImpliedEndTags()
			p.popUntil("template")
			p.clearAFEToMarker()
			p.tmplModes = p.tmplModes[:len(p.tmplModes)-1]
			p.resetInsertionMode()
			return true
		default:
			return true
		}
	}
	p.pop()
	p.mode = afterHeadIM
	return false
}

func (p *treeBuilder) inHeadNoscript() bool {
	switch p.tok.Type {
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "basefont", "bgsound", "link", "meta", "noframes", "style":
			return p.using(inHeadIM)
		case "head", "noscript":
			return true
		}
	case EndTagToken:
		switch p.tok.Data {
		case "noscript":
			p.pop()
			p.mode = inHeadIM
			return true
		case "br":
		default:
			return true
		}
	case TextToken:
		ws, rest := splitSpace(p.tok.Data)
		if ws != "" {
			p.insertText(ws) // processed using the rules for "in head"
		}
		if rest == "" {
			return true
		}
		p.tok.Data = rest
	case CommentToken, ProcessingInstructionToken:
		return p.using(inHeadIM)
	}
	p.pop()
	p.mode = inHeadIM
	return false
}

func (p *treeBuilder) afterHead() bool {
	switch p.tok.Type {
	case TextToken:
		if p.leadingSpace(true) {
			return true
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "body":
			p.insertHTML()
			p.framesetOK = false
			p.mode = inBodyIM
			return true
		case "frameset":
			p.insertHTML()
			p.mode = inFramesetIM
			return true
		case "base", "basefont", "bgsound", "link", "meta", "noframes", "script", "style", "template", "title":
			p.push(p.head)
			done := p.using(inHeadIM)
			p.removeOENoFinish(p.head)
			return done
		case "head":
			return true
		}
	case EndTagToken:
		switch p.tok.Data {
		case "template":
			return p.using(inHeadIM)
		case "body", "html", "br":
		default:
			return true
		}
	}
	p.insertElement("body", HTMLNS, nil)
	p.framesetOK = true
	p.mode = inBodyIM
	return false
}

// removeOENoFinish removes n from the stack without running the
// children-parsed steps (used for the head element pushed temporarily).
func (p *treeBuilder) removeOENoFinish(n *Node) {
	if i := p.indexOE(n); i >= 0 {
		p.oe = append(p.oe[:i], p.oe[i+1:]...)
		p.track(n, -1)
	}
}

func (p *treeBuilder) closeP() {
	p.generateImpliedEndTags("p")
	p.popUntil("p")
}

func (p *treeBuilder) closePInButtonScope() {
	if p.inScope(buttonScope, "p") {
		p.closeP()
	}
}

func (p *treeBuilder) bodyText() {
	s := p.tok.Data
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if s == "" {
		return
	}
	p.reconstructAFE()
	p.insertText(s)
	if !allSpace(s) {
		p.framesetOK = false
	}
}

func (p *treeBuilder) inBody() bool {
	switch p.tok.Type {
	case TextToken:
		p.bodyText()
		return true
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case EOFToken:
		if len(p.tmplModes) > 0 {
			return p.using(inTemplateIM)
		}
		return true
	case StartTagToken:
		return p.inBodyStart()
	case EndTagToken:
		return p.inBodyEnd()
	}
	return true
}

func (p *treeBuilder) inBodyStart() bool {
	t := &p.tok
	switch t.Data {
	case "html":
		if p.hasTemplate() {
			return true
		}
		p.mergeAttrs(p.oe[0], t.Attr)
	case "base", "basefont", "bgsound", "link", "meta", "noframes", "script", "style", "template", "title":
		return p.using(inHeadIM)
	case "body":
		if len(p.oe) < 2 || !p.oe[1].IsHTML("body") || p.hasTemplate() {
			return true
		}
		p.framesetOK = false
		p.mergeAttrs(p.oe[1], t.Attr)
	case "frameset":
		if len(p.oe) < 2 || !p.oe[1].IsHTML("body") || !p.framesetOK {
			return true
		}
		p.oe[1].Remove()
		for len(p.oe) > 1 {
			p.pop()
		}
		p.insertHTML()
		p.mode = inFramesetIM
	case "address", "article", "aside", "blockquote", "center", "details", "dialog", "dir", "div",
		"dl", "fieldset", "figcaption", "figure", "footer", "header", "hgroup", "main", "menu",
		"nav", "ol", "p", "search", "section", "summary", "ul":
		p.closePInButtonScope()
		p.insertHTML()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		p.closePInButtonScope()
		if p.current().IsHTML("h1", "h2", "h3", "h4", "h5", "h6") {
			p.pop()
		}
		p.insertHTML()
	case "pre", "listing":
		p.closePInButtonScope()
		p.insertHTML()
		p.ignoreLF = true
		p.framesetOK = false
	case "form":
		if p.form != nil && !p.parsingTemplateContents() {
			return true
		}
		p.closePInButtonScope()
		n := p.insertHTML()
		if !p.parsingTemplateContents() {
			p.form = n
		}
	case "li", "dd", "dt":
		p.framesetOK = false
		for i := len(p.oe) - 1; i >= 0 && (p.open["li"] > 0 && t.Data == "li" || p.open["dd"]+p.open["dt"] > 0 && t.Data != "li"); i-- {
			n := p.oe[i]
			if t.Data == "li" && n.IsHTML("li") || t.Data != "li" && n.IsHTML("dd", "dt") {
				p.generateImpliedEndTags(n.Data)
				p.popUntil(n.Data)
				break
			}
			if isSpecial(n) && !n.IsHTML("address", "div", "p") {
				break
			}
		}
		p.closePInButtonScope()
		p.insertHTML()
	case "plaintext":
		p.closePInButtonScope()
		p.insertHTML()
		p.z.SetState(PLAINTEXTState)
	case "button":
		if p.inScope(defaultScope, "button") {
			p.generateImpliedEndTags("")
			p.popUntil("button")
		}
		p.reconstructAFE()
		p.insertHTML()
		p.framesetOK = false
	case "a":
		for i := len(p.afe) - 1; p.fmtCount["a"] > 0 && i >= 0 && p.afe[i] != marker; i-- {
			if e := p.afe[i]; e.IsHTML("a") {
				p.adoptionAgency("a")
				p.removeAFE(e)
				p.removeOE(e)
				break
			}
		}
		p.reconstructAFE()
		p.pushAFE(p.insertHTML())
	case "b", "big", "code", "em", "font", "i", "s", "small", "strike", "strong", "tt", "u":
		p.reconstructAFE()
		p.pushAFE(p.insertHTML())
	case "nobr":
		p.reconstructAFE()
		if p.inScope(defaultScope, "nobr") {
			p.adoptionAgency("nobr")
			p.reconstructAFE()
		}
		p.pushAFE(p.insertHTML())
	case "applet", "marquee", "object":
		p.reconstructAFE()
		p.insertHTML()
		p.afe = append(p.afe, marker)
		p.framesetOK = false
	case "table":
		if p.doc.Mode != Quirks {
			p.closePInButtonScope()
		}
		p.insertHTML()
		p.framesetOK = false
		p.mode = inTableIM
	case "area", "br", "embed", "img", "keygen", "wbr":
		p.reconstructAFE()
		p.insertHTML()
		p.pop()
		p.framesetOK = false
	case "input":
		if p.context.IsHTML("select") {
			return true
		}
		if p.inScope(defaultScope, "select") {
			p.popUntil("select")
		}
		p.reconstructAFE()
		p.insertHTML()
		p.pop()
		if v, ok := attrOf(t.Attr, "type"); !ok || !strings.EqualFold(v, "hidden") {
			p.framesetOK = false
		}
	case "param", "source", "track":
		p.insertHTML()
		p.pop()
	case "hr":
		p.closePInButtonScope()
		if p.inScope(defaultScope, "select") {
			p.generateImpliedEndTags("")
		}
		p.insertHTML()
		p.pop()
		p.framesetOK = false
	case "image":
		t.Data = "img"
		return false
	case "textarea":
		p.insertHTML()
		p.ignoreLF = true
		p.z.SetState(RCDATAState)
		p.origMode = p.mode
		p.framesetOK = false
		p.mode = textIM
	case "xmp":
		p.closePInButtonScope()
		p.reconstructAFE()
		p.framesetOK = false
		p.genericText(RAWTEXTState)
	case "iframe":
		p.framesetOK = false
		p.genericText(RAWTEXTState)
	case "noembed":
		p.genericText(RAWTEXTState)
	case "noscript":
		if p.scripting {
			p.genericText(RAWTEXTState)
		} else {
			p.reconstructAFE()
			p.insertHTML()
		}
	case "select":
		switch {
		case p.context.IsHTML("select"):
		case p.inScope(defaultScope, "select"):
			p.popUntil("select")
		default:
			p.reconstructAFE()
			p.insertHTML()
			p.framesetOK = false
		}
	case "option":
		if p.inScope(defaultScope, "select") {
			p.generateImpliedEndTags("optgroup")
		} else if p.current().IsHTML("option") {
			p.pop()
		}
		p.reconstructAFE()
		p.insertHTML()
	case "optgroup":
		if p.inScope(defaultScope, "select") {
			p.generateImpliedEndTags("")
		} else if p.current().IsHTML("option") {
			p.pop()
		}
		p.reconstructAFE()
		p.insertHTML()
	case "rb", "rtc":
		if p.inScope(defaultScope, "ruby") {
			p.generateImpliedEndTags("")
		}
		p.insertHTML()
	case "rp", "rt":
		if p.inScope(defaultScope, "ruby") {
			p.generateImpliedEndTags("rtc")
		}
		p.insertHTML()
	case "math", "svg":
		p.reconstructAFE()
		ns := MathMLNS
		if t.Data == "math" {
			adjustMathMLAttrs(t.Attr)
		} else {
			ns = SVGNS
			adjustSVGAttrs(t.Attr)
		}
		adjustForeignAttrs(t.Attr)
		p.insertElement(t.Data, ns, t.Attr)
		if t.SelfClosing {
			p.pop()
		}
	case "caption", "col", "colgroup", "frame", "head", "tbody", "td", "tfoot", "th", "thead", "tr":
	default:
		p.reconstructAFE()
		p.insertHTML()
	}
	return true
}

func attrOf(attr []Attribute, name string) (string, bool) {
	for _, a := range attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func (p *treeBuilder) mergeAttrs(n *Node, attr []Attribute) {
	if len(n.Attr)+len(attr) < attrSetMin {
		for _, a := range attr {
			if _, ok := n.Attrib(a.Key); !ok {
				n.Attr = append(n.Attr, a)
			}
		}
		return
	}
	// A document can repeat <html> or <body> tags with new attributes
	// thousands of times: index the names.
	if p.mergeNode != n {
		p.mergeNode = n
		p.mergeSeen = make(map[string]struct{}, 2*len(n.Attr))
		for _, a := range n.Attr {
			if a.Namespace == "" {
				p.mergeSeen[a.Key] = struct{}{}
			}
		}
	}
	for _, a := range attr {
		if _, ok := p.mergeSeen[a.Key]; !ok {
			p.mergeSeen[a.Key] = struct{}{}
			n.Attr = append(n.Attr, a)
		}
	}
}

func (p *treeBuilder) bodyEndOK() bool {
	return p.inScope(defaultScope, "body")
}

func (p *treeBuilder) inBodyEnd() bool {
	t := &p.tok
	switch t.Data {
	case "template":
		return p.using(inHeadIM)
	case "body":
		if !p.bodyEndOK() {
			return true
		}
		p.mode = afterBodyIM
	case "html":
		if !p.bodyEndOK() {
			return true
		}
		p.mode = afterBodyIM
		return false
	case "address", "article", "aside", "blockquote", "button", "center", "details", "dialog",
		"dir", "div", "dl", "fieldset", "figcaption", "figure", "footer", "header", "hgroup",
		"listing", "main", "menu", "nav", "ol", "pre", "search", "section", "select", "summary", "ul":
		if !p.inScope(defaultScope, t.Data) {
			return true
		}
		p.generateImpliedEndTags("")
		p.popUntil(t.Data)
	case "form":
		if !p.parsingTemplateContents() {
			n := p.form
			p.form = nil
			if n == nil || !p.nodeInScope(n) {
				return true
			}
			p.generateImpliedEndTags("")
			p.removeOE(n)
		} else {
			if !p.inScope(defaultScope, "form") {
				return true
			}
			p.generateImpliedEndTags("")
			p.popUntil("form")
		}
	case "p":
		if !p.inScope(buttonScope, "p") {
			p.insertElement("p", HTMLNS, nil)
		}
		p.closeP()
	case "li":
		if !p.inScope(listItemScope, "li") {
			return true
		}
		p.generateImpliedEndTags("li")
		p.popUntil("li")
	case "dd", "dt":
		if !p.inScope(defaultScope, t.Data) {
			return true
		}
		p.generateImpliedEndTags(t.Data)
		p.popUntil(t.Data)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		if !p.inScope(defaultScope, "h1", "h2", "h3", "h4", "h5", "h6") {
			return true
		}
		p.generateImpliedEndTags("")
		p.popUntil("h1", "h2", "h3", "h4", "h5", "h6")
	case "a", "b", "big", "code", "em", "font", "i", "nobr", "s", "small", "strike", "strong", "tt", "u":
		p.adoptionAgency(t.Data)
	case "applet", "marquee", "object":
		if !p.inScope(defaultScope, t.Data) {
			return true
		}
		p.generateImpliedEndTags("")
		p.popUntil(t.Data)
		p.clearAFEToMarker()
	case "br":
		p.tok = Token{Type: StartTagToken, Data: "br"}
		return false
	default:
		p.anyOtherEndTag()
	}
	return true
}

func (p *treeBuilder) anyOtherEndTag() {
	name := p.tok.Data
	if p.open[name] == 0 {
		return // the walk can only end by ignoring the token
	}
	for i := len(p.oe) - 1; i >= 0; i-- {
		n := p.oe[i]
		if n.IsHTML(name) {
			p.generateImpliedEndTags(name)
			p.popUntilNode(n)
			return
		}
		if isSpecial(n) {
			return
		}
	}
}

func (p *treeBuilder) adoptionAgency(subject string) {
	if c := p.current(); c.IsHTML(subject) && p.indexAFE(c) < 0 {
		p.pop()
		return
	}
	for outer := 0; outer < 8; outer++ {
		if p.fmtCount[subject] == 0 {
			p.anyOtherEndTag()
			return
		}
		var fe *Node
		fi := -1
		for i := len(p.afe) - 1; i >= 0; i-- {
			e := p.afe[i]
			if e == marker {
				break
			}
			if e.IsHTML(subject) {
				fe, fi = e, i
				break
			}
		}
		if fe == nil {
			p.anyOtherEndTag()
			return
		}
		feIdx := -1
		if fe.onStack > 0 {
			feIdx = p.indexOE(fe)
		}
		if feIdx < 0 {
			p.afeDel(fi)
			return
		}
		if !p.nodeInScope(fe) {
			return
		}
		var furthest *Node
		furthestIdx := -1
		for i := feIdx + 1; i < len(p.oe); i++ {
			if isSpecial(p.oe[i]) {
				furthest, furthestIdx = p.oe[i], i
				break
			}
		}
		if furthest == nil {
			p.popUntilNode(fe)
			p.removeAFE(fe)
			return
		}
		common := p.oe[feIdx-1]
		bookmark := fi
		node, last := furthest, furthest
		nodeIdx := furthestIdx
		for inner := 1; ; inner++ {
			nodeIdx--
			node = p.oe[nodeIdx]
			if node == fe {
				break
			}
			ai := p.indexAFE(node)
			if inner > 3 && ai >= 0 {
				p.afeDel(ai)
				if ai < bookmark {
					bookmark--
				}
				ai = -1
			}
			if ai < 0 {
				p.oe = append(p.oe[:nodeIdx], p.oe[nodeIdx+1:]...)
				p.track(node, -1)
				p.childrenParsed(node)
				continue
			}
			n := p.createElement(node.Data, HTMLNS, node.Attr)
			p.afe[ai] = n
			p.oe[nodeIdx] = n
			p.track(node, -1)
			p.track(n, 1)
			p.childrenParsed(node)
			node = n
			if last == furthest {
				bookmark = ai + 1
			}
			last.Remove()
			node.AppendChild(last)
			last = node
		}
		last.Remove()
		parent, ref := p.insertionPlace(common)
		parent.InsertBefore(last, ref)
		n := p.createElement(fe.Data, HTMLNS, fe.Attr)
		for c := furthest.FirstChild; c != nil; c = furthest.FirstChild {
			furthest.RemoveChild(c)
			n.AppendChild(c)
		}
		furthest.AppendChild(n)
		// Replace fe in the formatting list at the bookmark.
		fi = p.indexAFE(fe)
		if fi < bookmark {
			bookmark--
		}
		p.afeDel(fi)
		p.afeIns(bookmark, n)
		p.removeOE(fe)
		i := p.indexOE(furthest)
		p.oe = append(p.oe[:i+1], append([]*Node{n}, p.oe[i+1:]...)...)
		p.track(n, 1)
	}
}

func (p *treeBuilder) text() bool {
	switch p.tok.Type {
	case TextToken:
		p.insertText(p.tok.Data)
		return true
	case EOFToken:
		p.pop()
		p.mode = p.origMode
		return false
	case EndTagToken:
		p.pop()
		p.mode = p.origMode
		return true
	}
	return true
}

func (p *treeBuilder) clearToTableContext() {
	for !p.current().IsHTML("table", "template", "html") {
		p.pop()
	}
}

func (p *treeBuilder) inTable() bool {
	switch p.tok.Type {
	case TextToken:
		if p.current().IsHTML("table", "tbody", "template", "tfoot", "thead", "tr") {
			p.tableText.Reset()
			p.origMode = p.mode
			p.mode = inTableTextIM
			return false
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "caption":
			p.clearToTableContext()
			p.afe = append(p.afe, marker)
			p.insertHTML()
			p.mode = inCaptionIM
			return true
		case "colgroup":
			p.clearToTableContext()
			p.insertHTML()
			p.mode = inColumnGroupIM
			return true
		case "col":
			p.clearToTableContext()
			p.insertElement("colgroup", HTMLNS, nil)
			p.mode = inColumnGroupIM
			return false
		case "tbody", "tfoot", "thead":
			p.clearToTableContext()
			p.insertHTML()
			p.mode = inTableBodyIM
			return true
		case "td", "th", "tr":
			p.clearToTableContext()
			p.insertElement("tbody", HTMLNS, nil)
			p.mode = inTableBodyIM
			return false
		case "table":
			if !p.inScope(tableScope, "table") {
				return true
			}
			p.popUntil("table")
			p.resetInsertionMode()
			return false
		case "style", "script", "template":
			return p.using(inHeadIM)
		case "input":
			if v, ok := attrOf(p.tok.Attr, "type"); ok && strings.EqualFold(v, "hidden") {
				p.insertHTML()
				p.pop()
				return true
			}
		case "form":
			if p.form != nil && !p.parsingTemplateContents() {
				return true
			}
			n := p.insertHTML()
			if !p.parsingTemplateContents() {
				p.form = n
			}
			p.pop()
			return true
		}
	case EndTagToken:
		switch p.tok.Data {
		case "table":
			if !p.inScope(tableScope, "table") {
				return true
			}
			p.popUntil("table")
			p.resetInsertionMode()
			return true
		case "body", "caption", "col", "colgroup", "html", "tbody", "td", "tfoot", "th", "thead", "tr":
			return true
		case "template":
			return p.using(inHeadIM)
		}
	case EOFToken:
		return p.using(inBodyIM)
	}
	p.foster = true
	done := p.using(inBodyIM)
	p.foster = false
	return done
}

func (p *treeBuilder) inTableText() bool {
	if p.tok.Type == TextToken {
		s := p.tok.Data
		if strings.IndexByte(s, 0) >= 0 {
			s = strings.ReplaceAll(s, "\x00", "")
		}
		p.tableText.WriteString(s)
		return true
	}
	s := p.tableText.String()
	p.tableText.Reset()
	if s != "" {
		if !allSpace(s) {
			saved := p.tok
			p.tok = Token{Type: TextToken, Data: s}
			p.foster = true
			p.using(inBodyIM)
			p.foster = false
			p.tok = saved
		} else {
			p.insertText(s)
		}
	}
	p.mode = p.origMode
	return false
}

func (p *treeBuilder) inCaption() bool {
	endCaption := func() bool {
		if !p.inScope(tableScope, "caption") {
			return false
		}
		p.generateImpliedEndTags("")
		p.popUntil("caption")
		p.clearAFEToMarker()
		p.mode = inTableIM
		return true
	}
	switch {
	case p.isEnd("caption"):
		endCaption()
		return true
	case p.isStart("caption", "col", "colgroup", "tbody", "td", "tfoot", "th", "thead", "tr"), p.isEnd("table"):
		if !endCaption() {
			return true
		}
		return false
	case p.isEnd("body", "col", "colgroup", "html", "tbody", "td", "tfoot", "th", "thead", "tr"):
		return true
	}
	return p.using(inBodyIM)
}

func (p *treeBuilder) inColumnGroup() bool {
	switch p.tok.Type {
	case TextToken:
		if p.leadingSpace(true) {
			return true
		}
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "col":
			p.insertHTML()
			p.pop()
			return true
		case "template":
			return p.using(inHeadIM)
		}
	case EndTagToken:
		switch p.tok.Data {
		case "colgroup":
			if p.current().IsHTML("colgroup") {
				p.pop()
				p.mode = inTableIM
			}
			return true
		case "col":
			return true
		case "template":
			return p.using(inHeadIM)
		}
	case EOFToken:
		return p.using(inBodyIM)
	}
	if !p.current().IsHTML("colgroup") {
		// Characters are taken one at a time (13.2.6): the others are
		// ignored, and white space after them still goes in.
		if p.tok.Type == TextToken {
			p.insertText(onlySpace(p.tok.Data))
		}
		return true
	}
	p.pop()
	p.mode = inTableIM
	return false
}

func (p *treeBuilder) clearToTableBodyContext() {
	for !p.current().IsHTML("tbody", "tfoot", "thead", "template", "html") {
		p.pop()
	}
}

func (p *treeBuilder) inTableBody() bool {
	switch {
	case p.isStart("tr"):
		p.clearToTableBodyContext()
		p.insertHTML()
		p.mode = inRowIM
		return true
	case p.isStart("th", "td"):
		p.clearToTableBodyContext()
		p.insertElement("tr", HTMLNS, nil)
		p.mode = inRowIM
		return false
	case p.isEnd("tbody", "tfoot", "thead"):
		if !p.inScope(tableScope, p.tok.Data) {
			return true
		}
		p.clearToTableBodyContext()
		p.pop()
		p.mode = inTableIM
		return true
	case p.isStart("caption", "col", "colgroup", "tbody", "tfoot", "thead"), p.isEnd("table"):
		if !p.inScope(tableScope, "tbody", "thead", "tfoot") {
			return true
		}
		p.clearToTableBodyContext()
		p.pop()
		p.mode = inTableIM
		return false
	case p.isEnd("body", "caption", "col", "colgroup", "html", "td", "th", "tr"):
		return true
	}
	return p.using(inTableIM)
}

func (p *treeBuilder) clearToRowContext() {
	for !p.current().IsHTML("tr", "template", "html") {
		p.pop()
	}
}

func (p *treeBuilder) inRow() bool {
	switch {
	case p.isStart("th", "td"):
		p.clearToRowContext()
		p.insertHTML()
		p.mode = inCellIM
		p.afe = append(p.afe, marker)
		return true
	case p.isEnd("tr"):
		if !p.inScope(tableScope, "tr") {
			return true
		}
		p.clearToRowContext()
		p.pop()
		p.mode = inTableBodyIM
		return true
	case p.isStart("caption", "col", "colgroup", "tbody", "tfoot", "thead", "tr"), p.isEnd("table"):
		if !p.inScope(tableScope, "tr") {
			return true
		}
		p.clearToRowContext()
		p.pop()
		p.mode = inTableBodyIM
		return false
	case p.isEnd("tbody", "tfoot", "thead"):
		if !p.inScope(tableScope, p.tok.Data) || !p.inScope(tableScope, "tr") {
			return true
		}
		p.clearToRowContext()
		p.pop()
		p.mode = inTableBodyIM
		return false
	case p.isEnd("body", "caption", "col", "colgroup", "html", "td", "th"):
		return true
	}
	return p.using(inTableIM)
}

func (p *treeBuilder) closeCell() {
	p.generateImpliedEndTags("")
	p.popUntil("td", "th")
	p.clearAFEToMarker()
	p.mode = inRowIM
}

func (p *treeBuilder) inCell() bool {
	switch {
	case p.isEnd("td", "th"):
		if !p.inScope(tableScope, p.tok.Data) {
			return true
		}
		p.generateImpliedEndTags("")
		p.popUntil(p.tok.Data)
		p.clearAFEToMarker()
		p.mode = inRowIM
		return true
	case p.isStart("caption", "col", "colgroup", "tbody", "td", "tfoot", "th", "thead", "tr"):
		if !p.inScope(tableScope, "td", "th") {
			return true
		}
		p.closeCell()
		return false
	case p.isEnd("body", "caption", "col", "colgroup", "html"):
		return true
	case p.isEnd("table", "tbody", "tfoot", "thead", "tr"):
		if !p.inScope(tableScope, p.tok.Data) {
			return true
		}
		p.closeCell()
		return false
	}
	return p.using(inBodyIM)
}

func (p *treeBuilder) inTemplate() bool {
	switch p.tok.Type {
	case TextToken, CommentToken, ProcessingInstructionToken, DoctypeToken:
		return p.using(inBodyIM)
	case StartTagToken:
		var next insertionMode
		switch p.tok.Data {
		case "base", "basefont", "bgsound", "link", "meta", "noframes", "script", "style", "template", "title":
			return p.using(inHeadIM)
		case "caption", "colgroup", "tbody", "tfoot", "thead":
			next = inTableIM
		case "col":
			next = inColumnGroupIM
		case "tr":
			next = inTableBodyIM
		case "td", "th":
			next = inRowIM
		default:
			next = inBodyIM
		}
		p.tmplModes[len(p.tmplModes)-1] = next
		p.mode = next
		return false
	case EndTagToken:
		if p.tok.Data == "template" {
			return p.using(inHeadIM)
		}
		return true
	case EOFToken:
		if !p.hasTemplate() {
			return true
		}
		p.popUntil("template")
		p.clearAFEToMarker()
		p.tmplModes = p.tmplModes[:len(p.tmplModes)-1]
		p.resetInsertionMode()
		return false
	}
	return true
}

func (p *treeBuilder) afterBody() bool {
	switch p.tok.Type {
	case TextToken:
		ws, rest := splitSpace(p.tok.Data)
		if ws != "" {
			saved := p.tok.Data
			p.tok.Data = ws
			p.using(inBodyIM)
			p.tok.Data = saved
		}
		if rest == "" {
			return true
		}
		p.tok.Data = rest
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(p.oe[0])
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		if p.tok.Data == "html" {
			return p.using(inBodyIM)
		}
	case EndTagToken:
		if p.tok.Data == "html" {
			if p.context == nil {
				p.mode = afterAfterBodyIM
			}
			return true
		}
	case EOFToken:
		return true
	}
	p.mode = inBodyIM
	return false
}

func (p *treeBuilder) inFrameset() bool {
	switch p.tok.Type {
	case TextToken:
		p.insertText(onlySpace(p.tok.Data))
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "frameset":
			p.insertHTML()
		case "frame":
			p.insertHTML()
			p.pop()
		case "noframes":
			return p.using(inHeadIM)
		}
	case EndTagToken:
		if p.tok.Data == "frameset" && len(p.oe) > 1 {
			p.pop()
			if p.context == nil && !p.current().IsHTML("frameset") {
				p.mode = afterFramesetIM
			}
		}
	}
	return true
}

func (p *treeBuilder) afterFrameset() bool {
	switch p.tok.Type {
	case TextToken:
		p.insertText(onlySpace(p.tok.Data))
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "noframes":
			return p.using(inHeadIM)
		}
	case EndTagToken:
		if p.tok.Data == "html" {
			p.mode = afterAfterFramesetIM
		}
	}
	return true
}

func (p *treeBuilder) afterAfterBody() bool {
	switch p.tok.Type {
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(p.doc)
		return true
	case DoctypeToken:
		return p.using(inBodyIM)
	case TextToken:
		ws, rest := splitSpace(p.tok.Data)
		if ws != "" {
			saved := p.tok.Data
			p.tok.Data = ws
			p.using(inBodyIM)
			p.tok.Data = saved
		}
		if rest == "" {
			return true
		}
		p.tok.Data = rest
	case StartTagToken:
		if p.tok.Data == "html" {
			return p.using(inBodyIM)
		}
	case EOFToken:
		return true
	}
	p.mode = inBodyIM
	return false
}

func (p *treeBuilder) afterAfterFrameset() bool {
	switch p.tok.Type {
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(p.doc)
	case DoctypeToken:
		return p.using(inBodyIM)
	case TextToken:
		if ws := onlySpace(p.tok.Data); ws != "" {
			saved := p.tok.Data
			p.tok.Data = ws
			p.using(inBodyIM)
			p.tok.Data = saved
		}
	case StartTagToken:
		switch p.tok.Data {
		case "html":
			return p.using(inBodyIM)
		case "noframes":
			return p.using(inHeadIM)
		}
	}
	return true
}

// ---- foreign content ----

func (p *treeBuilder) foreign() bool {
	t := &p.tok
	switch t.Type {
	case TextToken:
		s := t.Data
		if strings.IndexByte(s, 0) >= 0 {
			s = strings.ReplaceAll(s, "\x00", "�")
		}
		p.insertText(s)
		if !allSpace(strings.ReplaceAll(t.Data, "\x00", "")) {
			p.framesetOK = false
		}
		return true
	case CommentToken, ProcessingInstructionToken:
		p.insertComment(nil)
		return true
	case DoctypeToken:
		return true
	case StartTagToken:
		breakout := false
		switch t.Data {
		case "b", "big", "blockquote", "body", "br", "center", "code", "dd", "div", "dl", "dt", "em",
			"embed", "h1", "h2", "h3", "h4", "h5", "h6", "head", "hr", "i", "img", "li", "listing",
			"menu", "meta", "nobr", "ol", "p", "pre", "ruby", "s", "small", "span", "strong", "strike",
			"sub", "sup", "table", "tt", "u", "ul", "var":
			breakout = true
		case "font":
			_, c := attrOf(t.Attr, "color")
			_, f := attrOf(t.Attr, "face")
			_, s := attrOf(t.Attr, "size")
			breakout = c || f || s
		}
		if breakout {
			p.popForeign()
			return p.step(p.mode)
		}
		acn := p.adjustedCurrent()
		ns := acn.Namespace
		switch ns {
		case MathMLNS:
			adjustMathMLAttrs(t.Attr)
		case SVGNS:
			if fixed, ok := svgTagFix[t.Data]; ok {
				t.Data = fixed
			}
			adjustSVGAttrs(t.Attr)
		}
		adjustForeignAttrs(t.Attr)
		p.insertElement(t.Data, ns, t.Attr)
		if t.SelfClosing {
			p.pop()
		}
		return true
	case EndTagToken:
		if t.Data == "br" || t.Data == "p" {
			p.popForeign()
			return p.step(p.mode)
		}
		if c := p.current(); t.Data == "script" && c.Data == "script" && c.Namespace == SVGNS {
			p.pop()
			return true
		}
		for i := len(p.oe) - 1; i >= 0; i-- {
			n := p.oe[i]
			if i == 0 {
				return true
			}
			if asciiLower(n.Data) == t.Data {
				p.popUntilNode(n)
				return true
			}
			if p.oe[i-1].Namespace == HTMLNS {
				return p.step(p.mode)
			}
		}
	}
	return true
}

// asciiLower lowers ASCII letters only, byte for byte (HTML's "ASCII
// lowercase"): other bytes, including invalid UTF-8, are kept, so indexes
// into the result are indexes into s.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func (p *treeBuilder) popForeign() {
	for {
		c := p.current()
		if c.Namespace == HTMLNS || isMathMLTextIntegrationPoint(c) || isHTMLIntegrationPoint(c) {
			return
		}
		p.pop()
	}
}

// ---- quirks ----

func doctypeMode(t Token) QuirksMode {
	pub := strings.ToLower(t.PublicID)
	sys := strings.ToLower(t.SystemID)
	if t.ForceQuirks || t.Data != "html" {
		return Quirks
	}
	if t.HasPublicID {
		switch pub {
		case "-//w3o//dtd w3 html strict 3.0//en//", "-/w3c/dtd html 4.0 transitional/en", "html":
			return Quirks
		}
		for _, pre := range quirkyPublicPrefixes {
			if strings.HasPrefix(pub, pre) {
				return Quirks
			}
		}
		noSys := !t.HasSystemID || t.SystemID == ""
		if noSys && (strings.HasPrefix(pub, "-//w3c//dtd html 4.01 frameset//") || strings.HasPrefix(pub, "-//w3c//dtd html 4.01 transitional//")) {
			return Quirks
		}
	}
	if t.HasSystemID && sys == "http://www.ibm.com/data/dtd/v11/ibmxhtml1-transitional.dtd" {
		return Quirks
	}
	if t.HasPublicID {
		if strings.HasPrefix(pub, "-//w3c//dtd xhtml 1.0 frameset//") || strings.HasPrefix(pub, "-//w3c//dtd xhtml 1.0 transitional//") {
			return LimitedQuirks
		}
		hasSys := t.HasSystemID && t.SystemID != ""
		if hasSys && (strings.HasPrefix(pub, "-//w3c//dtd html 4.01 frameset//") || strings.HasPrefix(pub, "-//w3c//dtd html 4.01 transitional//")) {
			return LimitedQuirks
		}
	}
	return NoQuirks
}

var quirkyPublicPrefixes = []string{
	"+//silmaril//dtd html pro v0r11 19970101//",
	"-//as//dtd html 3.0 aswedit + extensions//",
	"-//advasoft ltd//dtd html 3.0 aswedit + extensions//",
	"-//ietf//dtd html 2.0 level 1//",
	"-//ietf//dtd html 2.0 level 2//",
	"-//ietf//dtd html 2.0 strict level 1//",
	"-//ietf//dtd html 2.0 strict level 2//",
	"-//ietf//dtd html 2.0 strict//",
	"-//ietf//dtd html 2.0//",
	"-//ietf//dtd html 2.1e//",
	"-//ietf//dtd html 3.0//",
	"-//ietf//dtd html 3.2 final//",
	"-//ietf//dtd html 3.2//",
	"-//ietf//dtd html 3//",
	"-//ietf//dtd html level 0//",
	"-//ietf//dtd html level 1//",
	"-//ietf//dtd html level 2//",
	"-//ietf//dtd html level 3//",
	"-//ietf//dtd html strict level 0//",
	"-//ietf//dtd html strict level 1//",
	"-//ietf//dtd html strict level 2//",
	"-//ietf//dtd html strict level 3//",
	"-//ietf//dtd html strict//",
	"-//ietf//dtd html//",
	"-//metrius//dtd metrius presentational//",
	"-//microsoft//dtd internet explorer 2.0 html strict//",
	"-//microsoft//dtd internet explorer 2.0 html//",
	"-//microsoft//dtd internet explorer 2.0 tables//",
	"-//microsoft//dtd internet explorer 3.0 html strict//",
	"-//microsoft//dtd internet explorer 3.0 html//",
	"-//microsoft//dtd internet explorer 3.0 tables//",
	"-//netscape comm. corp.//dtd html//",
	"-//netscape comm. corp.//dtd strict html//",
	"-//o'reilly and associates//dtd html 2.0//",
	"-//o'reilly and associates//dtd html extended 1.0//",
	"-//o'reilly and associates//dtd html extended relaxed 1.0//",
	"-//sq//dtd html 2.0 hotmetal + extensions//",
	"-//softquad software//dtd hotmetal pro 6.0::19990601::extensions to html 4.0//",
	"-//softquad//dtd hotmetal pro 4.0::19971010::extensions to html 4.0//",
	"-//spyglass//dtd html 2.0 extended//",
	"-//sun microsystems corp.//dtd hotjava html//",
	"-//sun microsystems corp.//dtd hotjava strict html//",
	"-//w3c//dtd html 3 1995-03-24//",
	"-//w3c//dtd html 3.2 draft//",
	"-//w3c//dtd html 3.2 final//",
	"-//w3c//dtd html 3.2//",
	"-//w3c//dtd html 3.2s draft//",
	"-//w3c//dtd html 4.0 frameset//",
	"-//w3c//dtd html 4.0 transitional//",
	"-//w3c//dtd html experimental 19960712//",
	"-//w3c//dtd html experimental 970421//",
	"-//w3c//dtd w3 html//",
	"-//w3o//dtd w3 html 3.0//",
	"-//webtechs//dtd mozilla html 2.0//",
	"-//webtechs//dtd mozilla html//",
}

// ---- attribute adjustments ----

func adjustMathMLAttrs(attr []Attribute) {
	for i := range attr {
		if attr[i].Key == "definitionurl" {
			attr[i].Key = "definitionURL"
		}
	}
}

func adjustSVGAttrs(attr []Attribute) {
	for i := range attr {
		if fixed, ok := svgAttrFix[attr[i].Key]; ok {
			attr[i].Key = fixed
		}
	}
}

func adjustForeignAttrs(attr []Attribute) {
	for i := range attr {
		switch k := attr[i].Key; k {
		case "xlink:actuate", "xlink:arcrole", "xlink:href", "xlink:role", "xlink:show", "xlink:title", "xlink:type":
			attr[i] = Attribute{Namespace: XLinkNS, Prefix: "xlink", Key: k[6:], Val: attr[i].Val}
		case "xml:lang", "xml:space":
			attr[i] = Attribute{Namespace: XMLNS, Prefix: "xml", Key: k[4:], Val: attr[i].Val}
		case "xmlns":
			attr[i] = Attribute{Namespace: XMLNSNS, Key: "xmlns", Val: attr[i].Val}
		case "xmlns:xlink":
			attr[i] = Attribute{Namespace: XMLNSNS, Prefix: "xmlns", Key: "xlink", Val: attr[i].Val}
		}
	}
}

var svgTagFix = map[string]string{
	"altglyph": "altGlyph", "altglyphdef": "altGlyphDef", "altglyphitem": "altGlyphItem",
	"animatecolor": "animateColor", "animatemotion": "animateMotion", "animatetransform": "animateTransform",
	"clippath": "clipPath", "feblend": "feBlend", "fecolormatrix": "feColorMatrix",
	"fecomponenttransfer": "feComponentTransfer", "fecomposite": "feComposite",
	"feconvolvematrix": "feConvolveMatrix", "fediffuselighting": "feDiffuseLighting",
	"fedisplacementmap": "feDisplacementMap", "fedistantlight": "feDistantLight",
	"fedropshadow": "feDropShadow", "feflood": "feFlood", "fefunca": "feFuncA", "fefuncb": "feFuncB",
	"fefuncg": "feFuncG", "fefuncr": "feFuncR", "fegaussianblur": "feGaussianBlur", "feimage": "feImage",
	"femerge": "feMerge", "femergenode": "feMergeNode", "femorphology": "feMorphology",
	"feoffset": "feOffset", "fepointlight": "fePointLight", "fespecularlighting": "feSpecularLighting",
	"fespotlight": "feSpotLight", "fetile": "feTile", "feturbulence": "feTurbulence",
	"foreignobject": "foreignObject", "glyphref": "glyphRef", "lineargradient": "linearGradient",
	"radialgradient": "radialGradient", "textpath": "textPath",
}

var svgAttrFix = map[string]string{
	"attributename": "attributeName", "attributetype": "attributeType", "basefrequency": "baseFrequency",
	"baseprofile": "baseProfile", "calcmode": "calcMode", "clippathunits": "clipPathUnits",
	"diffuseconstant": "diffuseConstant", "edgemode": "edgeMode", "filterunits": "filterUnits",
	"glyphref": "glyphRef", "gradienttransform": "gradientTransform", "gradientunits": "gradientUnits",
	"kernelmatrix": "kernelMatrix", "kernelunitlength": "kernelUnitLength", "keypoints": "keyPoints",
	"keysplines": "keySplines", "keytimes": "keyTimes", "lengthadjust": "lengthAdjust",
	"limitingconeangle": "limitingConeAngle", "markerheight": "markerHeight", "markerunits": "markerUnits",
	"markerwidth": "markerWidth", "maskcontentunits": "maskContentUnits", "maskunits": "maskUnits",
	"numoctaves": "numOctaves", "pathlength": "pathLength", "patterncontentunits": "patternContentUnits",
	"patterntransform": "patternTransform", "patternunits": "patternUnits", "pointsatx": "pointsAtX",
	"pointsaty": "pointsAtY", "pointsatz": "pointsAtZ", "preservealpha": "preserveAlpha",
	"preserveaspectratio": "preserveAspectRatio", "primitiveunits": "primitiveUnits", "refx": "refX",
	"refy": "refY", "repeatcount": "repeatCount", "repeatdur": "repeatDur",
	"requiredextensions": "requiredExtensions", "requiredfeatures": "requiredFeatures",
	"specularconstant": "specularConstant", "specularexponent": "specularExponent",
	"spreadmethod": "spreadMethod", "startoffset": "startOffset", "stddeviation": "stdDeviation",
	"stitchtiles": "stitchTiles", "surfacescale": "surfaceScale", "systemlanguage": "systemLanguage",
	"tablevalues": "tableValues", "targetx": "targetX", "targety": "targetY", "textlength": "textLength",
	"viewbox": "viewBox", "viewtarget": "viewTarget", "xchannelselector": "xChannelSelector",
	"ychannelselector": "yChannelSelector", "zoomandpan": "zoomAndPan",
}

// childrenParsed runs the "HTML element children parsed steps" that
// affect the tree: an option's content is cloned into its select's
// selectedcontent elements.
func (p *treeBuilder) childrenParsed(n *Node) {
	if n.Namespace != HTMLNS {
		return
	}
	switch n.Data {
	case "option":
		sel := nearestSelect(n)
		if sel == nil {
			return
		}
		if _, multi := sel.Attrib("multiple"); multi {
			return
		}
		// Whether n is the select's selected option is tracked
		// incrementally (see selectedOption for the rule): options
		// close in tree order.
		st := p.selState[sel]
		if st == nil {
			if p.selState == nil {
				p.selState = map[*Node]*selectState{}
			}
			st = &selectState{}
			p.selState[sel] = st
		}
		_, selected := n.Attrib("selected")
		_, disabled := n.Attrib("disabled")
		chosen := false
		switch {
		case selected:
			chosen, st.hasSelected = true, true
		case !st.hasSelected && !disabled && !st.hasFirst:
			chosen = true
		}
		if !disabled {
			st.hasFirst = true
		}
		if chosen && p.selectedContent {
			updateSelectedContent(sel, n)
		}
	}
}

// selectState is what the parser knows of a select's options so far.
type selectState struct{ hasSelected, hasFirst bool }

// nearestSelect is "get the nearest ancestor select": the parent, or an
// optgroup parent's parent.
func nearestSelect(n *Node) *Node {
	for a := n.Parent; a != nil; a = a.Parent {
		if a.IsHTML("select") {
			return a
		}
		if a.IsHTML("datalist", "hr", "option", "optgroup") && a != n.Parent {
			return nil
		}
		if a.IsHTML("datalist", "hr", "option") {
			return nil
		}
	}
	return nil
}

func updateSelectedContent(sel, opt *Node) {
	sel.Descendants(func(c *Node) bool {
		if c.IsHTML("selectedcontent") {
			for c.FirstChild != nil {
				c.RemoveChild(c.FirstChild)
			}
			for k := opt.FirstChild; k != nil; k = k.NextSibling {
				c.AppendChild(k.Clone(true))
			}
			return false
		}
		return !c.IsHTML("option")
	})
}
