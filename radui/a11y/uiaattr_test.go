package a11y

import (
	"math"
	"testing"
	"unsafe"
)

func variantArgs(v variant) []uintptr {
	if hostABI == abi386 {
		q := (*[4]uint32)(unsafe.Pointer(&v))
		return []uintptr{uintptr(q[0]), uintptr(q[1]), uintptr(q[2]), uintptr(q[3])}
	}
	p := testMem.alloc(unsafe.Sizeof(variant{}))
	*(*variant)(ptrAt(p)) = v
	return []uintptr{p}
}

// TestUIATextAttributes: attributes, the Format unit and links of a text
// with runs.
func TestUIATextAttributes(t *testing.T) {
	r := newRig(t)
	// "Title\n" is a heading; "é😀 " comes before the bold word, so byte
	// and UTF-16 offsets differ; "here" is a link.
	const s = "Title\né😀 bold and here now"
	const link = 100
	tr := testTree()
	n := tr.Nodes[7]
	n.Text = &Text{Value: s, Runs: []TextRun{
		{Start: 0, End: 5, Heading: 2},
		{Start: 13, End: 17, Attrs: TextBold | TextStrikethrough},
		{Start: 22, End: 26, Link: link},
	}}
	n.Children = []uint64{link}
	tr.Nodes[link] = &Node{ID: link, Role: RoleLink, Name: "here"}
	r.ad.Update(1, tr)
	r.flush()
	root := r.root(rigHWND)
	tp := r.pattern(r.element(root, 7), uiaTextPatternID)
	out := testMem.alloc(ptrSize)
	moved := testMem.alloc(4)
	text := func(rg uintptr) string {
		t.Helper()
		if hr := hresult(comCall(rg, 12, uintptr(math.MaxUint32), out)); hr != sOK {
			t.Fatalf("GetText: %#x", hr)
		}
		v, _ := bstrString(readWord(out), 1000)
		outside.freeBSTR(readWord(out))
		return v
	}
	attr := func(rg uintptr, id int) variant {
		t.Helper()
		v := testMem.alloc(unsafe.Sizeof(variant{}))
		if hr := hresult(comCall(rg, 9, uintptr(id), v)); hr != sOK {
			t.Fatalf("GetAttributeValue(%d): %#x", id, hr)
		}
		return *(*variant)(ptrAt(v))
	}
	i4 := func(rg uintptr, id int) int32 {
		t.Helper()
		v := attr(rg, id)
		if v.vt != vtI4 {
			t.Fatalf("attribute %d has type %d", id, v.vt)
		}
		return v.i4()
	}

	comCall(tp, 7, out)
	doc := r.keep(readWord(out))
	clone := func() uintptr {
		comCall(doc, 3, out)
		return r.keep(readWord(out))
	}

	// The Format unit follows the runs; a heading keeps its line break.
	rg := clone()
	comCall(rg, 15, textEndpointEnd, textEndpointStart, doc) // collapse to the start
	comCall(rg, 6, textUnitFormat)
	var got []string
	for range 10 {
		got = append(got, text(rg))
		comCall(rg, 13, textUnitFormat, 1, moved)
		if *(*int32)(ptrAt(moved)) == 0 {
			break
		}
	}
	want := []string{"Title\n", "é😀 ", "bold", " and ", "here", " now"}
	if len(got) != len(want) {
		t.Fatalf("format units %q, want %q", got, want)
	}
	for k := range want {
		if got[k] != want[k] {
			t.Errorf("format unit %d = %q, want %q", k, got[k], want[k])
		}
	}

	find := func(id int, v variant, backward uintptr) uintptr {
		t.Helper()
		args := append([]uintptr{uintptr(id)}, variantArgs(v)...)
		if hr := hresult(comCall(doc, 7, append(args, backward, out)...)); hr != sOK {
			t.Fatalf("FindAttribute(%d): %#x", id, hr)
		}
		p := readWord(out)
		if p != 0 {
			r.keep(p)
		}
		return p
	}
	var bold, heading variant
	bold.setI4(700)
	heading.setI4(uiaStyleHeading1 + 1)
	b := find(uiaFontWeightAttributeID, bold, 0)
	if b == 0 || text(b) != "bold" {
		t.Fatal("bold text not found")
	}
	h := find(uiaStyleIDAttributeID, heading, 1)
	if h == 0 || text(h) != "Title" {
		t.Fatal("heading not found")
	}
	var h3 variant
	h3.setI4(uiaStyleHeading1 + 2)
	if find(uiaStyleIDAttributeID, h3, 0) != 0 {
		t.Error("found a level 3 heading")
	}

	if v := i4(b, uiaFontWeightAttributeID); v != 700 {
		t.Errorf("weight of bold %d", v)
	}
	if v := i4(b, uiaStrikethroughStyleAttributeID); v != uiaLineSingle {
		t.Errorf("strikethrough %d", v)
	}
	if v := attr(b, uiaIsItalicAttributeID); v.vt != vtBool || v.boolean() {
		t.Errorf("italic %+v", v)
	}
	if v := attr(doc, uiaFontWeightAttributeID); v.vt != vtUnknown || v.ptr() != fakeMixed {
		t.Errorf("weight of the document %+v, want mixed", v)
	}
	// The heading's line, with its break, is one style.
	line := clone()
	comCall(line, 15, textEndpointEnd, textEndpointStart, doc)
	comCall(line, 6, textUnitLine)
	if s := text(line); s != "Title\n" {
		t.Fatalf("line %q", s)
	}
	if v := i4(line, uiaStyleIDAttributeID); v != uiaStyleHeading1+1 {
		t.Errorf("style of the heading line %d", v)
	}
	if v := attr(doc, 40008); v.vt != vtEmpty { // the fake's "not supported" is 0
		t.Errorf("foreground colour %+v", v)
	}

	// Links: inside the text and as its children.
	l := clone()
	comCall(l, 6, textUnitDocument)
	if hr := hresult(comCall(l, 20, out)); hr != sOK {
		t.Fatalf("GetChildren: %#x", hr)
	}
	sa := readWord(out)
	kids := arrayWords(sa)
	if len(kids) != 1 {
		t.Fatalf("%d children", len(kids))
	}
	clientAddRef(kids[0])
	outside.destroyArray(sa)
	kid, hr := clientQI(kids[0], &iidIRawElementProviderSimple)
	if hr != sOK {
		t.Fatalf("child: %#x", hr)
	}
	r.keep(kid)
	clientRelease(kids[0])
	if id := r.nodeID(kid); id != link {
		t.Errorf("child is node %d", id)
	}
	if hr := hresult(comCall(tp, 5, kid, out)); hr != sOK { // RangeFromChild
		t.Fatalf("RangeFromChild: %#x", hr)
	}
	in := r.keep(readWord(out))
	if s := text(in); s != "here" {
		t.Errorf("RangeFromChild %q", s)
	}
	comCall(in, 11, out) // GetEnclosingElement
	if id := r.nodeID(r.keep(readWord(out))); id != link {
		t.Errorf("enclosing element of the link is %d", id)
	}
	comCall(doc, 11, out)
	if id := r.nodeID(r.keep(readWord(out))); id != 7 {
		t.Errorf("enclosing element of the document is %d", id)
	}
}

