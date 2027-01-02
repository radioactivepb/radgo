package widget

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// TableOf is a Table whose rows are items of type T, which it sorts and
// filters: a click on a header sorts the items by that column, Filter
// leaves items out, and the selection, the keyboard cursor and an open
// cell editor stay on their items. The view stays where it is; call
// List().ScrollToRow to go along with an item. It is a Table in every
// other way: put it in the layout, and use its List for the selection and
// OnActivate. Both count rows as they are shown; Item tells which item a
// row shows.
//
//	files := widget.NewTableOf(cols, func(f File) string { return f.Path }, cell)
//	files.Compare = func(col int, a, b File) int {
//		switch col {
//		case 0:
//			return strings.Compare(a.Name, b.Name)
//		default:
//			return cmp.Compare(a.Size, b.Size)
//		}
//	}
//	files.SetItems(all)
//
// K is the type of the items' keys. A key says which item is which when
// SetItems brings new ones, so an item reloaded with other values keeps
// its selection. Give every item its own (a path, an ID, a row number of
// the file). Items that share a key are told apart by their order.
//
// Change the rows with SetItems, or with Refresh after changing items in
// place. SetCount, Cell, OnSort and the List's InsertRows and RemoveRows
// belong to TableOf. With the List's Reorderable set, OnMove gets rows as
// they are shown: where the user sorts or filters, find the items with Item.
// An app that must hear of a click on a header can
// set OnSort if it then calls Refresh.
//
// The items are kept in memory and sorted on the UI goroutine: sort and
// filter millions of them, or those of a database, where they are, with
// Table and OnSort. Make one with NewTableOf.
//
// Experimental: new in 1.4.
type TableOf[T any, K comparable] struct {
	*Table
	// Compare orders two items by a column: negative if a comes first,
	// positive if b does, 0 if neither, as cmp.Compare does. It is not
	// called for the other direction; TableOf turns it round. Items that
	// compare equal keep the order SetItems gave them, in both directions.
	//
	// Nil compares the texts of the cells: numbers ("-3", "2.5", "1e6")
	// by value and before other text, which goes by its letters, upper and
	// lower case alike, and empty cells last in both directions. Set
	// Compare where a cell shows a value in another form, such as "3 KB",
	// "1,200" or a date, or to sort text by the rules of a language
	// (radlib's intl/collate).
	Compare func(col int, a, b T) int
	// Filter reports whether an item is shown; nil shows all of them. Call
	// Refresh after setting it, or when its answers change. An item it
	// leaves out is no longer selected, so that a command for the
	// selection never acts on rows the user does not see. See TextFilter.
	Filter func(item T) bool

	key   func(T) K
	cell  func(T, int) string
	items []T   // in the order of SetItems
	rows  []int // the index in items of each row shown
}

// NewTableOf returns an empty table of items; SetItems fills it. key
// returns an item's key (see TableOf) and cell the text of its cell in
// column col; both must be set.
//
// Experimental: new in 1.4.
func NewTableOf[T any, K comparable](cols []TableColumn, key func(item T) K, cell func(item T, col int) string) *TableOf[T, K] {
	t := &TableOf[T, K]{key: key, cell: cell}
	t.Table = NewTable(cols, 0, func(row, col int) string {
		if row < 0 || row >= len(t.rows) {
			return ""
		}
		return t.cell(t.items[t.rows[row]], col)
	})
	t.Table.keepsRows = true
	t.Table.OnSort = func(int, bool) { t.Refresh() }
	t.list.byNode = true
	t.list.followHook = t.followMove
	return t
}

// SetItems replaces the items (items is copied), in the order they have
// when no column sorts them, and sorts and filters them. What is selected
// stays selected by its key, without calling OnSelect, and the view stays
// where it is. An open cell editor goes with its item, and closes without
// OnEdit if that is gone.
func (t *TableOf[T, K]) SetItems(items []T) {
	now := rowsNow(t.keys(t.items), t.keys(items))
	t.items = slices.Clone(items)
	t.show(now)
}

// followMove is the list's followHook: the rows that the user moves are
// selected before OnMove, so that they stay selected wherever SetItems then
// puts them, which a sorted table does not do at the gap they were dropped
// in.
func (t *TableOf[T, K]) followMove(rows []int, _, _ int) func() (show int, done bool) {
	l := t.list
	clear(l.selected)
	for _, i := range rows {
		l.selected[i] = true
	}
	l.cursor, l.anchor = rows[0], rows[0]
	return func() (int, bool) {
		if !l.selected[l.cursor] {
			return -1, true // OnMove removed it
		}
		return l.cursor, true
	}
}

func (t *TableOf[T, K]) keys(items []T) []K {
	out := make([]K, len(items))
	for i, v := range items {
		out[i] = t.key(v)
	}
	return out
}

// Refresh filters and sorts the items again, and redraws the cells: call
// it after changing Filter, Compare or, if T is a pointer, items in place.
func (t *TableOf[T, K]) Refresh() { t.show(nil) }

// Items returns a copy of the items shown, in the order of the rows.
func (t *TableOf[T, K]) Items() []T { return t.itemsAt(t.rows) }

func (t *TableOf[T, K]) itemsAt(at []int) []T {
	out := make([]T, len(at))
	for i, k := range at {
		out[i] = t.items[k]
	}
	return out
}

