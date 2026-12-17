package pdf

import (
	"fmt"
	"sort"
	"strings"
)

// Rect is a rectangle in PDF user space, normalized so that X0 <= X1 and
// Y0 <= Y1.
type Rect struct{ X0, Y0, X1, Y1 float64 }

// Dx returns the width.
func (r Rect) Dx() float64 { return r.X1 - r.X0 }

// Dy returns the height.
func (r Rect) Dy() float64 { return r.Y1 - r.Y0 }

func (r Rect) intersect(s Rect) Rect {
	out := Rect{max(r.X0, s.X0), max(r.Y0, s.Y0), min(r.X1, s.X1), min(r.Y1, s.Y1)}
	if out.X0 >= out.X1 || out.Y0 >= out.Y1 {
		return r
	}
	return out
}

// RectOf converts a four-number PDF array into a Rect. It reports false
// when o is not such an array.
func (r *Reader) RectOf(o Object) (Rect, bool) {
	a, ok := r.Resolve(o).(Array)
	if !ok || len(a) < 4 {
		return Rect{}, false
	}
	var v [4]float64
	for i := range v {
		f, ok := Num(r.Resolve(a[i]))
		if !ok || f != f {
			return Rect{}, false
		}
		v[i] = f
	}
	return Rect{min(v[0], v[2]), min(v[1], v[3]), max(v[0], v[2]), max(v[1], v[3])}, true
}

// Page is one page of a document. Its methods are safe for concurrent use
// when its Reader's are; its exported fields are read-only.
type Page struct {
	Dict      Dict // the page dictionary as stored, without inherited keys
	Ref       Ref  // the page object; zero when the page is a direct object
	Index     int  // position in the document, from 0
	Resources Dict // the page's resources, inherited from the page tree when absent
	MediaBox  Rect // defaults to US Letter when missing
	CropBox   Rect // the visible region: MediaBox when absent, clipped to it
	Rotate    int  // clockwise display rotation: 0, 90, 180 or 270
	UserUnit  float64

	r *Reader
}

// Reader returns the Reader the page belongs to.
func (p *Page) Reader() *Reader { return p.r }

// Size returns the displayed page size in points (1/72 inch), after
// CropBox, Rotate and UserUnit are applied.
func (p *Page) Size() (w, h float64) {
	w, h = p.CropBox.Dx()*p.UserUnit, p.CropBox.Dy()*p.UserUnit
	if p.Rotate == 90 || p.Rotate == 270 {
		w, h = h, w
	}
	return w, h
}

// Contents returns the page's content streams, decoded and joined.
//
// When a stream cannot be read, or the joined streams would pass a total
// of Options.MaxStreamSize, that stream (and, past the total, every later
// one) is left out and Contents returns the streams it did read together
// with a non-nil error. The error wraps the first failure, so
// errors.Is(err, ErrTooLarge) reports a page cut short by the limit. A
// non-nil error with non-empty content means the content is incomplete;
// callers that want best-effort output may use it, others should fail.
func (p *Page) Contents() ([]byte, error) {
	return p.contents(p.r.pagePass(p))
}

func (p *Page) contents(ps *pass) ([]byte, error) {
	r := p.r
	var out []byte
	var firstErr error
	full := false // the total reached MaxStreamSize: skip the rest
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	add := func(o Object) {
		o, err := r.ResolveErr(o)
		if err != nil {
			fail(err)
		}
		s, ok := o.(*Stream)
		if !ok {
			return
		}
		// A Contents array may name one stream many times: bound the
		// total as one stream is bounded.
		if full {
			return
		}
		b, err := r.readStream(s, ps)
		if err == nil && int64(len(out))+int64(len(b)) > r.opt.MaxStreamSize {
			err, full = ErrTooLarge, true
		}
		if err != nil {
			fail(err)
			return
		}
		out = append(out, b...)
		out = append(out, '\n')
	}
	c, err := r.ResolveErr(p.Dict["Contents"])
	if err != nil {
		fail(err)
	}
	switch c := c.(type) {
	case Array:
		for _, o := range c {
			add(o)
		}
	case *Stream:
		add(c)
	}
	if firstErr != nil {
		return out, &pageContentError{Index: p.Index, Err: firstErr}
	}
	return out, nil
}

// pageContentError reports a page whose content streams could not all be
// read. It unwraps to the first failure, so errors.Is(err, ErrTooLarge)
// works, and its message names the page once.
type pageContentError struct {
	Index int
	Err   error
}

func (e *pageContentError) Error() string {
	return fmt.Sprintf("pdf: page %d content incomplete: %s", e.Index, strings.TrimPrefix(e.Err.Error(), "pdf: "))
}

func (e *pageContentError) Unwrap() error { return e.Err }

// NumPages returns the number of pages. When Options.MaxDecodeTotal is
// spent while the page tree is read, pages that could not be loaded are
// left out; Page then reports an error wrapping [ErrDecodeBudget] for an
// index past the end, and Reader.Text returns it.
func (r *Reader) NumPages() int {
	r.loadPages()
	return len(r.pages)
}

// Page returns page i, counting from 0.
func (r *Reader) Page(i int) (*Page, error) {
	r.loadPages()
	if i < 0 || i >= len(r.pages) {
		if r.pagesErr != nil {
			return nil, r.pagesErr
		}
		return nil, fmt.Errorf("pdf: page %d out of range (%d pages)", i, len(r.pages))
	}
	return r.pages[i], nil
}

// Pages returns every page in order.
//
// The slice is the Reader's own: do not modify it. Like NumPages it
// leaves out pages that could not be loaded; Page reports why for an
// index past the end.
func (r *Reader) Pages() []*Page {
	r.loadPages()
	return r.pages
}