// TestFormatSpan: offsets from a widget that are out of order or past
// the end never panic or give a span that misses b.
func TestFormatSpan(t *testing.T) {
	tx := &Text{Value: "ab\ncd", Runs: []TextRun{{Start: 4, End: 99}, {Start: -3, End: 1}, {Start: 2, End: 2}}}
	for b := range len(tx.Value) {
		s, e := formatSpan(tx, b)
		if s > b || e <= b || s < 0 || e > len(tx.Value) {
			t.Errorf("formatSpan(%d) = %d, %d", b, s, e)
		}
		for _, id := range []int32{uiaStyleIDAttributeID, uiaFontWeightAttributeID} {
			rangeValue(tx, id, b, len(tx.Value))
			findAttr(tx, id, 0, len(tx.Value), true, func(attrValue) bool { return b%2 == 0 })
		}
	}
}

// TestTextSpanWholeCharacters: a run that starts or ends inside a
// character gives spans and links of whole characters.
func TestTextSpanWholeCharacters(t *testing.T) {
	tx := &Text{Value: "a\U0001F600b", Runs: []TextRun{{Start: 1, End: 3, Attrs: TextBold}, {Start: 3, End: 6, Link: 9}}}
	for at := -1; at <= len(tx.Value)+1; at++ {
		r := textSpan(tx, at)
		want := charStart(tx.Value, min(at, len(tx.Value)-1))
		if r.Start > want || r.End <= want || charStart(tx.Value, r.Start) != r.Start || charStart(tx.Value, r.End) != r.End {
			t.Errorf("textSpan(%d) = %d, %d", at, r.Start, r.End)
		}
	}
	if l := textLinks(tx); len(l) != 1 || l[0].start != 1 || l[0].end != 6 {
		t.Errorf("links %+v", l)
	}
	for _, st := range axStyles(tx, 0, len(tx.Value)) {
		if st.r.loc < 0 || st.r.loc+st.r.n > 4 {
			t.Errorf("style %+v past the 4 units", st)
		}
	}
}

