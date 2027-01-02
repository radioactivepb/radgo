// Package packing is the model of the packing list app that the RadUI tour
// (docs/tour in radgo) builds. It does not import radui, so it is tested
// without a window.
package packing

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// Item is one thing to take.
type Item struct {
	Name   string
	Packed bool
}

// List is a packing list, in the order the items were added.
type List struct {
	Items []Item
}

// Add puts a new item at the end, and reports false when name is blank.
func (l *List) Add(name string) bool {
	name = clean(name)
	if name == "" {
		return false
	}
	l.Items = append(l.Items, Item{Name: name})
	return true
}

// Rename gives item i a new name, and reports false when i is out of range
// or name is blank.
func (l *List) Rename(i int, name string) bool {
	name = clean(name)
	if i < 0 || i >= len(l.Items) || name == "" {
		return false
	}
	l.Items[i].Name = name
	return true
}

// Remove takes out the item at i; an i out of range changes nothing.
func (l *List) Remove(i int) {
	if i >= 0 && i < len(l.Items) {
		l.Items = slices.Delete(l.Items, i, i+1)
	}
}

// RemovePacked takes out every packed item.
func (l *List) RemovePacked() {
	l.Items = slices.DeleteFunc(l.Items, func(it Item) bool { return it.Packed })
}

// Packed counts the items that are packed.
func (l *List) Packed() int {
	n := 0
	for _, it := range l.Items {
		if it.Packed {
			n++
		}
	}
	return n
}

// Summary says how far the packing is.
func (l *List) Summary() string {
	if len(l.Items) == 0 {
		return "Nothing to pack yet"
	}
	return fmt.Sprintf("%d of %d packed", l.Packed(), len(l.Items))
}

// clean makes a name one line with single spaces.
func clean(name string) string { return strings.Join(strings.Fields(name), " ") }

// The file format is one item on a line, "[ ] Socks" or "[x] Passport".

// Write writes the list in the file format.
func (l *List) Write(w io.Writer) error {
	var b bytes.Buffer
	for _, it := range l.Items {
		mark := " "
		if it.Packed {
			mark = "x"
		}
		fmt.Fprintf(&b, "[%s] %s\n", mark, it.Name)
	}
	_, err := w.Write(b.Bytes())
	return err
}

// Read reads a file that Write wrote, or one typed by hand. Blank lines are
// skipped.
func Read(r io.Reader) (List, error) {
	var l List
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		var packed bool
		name, ok := strings.CutPrefix(line, "[ ] ")
		if !ok {
			name, packed = strings.CutPrefix(line, "[x] ")
			ok = packed
		}
		if !ok || !utf8.ValidString(name) || !l.Add(name) {
			return List{}, fmt.Errorf("line %d: not a packing list", n)
		}
		l.Items[len(l.Items)-1].Packed = packed
	}
	if errors.Is(s.Err(), bufio.ErrTooLong) {
		return List{}, errors.New("not a packing list: a line is too long")
	}
	return l, s.Err()
}