// Item returns the item on row, or the zero T for a row out of range.
func (t *TableOf[T, K]) Item(row int) T {
	if row < 0 || row >= len(t.rows) {
		var zero T
		return zero
	}
	return t.items[t.rows[row]]
}

// RowOf returns the row that shows the item with the key, or -1 if there
// is none or Filter leaves it out. List().Select(RowOf(key)) selects it.
func (t *TableOf[T, K]) RowOf(key K) int {
	for row, k := range t.rows {
		if t.key(t.items[k]) == key {
			return row
		}
	}
	return -1
}

// SelectedItem returns the first selected item and true, or the zero T and
// false when no row is selected.
func (t *TableOf[T, K]) SelectedItem() (T, bool) {
	row := t.List().SelectedIndex()
	return t.Item(row), row >= 0 && row < len(t.rows)
}

// SelectedItems returns the selected items in the order of the rows.
func (t *TableOf[T, K]) SelectedItems() []T {
	var at []int
	for _, row := range t.List().Selected() {
		if row < len(t.rows) {
			at = append(at, t.rows[row])
		}
	}
	return t.itemsAt(at)
}

// SetSortColumn sorts the items by a column and shows its arrow, as a
// click on its header does; col -1 puts them back in the order of
// SetItems. Unlike Table.SetSortColumn it does sort.
func (t *TableOf[T, K]) SetSortColumn(col int, ascending bool) {
	t.Table.SetSortColumn(col, ascending)
	t.Refresh()
}

// TextFilter returns a Filter for a search field: it keeps the items whose
// cells in the shown columns hold every word of query, in any order and
// column, upper and lower case alike. An empty query keeps all of them.
//
//	search.OnChange = func(q string) { files.Filter = files.TextFilter(q); files.Refresh() }
func (t *TableOf[T, K]) TextFilter(query string) func(item T) bool {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	return func(item T) bool {
		var cells []string
		for i, c := range t.Columns {
			if !c.Hidden {
				cells = append(cells, strings.ToLower(t.cell(item, i)))
			}
		}
		for _, w := range words {
			if !slices.ContainsFunc(cells, func(s string) bool { return strings.Contains(s, w) }) {
				return false
			}
		}
		return true
	}
}

// show makes the rows from the items anew. moved tells where in items an
// item went that the rows still name by its old index, -1 if it is gone;
// nil if none moved.
func (t *TableOf[T, K]) show(moved func(int) int) {
	was := t.rows
	rows := make([]int, 0, len(t.items))
	for i, v := range t.items {
		if t.Filter == nil || t.Filter(v) {
			rows = append(rows, i)
		}
	}
	if col, asc := t.SortColumn(); col >= 0 && col < len(t.Columns) {
		t.sort(rows, col, asc)
	}
	t.rows = rows
	at := make([]int, len(t.items)) // 1 + the row of each item, 0 for none
	for row, i := range rows {
		at[i] = row + 1
	}
	t.List().followItems(len(rows), func(row int) int {
		if row < 0 || row >= len(was) {
			return -1
		}
		i := was[row]
		if moved != nil {
			if i = moved(i); i < 0 {
				return -1
			}
		}
		return at[i] - 1
	})
	t.Invalidate()
}

// sort sorts rows, indexes of items in their own order, by column col.
func (t *TableOf[T, K]) sort(rows []int, col int, asc bool) {
	order := func(a, b int) int { return t.Compare(col, t.items[a], t.items[b]) }
	if t.Compare == nil {
		cells := make([]cellOrder, len(t.items))
		for _, i := range rows {
			cells[i] = cellOrderOf(t.cell(t.items[i], col))
		}
		// Empty cells go last whichever way the others are sorted.
		full := slices.Clone(rows)
		full = slices.DeleteFunc(full, func(i int) bool { return cells[i].kind == cellEmpty })
		empty := slices.DeleteFunc(slices.Clone(rows), func(i int) bool { return cells[i].kind != cellEmpty })
		copy(rows[copy(rows, full):], empty)
		rows = rows[:len(full)]
		order = func(a, b int) int { return cells[a].compare(cells[b]) }
	}
	slices.SortFunc(rows, func(a, b int) int {
		x, y := a, b
		if !asc {
			x, y = b, a
		}
		// Ties by index: the sort is stable, and the same every time.
		return cmp.Or(order(x, y), a-b)
	})
}

// cellOrder is a cell's text made ready for sorting.
type cellOrder struct {
	kind  int
	n     float64
	lower string
	text  string
}

const (
	cellNumber = iota
	cellText
	cellEmpty
)

func cellOrderOf(s string) cellOrder {
	s = strings.TrimSpace(s)
	if s == "" {
		return cellOrder{kind: cellEmpty}
	}
	// ParseFloat also takes "inf" and "nan", which may be names.
	if !strings.ContainsAny(s, "nN") {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return cellOrder{kind: cellNumber, n: n}
		}
	}
	return cellOrder{kind: cellText, lower: strings.ToLower(s), text: s}
}

func (a cellOrder) compare(b cellOrder) int {
	return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.n, b.n),
		cmp.Compare(a.lower, b.lower), cmp.Compare(a.text, b.text))
}