// TestUIATextReadOnly: IsReadOnly is served with and without runs, and is
// what the Value pattern says.
func TestUIATextReadOnly(t *testing.T) {
	r := newRig(t)
	runs := []TextRun{{Start: 0, End: 1, Attrs: TextBold}}
	for _, c := range []struct {
		name   string
		states State
		runs   []TextRun
		want   bool
	}{
		{"editable", Editable, nil, false},
		{"editable with runs", Editable, runs, false},
		{"read-only", Editable | ReadOnly, nil, true},
		{"read-only with runs", Editable | ReadOnly, runs, true},
		{"not editable", 0, nil, true},
		{"disabled", Editable | Disabled, nil, true},
	} {
		for _, s := range []string{"some text", ""} {
			tr := testTree()
			n := tr.Nodes[7]
			n.States = n.States&^(Editable|ReadOnly|Disabled) | c.states
			n.Text = &Text{Value: s, Runs: c.runs}
			r.ad.Update(1, tr)
			r.flush()
			el := r.element(r.root(rigHWND), 7)
			out := testMem.alloc(ptrSize)
			if hr := hresult(comCall(r.pattern(el, uiaValuePatternID), 5, out)); hr != sOK || (*(*int32)(ptrAt(out)) != 0) != c.want {
				t.Errorf("%s: IValueProvider says %d, %#x", c.name, *(*int32)(ptrAt(out)), hr)
			}
			comCall(r.pattern(el, uiaTextPatternID), 7, out)
			doc := r.keep(readWord(out))
			p := testMem.alloc(unsafe.Sizeof(variant{}))
			if hr := hresult(comCall(doc, 9, uiaIsReadOnlyAttributeID, p)); hr != sOK {
				t.Fatalf("GetAttributeValue: %#x", hr)
			}
			if v := *(*variant)(ptrAt(p)); v.vt != vtBool || v.boolean() != c.want {
				t.Errorf("%s, %q: attribute %+v, want %v", c.name, s, v, c.want)
			}
			for _, want := range []bool{false, true} {
				var v variant
				v.setBool(want)
				args := append([]uintptr{uiaIsReadOnlyAttributeID}, variantArgs(v)...)
				if hr := hresult(comCall(doc, 7, append(args, 0, out)...)); hr != sOK {
					t.Fatalf("FindAttribute: %#x", hr)
				}
				q := readWord(out)
				if q != 0 {
					r.keep(q)
				}
				if (q != 0) != (want == c.want) {
					t.Errorf("%s, %q: FindAttribute(%v) found %v", c.name, s, want, q != 0)
				}
			}
		}
	}
}

