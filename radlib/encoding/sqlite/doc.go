// Package sqlite reads SQLite database files without SQLite.
//
// It is a read-only walker over the file format described at
// https://sqlite.org/fileformat2.html: the database header, the B-trees of
// tables and indexes, records, overflow pages, the schema, text encodings
// (UTF-8, UTF-16LE, UTF-16BE) and write-ahead logs. It is not a SQL engine;
// there are no queries, only table and index scans and rowid lookups.
//
//	db, err := sqlite.OpenFile("app.db", nil)
//	if err != nil { ... }
//	defer db.Close()
//	t, err := db.Table("users")
//	for row, err := range t.Rows() {
//		if err != nil { ... }
//		fmt.Println(row.Rowid, row.Values) // int64, float64, string, []byte or nil
//	}
//
// Values are nil (NULL), int64, float64, string or []byte. Text is converted
// to UTF-8 when the database stores UTF-16; text holding invalid UTF-8 is
// returned as stored. A zero-length file opens as an empty database, as in
// SQLite.
//
// # What it does not do
//
//   - Generated columns declared VIRTUAL are not stored in the file and read
//     as nil; STORED ones are read.
//   - A column added with ALTER TABLE ... ADD COLUMN reads as its DEFAULT when
//     the row predates the column, for literal defaults (numbers, strings,
//     blobs, NULL, TRUE, FALSE, signed and parenthesised literals), converted
//     by the column's affinity as SQLite does; any other default expression
//     reads as nil.
//   - Get by rowid works on ordinary tables only. WITHOUT ROWID tables can be
//     scanned, but looking a key up would need SQLite's collation rules.
//   - Virtual tables have no B-tree of their own; their shadow tables (FTS
//     content, R-tree nodes and the like) are ordinary tables and can be read.
//   - Encrypted databases (SQLCipher, SEE) are not supported.
//
// # Hostile files
//
// A corrupt or malicious file produces an error, never a panic or an
// unbounded allocation: page numbers, cell offsets, payload sizes, record
// headers and overflow chains are all checked against the file, a B-tree or
// overflow page may be visited once per scan (cycles, shared subtrees and
// shared overflow chains are errors), the cells of a page may not overlap,
// and the tree depth is bounded.
//
// A DB is safe for concurrent use.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package sqlite
