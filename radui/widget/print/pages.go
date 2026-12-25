package print

// Choosing pages for the portal path: neither KDE's nor GTK's print
// backend hands the dialog's page ranges to CUPS, so the application
// prints only those pages, as GTK's and Qt's own applications do. It
// builds everywhere so it can be tested on any system.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
)

// pagesFile is what selectPages needs of a file.
type pagesFile interface {
	io.ReaderAt
	io.WriterAt
}

// inherited are the page attributes a page may leave to its parents in
// the page tree (PDF 32000-1, 7.7.3.4).
var inherited = []pdf.Name{"Resources", "MediaBox", "CropBox", "Rotate"}

// selectPages leaves only the pages in ranges, in the document's order,
// in the PDF of size bytes that f holds. It appends an incremental
// update with a new page tree, so the rest of the document stays as it
// is, and writes nothing when ranges take every page or none. It
// returns how many pages ranges take.
func selectPages(f pagesFile, size int64, ranges []PageRange) (int, error) {
	r, err := pdf.Open(f, size, nil)
	if err != nil {
		return 0, err
	}
	defer r.Close()

	var chosen []*pdf.Page
	seen := map[pdf.Ref]bool{}
	all := true
	for i := range r.NumPages() {
		in := slices.ContainsFunc(ranges, func(p PageRange) bool { return i+1 >= p.From && i+1 <= p.To })
		if !in {
			all = false
			continue
		}
		p, err := r.Page(i)
		if err != nil {
			return 0, err
		}
		if !seen[p.Ref] {
			seen[p.Ref] = true
			chosen = append(chosen, p)
		}
	}
	if all || len(chosen) == 0 {
		return len(chosen), nil
	}

	// The update's cross-references are counted from the same place as
	// the file's own, which only a sound file tells.
	head := make([]byte, 5)
	if _, err := f.ReadAt(head, 0); err != nil || string(head) != "%PDF-" || r.Repaired() {
		return 0, errors.New("the PDF is damaged")
	}
	prev, err := startXref(f, size)
	if err != nil {
		return 0, err
	}
	trailer := r.Trailer()
	root, rootOK := trailer["Root"].(pdf.Ref)
	tree, treeOK := r.Catalog()["Pages"].(pdf.Ref)
	if !rootOK || !treeOK || seen[pdf.Ref{}] {
		return 0, errors.New("the PDF's page tree cannot be rewritten")
	}

	objects := map[pdf.Ref]pdf.Dict{}
	kids := make(pdf.Array, 0, len(chosen))
	for _, p := range chosen {
		page := maps.Clone(p.Dict)
		parent := page["Parent"]
		// The depth bound ends a tree whose parents form a loop.
		for range 1000 {
			node, ok := r.Resolve(parent).(pdf.Dict)
			if !ok {
				break
			}
			for _, key := range inherited {
				if v, ok := node[key]; ok && page[key] == nil {
					page[key] = v
				}
			}
			parent = node["Parent"]
		}
		page["Parent"] = tree
		objects[p.Ref] = page
		kids = append(kids, p.Ref)
	}
	objects[tree] = pdf.Dict{"Type": pdf.Name("Pages"), "Kids": kids, "Count": int64(len(kids))}

	refs := slices.SortedFunc(maps.Keys(objects), func(a, b pdf.Ref) int { return int(a.Num) - int(b.Num) })
	var body, xref bytes.Buffer
	body.WriteByte('\n')
	highest := int64(0)
	for _, ref := range refs {
		// The update is not encrypted, so it may hold no strings, which
		// an encrypted file's reader would try to decrypt.
		if r.Encrypted() && holdsString(objects[ref]) {
			return 0, errors.New("the PDF is encrypted")
		}
		fmt.Fprintf(&xref, "%d 1\n%010d %05d n \n", ref.Num, size+int64(body.Len()), ref.Gen)
		fmt.Fprintf(&body, "%d %d obj\n%s\nendobj\n", ref.Num, ref.Gen, pdf.Format(objects[ref]))
		highest = max(highest, int64(ref.Num))
	}
	n, _ := pdf.Int(trailer["Size"])
	next := pdf.Dict{"Size": max(n, highest+1), "Root": root, "Prev": prev}
	for _, key := range []pdf.Name{"Info", "ID", "Encrypt"} {
		if v, ok := trailer[key]; ok {
			next[key] = v
		}
	}
	at := size + int64(body.Len())
	body.WriteString("xref\n")
	body.Write(xref.Bytes())
	body.WriteString("trailer\n" + pdf.Format(next) + "\nstartxref\n" + strconv.FormatInt(at, 10) + "\n%%EOF\n")
	if _, err := f.WriteAt(body.Bytes(), size); err != nil {
		return 0, err
	}
	return len(kids), nil
}

// startXref is the offset after the file's last "startxref".
func startXref(f io.ReaderAt, size int64) (int64, error) {
	tail := make([]byte, min(size, 256<<10))
	if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil && err != io.EOF {
		return 0, err
	}
	if i := bytes.LastIndex(tail, []byte("startxref")); i >= 0 {
		if fields := bytes.Fields(tail[i+len("startxref"):]); len(fields) > 0 {
			if off, err := strconv.ParseInt(string(fields[0]), 10, 64); err == nil && off >= 0 && off < size {
				return off, nil
			}
		}
	}
	return 0, errors.New("the PDF is damaged")
}

// holdsString reports a string anywhere in o itself.
func holdsString(o pdf.Object) bool {
	switch v := o.(type) {
	case pdf.String:
		return true
	case pdf.Array:
		return slices.ContainsFunc(v, holdsString)
	case pdf.Dict:
		for _, e := range v {
			if holdsString(e) {
				return true
			}
		}
	}
	return false
}