// A word's range has the plain space after it, which must not make the
// word's format mixed (#296).
func TestRangeValueSpaceAfter(t *testing.T) {
	const v = "Plain bold it no  \n x"
	tx := &Text{Value: v, Runs: []TextRun{
		{Start: 6, End: 10, Attrs: TextBold},
		{Start: 11, End: 13, Attrs: TextItalic},
		{Start: 14, End: 16, Attrs: TextStrikethrough},
	}}
	for _, c := range []struct {
		id     int32
		bs, be int
		want   int32
		mixed  bool
	}{
		{uiaFontWeightAttributeID, 6, 11, 700, false},
		{uiaFontWeightAttributeID, 6, 10, 700, false},
		{uiaFontWeightAttributeID, 10, 11, 400, false}, // the space alone
		{uiaFontWeightAttributeID, 5, 11, 0, true},     // a space before counts
		{uiaFontWeightAttributeID, 0, 11, 0, true},
		{uiaFontWeightAttributeID, 6, 13, 0, true},
		{uiaIsItalicAttributeID, 11, 14, 1, false},
		{uiaStrikethroughStyleAttributeID, 14, 18, uiaLineSingle, false},
		{uiaStrikethroughStyleAttributeID, 14, 20, uiaLineSingle, false},
		{uiaStrikethroughStyleAttributeID, 16, 20, 0, false},
	} {
		got, mixed, ok := rangeValue(tx, c.id, c.bs, c.be)
		if n := got.n; !ok || mixed != c.mixed || !mixed && n != c.want {
			t.Errorf("attribute %d of %q: %+v, mixed %v", c.id, v[c.bs:c.be], got, mixed)
		}
	}
}

// TestUIALinkAndHeadingOnce: a link with a bold word is one Format unit
// and no child of its own text, and a heading element does not say its
// level in its text again (#296).
func TestUIALinkAndHeadingOnce(t *testing.T) {
	r := newRig(t)
	const s = "Plain a new link end"
	const link = 100
	tr := testTree()
	n := tr.Nodes[7]
	n.Text = &Text{Value: s, Runs: []TextRun{
		{Start: 6, End: 8, Link: link, Heading: 1},
		{Start: 8, End: 11, Attrs: TextBold, Link: link, Heading: 1},
		{Start: 11, End: 16, Link: link, Heading: 1},
	}}
	n.Children = []uint64{link}
	tr.Nodes[link] = &Node{ID: link, Role: RoleLink, Name: "a new link"}
	for b := range len(s) {
		want := [2]int{0, 6}
		if b >= 16 {
			want = [2]int{16, len(s)}
		} else if b >= 6 {
			want = [2]int{6, 16}
		}
		if st, en := formatSpan(n.Text, b); st != want[0] || en != want[1] {
			t.Errorf("format unit at %d: [%d %d), want %v", b, st, en, want)
		}
	}
	for _, role := range []Role{RoleTextArea, RoleHeading} {
		n.Role, n.Level = role, 1
		r.ad.Update(1, tr)
		r.flush()
		tp := r.pattern(r.element(r.root(rigHWND), 7), uiaTextPatternID)
		out := testMem.alloc(ptrSize)
		comCall(tp, 7, out)
		doc := r.keep(readWord(out))
		children := func(rg uintptr) int {
			t.Helper()
			if hr := hresult(comCall(rg, 20, out)); hr != sOK {
				t.Fatalf("GetChildren: %#x", hr)
			}
			sa := readWord(out)
			defer outside.destroyArray(sa)
			return len(arrayWords(sa))
		}
		if k := children(doc); k != 1 {
			t.Errorf("%v: the text has %d children", role, k)
		}
		kid, hr := clientQI(r.element(r.root(rigHWND), link), &iidIRawElementProviderSimple)
		if hr != sOK {
			t.Fatalf("link: %#x", hr)
		}
		r.keep(kid)
		if hr := hresult(comCall(tp, 5, kid, out)); hr != sOK { // RangeFromChild
			t.Fatalf("%v: RangeFromChild: %#x", role, hr)
		}
		in := r.keep(readWord(out))
		if k := children(in); k != 0 {
			t.Errorf("%v: the link's text has %d children", role, k)
		}
		comCall(in, 11, out) // GetEnclosingElement
		if id := r.nodeID(r.keep(readWord(out))); id != link {
			t.Errorf("%v: the link's text is in node %d", role, id)
		}
		want := int32(uiaStyleHeading1)
		if role == RoleHeading {
			want = uiaStyleNormal
		}
		v := testMem.alloc(unsafe.Sizeof(variant{}))
		if hr := hresult(comCall(in, 9, uiaStyleIDAttributeID, v)); hr != sOK || (*variant)(ptrAt(v)).i4() != want {
			t.Errorf("%v: style %d (%#x), want %d", role, (*variant)(ptrAt(v)).i4(), hr, want)
		}
	}
}

