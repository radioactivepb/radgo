// Command tables shows a table that is wider than its window: it scrolls
// sideways with its header (Table.ScrollSideways), a click on a header
// sorts it, and the search field filters it (TableOf). The selection stays
// on its records all the while.
package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	n := flag.Int("rows", 5000, "rows in the table")
	flag.Parse()
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Tables", Width: 720, Height: 480},
	}, func(*widget.Root) widget.Widget { return newView(orders(*n)) })
	if err != nil {
		log.Fatal(err)
	}
}

// order is a record of the table.
type order struct {
	id       int
	customer string
	city     string
	item     string
	count    int
	price    float64
	date     time.Time
	shipped  bool
}

func (o order) total() float64 { return float64(o.count) * o.price }

// orders makes n records, the same ones each time.
func orders(n int) []order {
	customers := []string{"Ashdown & Co", "Birch Ltd", "Castell", "Dunmore Mills", "Evergreen", "Fairway", "Granite Works"}
	cities := []string{"Aarhus", "Bergen", "Cork", "Delft", "Essen", "Faro", "Ghent", "Hull", "Izmir"}
	items := []string{"Hinge, brass", "Bolt M8", "Bracket", "Spring", "Washer", "Handle, oak", "Lock", "Castor", "Rail 2 m", "Clip", "Foot, rubber"}
	prices := []float64{4.5, 0.12, 2.25, 0.8, 0.05, 11, 24.9, 3.4, 17.5, 0.3, 0.95}
	out := make([]order, n)
	for i := range out {
		k := i * 7919 % 10007
		it := k % len(items)
		out[i] = order{
			id: 1001 + i, customer: customers[k%len(customers)], city: cities[k%len(cities)],
			item: items[it], count: 1 + k%240, price: prices[it],
			date:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, k%360),
			shipped: k%3 != 0,
		}
	}
	return out
}

const (
	colID = iota
	colCustomer
	colCity
	colItem
	colCount
	colPrice
	colTotal
	colDate
	colShipped
)

func columns() []widget.TableColumn {
	return []widget.TableColumn{
		colID:       {Title: "Order", Width: 80, Align: text.AlignEnd, NoHide: true},
		colCustomer: {Title: "Customer", Width: 150},
		colCity:     {Title: "City", Width: 110},
		colItem:     {Title: "Item", Width: 140},
		colCount:    {Title: "Count", Width: 90, Align: text.AlignEnd},
		colPrice:    {Title: "Price", Width: 90, Align: text.AlignEnd},
		colTotal:    {Title: "Total", Width: 110, Align: text.AlignEnd},
		colDate:     {Title: "Ordered", Width: 120},
		colShipped:  {Title: "State", Width: 110},
	}
}

func cell(o order, col int) string {
	switch col {
	case colID:
		return fmt.Sprint(o.id)
	case colCustomer:
		return o.customer
	case colCity:
		return o.city
	case colItem:
		return o.item
	case colCount:
		return fmt.Sprint(o.count)
	case colPrice:
		return fmt.Sprintf("€ %.2f", o.price)
	case colTotal:
		return fmt.Sprintf("€ %.2f", o.total())
	case colDate:
		return o.date.Format("2 Jan 2006")
	}
	if o.shipped {
		return "Shipped"
	}
	return "Open"
}

// compare sorts amounts and dates by what they are, not by their text.
func compare(col int, a, b order) int {
	switch col {
	case colID:
		return cmp.Compare(a.id, b.id)
	case colCount:
		return cmp.Compare(a.count, b.count)
	case colPrice:
		return cmp.Compare(a.price, b.price)
	case colTotal:
		return cmp.Compare(a.total(), b.total())
	case colDate:
		return a.date.Compare(b.date)
	}
	return strings.Compare(cell(a, col), cell(b, col))
}

func newView(data []order) widget.Widget {
	table := widget.NewTableOf(columns(), func(o order) int { return o.id }, cell)
	table.Compare = compare
	table.ScrollSideways = true
	table.ReorderColumns = true
	table.ColumnMenu = true
	table.List().Multi = true
	table.List().Label = "Orders"

	status := widget.NewLabel("")
	show := func() {
		total := 0.0
		picked := table.SelectedItems()
		for _, o := range picked {
			total += o.total()
		}
		status.SetText(fmt.Sprintf("%d of %d orders, %d selected, € %.2f", table.List().Count(), len(data), len(picked), total))
	}
	table.List().OnSelect = show

	search := widget.NewSearchField("Search", func(query string) {
		table.Filter = table.TextFilter(query)
		table.Refresh()
		show()
	})
	table.SetItems(data)
	show()
	return widget.Column(search, widget.Grow(table, 1), status).WithPadding(widget.Pad(16))
}
