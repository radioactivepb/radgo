package dom

// CharacterData is the shared part of Text, CDATASection, Comment and
// ProcessingInstruction. Data is a WTF-8 string; every offset and count
// in its methods is in UTF-16 code units, as the standard says, and
// [ErrIndexSize] reports an offset past Length.
type CharacterData struct {
	Node
	data string
	u16  int32 // cached UTF-16 length, -1 when unknown
}

// Data returns the data.
func (c *CharacterData) Data() string { return c.data }

// SetData implements the data setter ("replace data" of the whole
// range): mutation record, live-range [Change], invalidation.
func (c *CharacterData) SetData(s string) { panic("unimplemented") }

// Length returns the length in UTF-16 code units (cached; O(len) on the
// first call after a change).
func (c *CharacterData) Length() int { panic("unimplemented") }

// SubstringData implements substringData.
func (c *CharacterData) SubstringData(offset, count int) (string, error) {
	panic("unimplemented")
}

// AppendData implements appendData.
func (c *CharacterData) AppendData(s string) { panic("unimplemented") }

// InsertData implements insertData.
func (c *CharacterData) InsertData(offset int, s string) error { panic("unimplemented") }

// DeleteData implements deleteData.
func (c *CharacterData) DeleteData(offset, count int) error { panic("unimplemented") }

// ReplaceData implements replaceData, the primitive the others use.
func (c *CharacterData) ReplaceData(offset, count int, s string) error { panic("unimplemented") }

// Text is a Text node, or a CDATASection node when Type is
// [CDATASectionNode].
type Text struct{ CharacterData }

func (t *Text) node() *Node { return &t.Node }

// SplitText implements splitText: the new Text node holds the data from
// offset on and is inserted after t when t has a parent; live ranges are
// updated through [Change] ([ChangeSplit]).
func (t *Text) SplitText(offset int) (*Text, error) { panic("unimplemented") }

// WholeText implements wholeText.
func (t *Text) WholeText() string { panic("unimplemented") }

// Comment is a Comment node.
type Comment struct{ CharacterData }

func (c *Comment) node() *Node { return &c.Node }

// ProcessingInstruction is a ProcessingInstruction node. The HTML
// parser creates them for <?target data?> (see web/html).
type ProcessingInstruction struct {
	CharacterData
	target string
}

func (p *ProcessingInstruction) node() *Node { return &p.Node }

// Target returns the target.
func (p *ProcessingInstruction) Target() string { return p.target }

// DocumentType is a doctype node.
type DocumentType struct {
	Node
	name, publicID, systemID string
}

func (d *DocumentType) node() *Node { return &d.Node }

// Name returns the doctype name.
func (d *DocumentType) Name() string { return d.name }

// PublicID returns publicId.
func (d *DocumentType) PublicID() string { return d.publicID }

// SystemID returns systemId.
func (d *DocumentType) SystemID() string { return d.systemID }

// DocumentFragment is a DocumentFragment node. ShadowRoot will be a
// fragment with a host (later); the host field is reserved for it.
type DocumentFragment struct {
	Node
	host *Element // template: the template element; shadow root (later): the host
}

func (f *DocumentFragment) node() *Node { return &f.Node }

// GetElementByID implements NonElementParentNode.getElementById on a
// fragment: a tree walk (fragments have no id index).
func (f *DocumentFragment) GetElementByID(id string) *Element { panic("unimplemented") }

// QuerySelector implements querySelector on a fragment.
func (f *DocumentFragment) QuerySelector(selectors string) (*Element, error) {
	panic("unimplemented")
}

// QuerySelectorAll implements querySelectorAll on a fragment.
func (f *DocumentFragment) QuerySelectorAll(selectors string) (*NodeList, error) {
	panic("unimplemented")
}
