package toml

import (
	"bytes"
	"fmt"
	"reflect"
)

// recorder records, while a document is parsed, the byte offset of every
// value and the keys the document defines, in document order. It keeps
// them in a tree of nodes, so its memory grows with the number of keys
// and values, not with their depth.
type recorder struct {
	src  []byte // the source as parsed; offsets refer to it
	root *node
	keys []keyRec
}

type keyRec struct {
	n  *node
	at int // byte offset of the key, or of the header for a table
}

// node is a value of the document, found by its indexed path: the keys
// from the root, with the index of each array element.
type node struct {
	plain *pnode // the node's path without array indices
	kids  map[string]*node
	at    int   // byte offset of the value, or of the header for a table
	mark  uint8 // markNode, markTree: how it was decoded
	dec   bool  // it was decoded, or something around it was (Metadata)
}

// pnode is a key path without array indices.
type pnode struct {
	parent  *pnode
	name    string
	kids    map[string]*pnode
	defined bool // the document defines this key or one inside it
}

func newRecorder(src []byte) *recorder {
	return &recorder{src: src, root: &node{plain: &pnode{}}}
}

// child returns n's child named s, creating it at byte offset at; index
// marks an array element, which shares n's plain path.
func (n *node) child(s string, index bool, at int) *node {
	if c := n.kids[s]; c != nil {
		return c
	}
	if n.kids == nil {
		n.kids = map[string]*node{}
	}
	c := &node{plain: n.plain, at: at}
	if !index {
		c.plain = n.plain.child(s)
	}
	n.kids[s] = c
	return c
}

func (p *pnode) child(s string) *pnode {
	if c := p.kids[s]; c != nil {
		return c
	}
	if p.kids == nil {
		p.kids = map[string]*pnode{}
	}
	c := &pnode{parent: p, name: s}
	p.kids[s] = c
	return c
}

// path returns the key parts from the root to p.
func (p *pnode) path() []string {
	var out []string
	for q := p; q != nil && q.parent != nil; q = q.parent {
		out = append(out, q.name)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// addKey records that the document defines the key at node n, starting at
// byte offset at.
func (r *recorder) addKey(n *node, at int) {
	r.keys = append(r.keys, keyRec{n, at})
	for p := n.plain; p != nil && !p.defined; p = p.parent {
		p.defined = true
	}
}

// keyValue records key k (possibly dotted) set in the table at base, its
// parts starting at keyAt, its value at valueAt, and returns the value's
// node. Each part of a dotted key is recorded the first time it appears.
func (r *recorder) keyValue(base *node, k []string, keyAt []int, valueAt int) *node {
	n := base
	for i, s := range k[:len(k)-1] {
		if c := n.kids[s]; c != nil {
			n = c
			continue
		}
		n = n.child(s, false, keyAt[i])
		r.addKey(n, keyAt[i])
	}
	n = n.child(k[len(k)-1], false, valueAt)
	r.addKey(n, keyAt[len(k)-1])
	return n
}

// lookup returns the node for a path, or nil.
func (r *recorder) lookup(path []string) *node {
	n := r.root
	for _, s := range path {
		if n = n.kids[s]; n == nil {
			return nil
		}
	}
	return n
}

// lineCol turns byte offset at into a 1-based line and byte column.
func lineCol(src []byte, at int) (int, int) {
	at = min(at, len(src))
	return 1 + bytes.Count(src[:at], []byte{'\n'}), at - bytes.LastIndexByte(src[:at], '\n')
}

// locate fills in the position of a *DecodeError from its key: the
// value's, or that of the deepest table around it the document has.
func (r *recorder) locate(err error) error {
	de, ok := err.(*DecodeError)
	if !ok || de == nil || de.path == nil || de.Line != 0 {
		return err
	}
	n, at := r.root, -1
	for _, s := range *de.path {
		if n = n.kids[s]; n == nil {
			break
		}
		at = n.at
	}
	if at >= 0 {
		de.Line, de.Column = lineCol(r.src, at)
	}
	return err
}

// root decodes document m into the value v points to.
func (d *decodeState) root(m map[string]any, v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return &DecodeError{Msg: fmt.Sprintf("Unmarshal needs a non-nil pointer, got %T", v)}
	}
	return d.value(nil, m, rv.Elem())
}
