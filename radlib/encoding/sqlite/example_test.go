package sqlite_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/encoding/sqlite"
)

// testdata/example.db was made by Python's sqlite3 module:
//
//	CREATE TABLE notes(id INTEGER PRIMARY KEY, title TEXT, stars REAL)
func Example() {
	db, err := sqlite.OpenFile("testdata/example.db", nil)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	fmt.Println(db.Tables())

	t, err := db.Table("notes")
	if err != nil {
		panic(err)
	}
	title := t.Column("title")
	for row, err := range t.Rows() {
		if err != nil {
			panic(err)
		}
		// An INTEGER PRIMARY KEY column reads as the rowid.
		fmt.Println(row.Rowid, row.Values[title], row.Values)
	}
	row, ok, _ := t.Get(2)
	fmt.Println(ok, row.Values[title])
	// Output:
	// [notes]
	// 1 Groceries [1 Groceries 1.5]
	// 2 Ideas [2 Ideas 4]
	// 3 Reading list [3 Reading list 3]
	// true Ideas
}