// TestUIALinkTextChild: a link in a text is an embedded object with
// TextChild, naming its container and its range there; another link has
// none (#316).
func TestUIALinkTextChild(t *testing.T) {
	r := newRig(t)
	const link, alone = 100, 101
	tr := testTree()
	n := tr.Nodes[7]
	n.Text = &Text{Value: "Plain a new link end", Runs: []TextRun{
		{Start: 6, End: 8, Link: link},
		{Start: 8, End: 11, Attrs: TextBold, Link: link},
		{Start: 11, End: 16, Link: link},
	}}
	n.Children = []uint64{link}
	tr.Nodes[link] = &Node{ID: link, Role: RoleLink, Name: "a new link"}
	tr.Nodes[alone] = &Node{ID: alone, Role: RoleLink, Name: "alone"}
	tr.Nodes[3].Children = append(tr.Nodes[3].Children, alone)
	r.ad.Update(1, tr)
	r.flush()

	if p := r.pattern(r.element(r.root(rigHWND), alone), uiaTextChildPatternID); p != 0 {
		t.Error("a link outside a text has TextChild")
	}
	el := r.element(r.root(rigHWND), link)
	tc := r.pattern(el, uiaTextChildPatternID)
	if tc == 0 {
		t.Fatal("the link in a text has no TextChild")
	}
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(tc, 3, out)); hr != sOK { // get_TextContainer
		t.Fatalf("get_TextContainer: %#x", hr)
	}
	if id := r.nodeID(r.keep(readWord(out))); id != 7 {
		t.Errorf("container is node %d", id)
	}
	if hr := hresult(comCall(tc, 4, out)); hr != sOK { // get_TextRange
		t.Fatalf("get_TextRange: %#x", hr)
	}
	rg := r.keep(readWord(out))
	text := testMem.alloc(ptrSize)
	if hr := hresult(comCall(rg, 12, uintptr(math.MaxUint32), text)); hr != sOK { // GetText(-1)
		t.Fatalf("GetText: %#x", hr)
	}
	if got, _ := bstrString(readWord(text), 100); got != "a new link" {
		t.Errorf("range text %q", got)
	}
	outside.freeBSTR(readWord(text))
	comCall(rg, 11, out) // GetEnclosingElement
	if id := r.nodeID(r.keep(readWord(out))); id != link {
		t.Errorf("the range is in node %d", id)
	}

	// The link leaves the text: the pattern goes with it.
	tr2 := testTree()
	n = tr2.Nodes[7]
	n.Text = &Text{Value: "Plain end"}
	n.Children = []uint64{link}
	tr2.Nodes[link] = &Node{ID: link, Role: RoleLink, Name: "a new link"}
	r.ad.Update(1, tr2)
	r.flush()
	if p := r.pattern(el, uiaTextChildPatternID); p != 0 {
		t.Error("TextChild outlives the link's text")
	}
	if hr := hresult(comCall(tc, 4, out)); hr != uiaEInvalidOperation {
		t.Errorf("get_TextRange of a link gone from the text: %#x", hr)
	}
}
