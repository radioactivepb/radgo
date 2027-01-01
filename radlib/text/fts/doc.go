// Package fts is a full-text search index: add documents with named
// fields, search them with the query syntax people type into search boxes,
// get results ranked by relevance, and highlight what matched.
//
// It is built for application search, such as notes, mail, documents or
// settings: tens of thousands of documents searched in a few
// milliseconds, kept in memory and saved to a file between runs.
//
// # Indexing
//
//	ix := fts.New(nil)
//	ix.Add("notes/pie.md", fts.Field{Name: "title", Text: title}, fts.Field{Name: "body", Text: body})
//	ix.Remove("notes/old.md")
//
// Add replaces a document with the same ID, so re-adding a note after an
// edit keeps the index current. Text is split into words and normalized
// by a Tokenizer: DefaultTokenizer ignores case, accents and
// compatibility forms, and indexes Chinese, Japanese and Korean text one
// character at a time. Supply your own Tokenizer for stemming, stop words
// or source code.
//
// # Searching
//
// ParseQuery reads queries such as
//
//	apple pie            both words
//	"apple pie"          the phrase
//	apple OR pear -tart  either word, without "tart"
//	app*  aple~          a prefix, a typo
//	title:apple          a word in one field
//
// and never fails: every string is some query. For a search box that
// updates while the user types, Query.PrefixLast makes the word being
// typed match as a prefix. Index.Search returns hits ranked by BM25,
// with exactly the scores of SQLite FTS5's bm25() for the same
// tokenization, and SearchOptions.Weights can make title matches count
// more than body matches. To put a document whose whole name was typed
// first, as a search over an API wants, see the example of Index.Search.
//
// # Showing results
//
// The index does not store document text. Pass the text to
// Index.Highlight to get the byte ranges a query matched, and to Snippet
// to cut a short excerpt around them for a result list.
//
// # Saving
//
// Index.WriteTo and Index.ReadFrom save and load the index, with a
// checksum; a corrupt or foreign file gives ErrFormat. Load with the same
// Tokenizer that built the index.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package fts