// PageIndex returns the index of the page object ref, or -1. Links and
// outline destinations name pages this way.
func (r *Reader) PageIndex(ref Ref) int {
	r.loadPages()
	for _, p := range r.pages {
		if p.Ref == ref {
			return p.Index
		}
	}
	return -1
}

const maxPages = 1 << 20

func (r *Reader) loadPages() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pagesDone {
		return
	}
	r.pagesDone = true
	refused := r.refused
	root, _ := r.resolve(r.trailer["Root"]).(Dict)
	type item struct {
		node   Object
		res    Dict
		media  Object
		crop   Object
		rotate Object
		depth  int
	}
	// A node is marked seen when it is pushed, not when it is popped, and
	// an indirect /Kids array is expanded once: otherwise nodes that share
	// one /Kids array each push all of it again, and the copies pile up on
	// the stack (256 x len(Kids) items, #386). Every push now comes from a
	// distinct object, so the stack is bounded by the file. /Kids is keyed
	// by the last reference of its chain, the object that holds the array,
	// so nodes naming distinct aliases of one array (N 0 obj 2 0 R) still
	// expand it once: each array is scanned once, and the walk's time is
	// linear in the file.
	seen := map[Ref]bool{}
	seenKids := map[Ref]bool{}
	stack := []item{{node: root["Pages"]}}
	if rf, ok := root["Pages"].(Ref); ok {
		seen[rf] = true
	}
	for len(stack) > 0 && len(r.pages) < maxPages {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ref, _ := it.node.(Ref)
		d, ok := r.resolve(it.node).(Dict)
		if !ok || it.depth > maxDepth {
			continue
		}
		if res, ok := r.resolve(d["Resources"]).(Dict); ok {
			it.res = res
		}
		for k, dst := range map[Name]*Object{"MediaBox": &it.media, "CropBox": &it.crop, "Rotate": &it.rotate} {
			if v := d[k]; v != nil {
				*dst = v
			}
		}
		kidsRef, kidsObj := r.resolveRef(d["Kids"])
		kids, isTree := kidsObj.(Array)
		if t := d.Type(); t == "Page" || (t != "Pages" && !isTree) {
			r.pages = append(r.pages, r.newPage(d, ref, it.res, it.media, it.crop, it.rotate))
			continue
		}
		if kidsRef != nil {
			if seenKids[*kidsRef] {
				continue
			}
			seenKids[*kidsRef] = true
		}
		// Keep the first occurrence of a repeated kid, in array order.
		var push []Object
		for _, k := range kids {
			if rf, ok := k.(Ref); ok {
				if seen[rf] {
					continue
				}
				seen[rf] = true
			}
			push = append(push, k)
		}
		for i := len(push) - 1; i >= 0; i-- {
			stack = append(stack, item{push[i], it.res, it.media, it.crop, it.rotate, it.depth + 1})
		}
	}
	if len(r.pages) == 0 {
		// A broken page tree: use every page object, in object order.
		var nums []uint32
		for n, e := range r.xref {
			if e.kind != 0 {
				nums = append(nums, n)
			}
		}
		sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
		for _, n := range nums {
			if d, ok := r.object(Ref{Num: n}).(Dict); ok && d.Type() == "Page" {
				res, _ := r.resolve(d["Resources"]).(Dict)
				r.pages = append(r.pages, r.newPage(d, Ref{Num: n}, res, d["MediaBox"], d["CropBox"], d["Rotate"]))
			}
		}
		if len(r.pages) == 0 {
			r.pagesErr = fmt.Errorf("%w: no pages", ErrMalformed)
		}
	}
	if r.refused != refused {
		// Pages, or what they inherit, may be missing.
		r.pagesErr = fmt.Errorf("%w: page tree incomplete", ErrDecodeBudget)
	}
	for i, p := range r.pages {
		p.Index = i
	}
}

func (r *Reader) rectLocked(o Object) (Rect, bool) {
	a, ok := r.resolve(o).(Array)
	if !ok || len(a) < 4 {
		return Rect{}, false
	}
	var v [4]float64
	for i := range v {
		f, ok := Num(r.resolve(a[i]))
		if !ok || f != f {
			return Rect{}, false
		}
		v[i] = f
	}
	return Rect{min(v[0], v[2]), min(v[1], v[3]), max(v[0], v[2]), max(v[1], v[3])}, true
}

func (r *Reader) newPage(d Dict, ref Ref, res Dict, media, crop, rotate Object) *Page {
	p := &Page{Dict: d, Ref: ref, Resources: res, UserUnit: 1, r: r}
	if res == nil {
		p.Resources = Dict{}
	}
	mb, ok := r.rectLocked(media)
	if !ok || mb.Dx() <= 0 || mb.Dy() <= 0 {
		mb = Rect{0, 0, 612, 792}
	}
	p.MediaBox = mb
	p.CropBox = mb
	if cb, ok := r.rectLocked(crop); ok {
		p.CropBox = cb.intersect(mb)
	}
	if rot, ok := Int(r.resolve(rotate)); ok {
		p.Rotate = int(((rot%360)+360)%360) / 90 * 90
	}
	if u, ok := Num(r.resolve(d["UserUnit"])); ok && u > 0 && u < 1000 {
		p.UserUnit = u
	}
	return p
}

// resolveRef is resolve that also returns the last reference followed, the
// one naming the object returned, or nil when o is not a reference. The
// chain is bounded as in resolve.
func (r *Reader) resolveRef(o Object) (*Ref, Object) {
	var last *Ref
	for i := 0; i < 32; i++ {
		ref, ok := o.(Ref)
		if !ok {
			return last, o
		}
		last = &ref
		o = r.object(ref)
	}
	return nil, nil
}
