// Package buffer is a text buffer for editors: fast edits anywhere in large
// files, unlimited undo and redo, line and column lookups, marks that
// follow edits, and cheap snapshots for background work such as syntax
// highlighting, search or saving.
//
// The text is a piece table kept in a balanced tree. Inserted text goes
// into an append-only area and the tree records which runs of the
// original and inserted text make up the document, so an edit costs
// O(log n) whatever the file size, and loading a file copies nothing.
// The tree is persistent: an edit builds a few new nodes and shares the
// rest, so the old version stays intact. That makes Buffer.Snapshot O(1)
// and lets every undo step keep a whole earlier version for almost no
// memory. Text is held only while some version uses it: once SetText
// replaced it and the undo steps that held it are gone (ClearHistory,
// UndoLimit), its memory is freed.
//
// # Edits and undo
//
// Every call to Insert, Delete, Replace or SetText is one undo step.
// BeginGroup and EndGroup (or Group) join several edits into one step,
// and Apply makes a list of non-overlapping edits, such as one per
// cursor, as one step. With MergeTyping set, runs of typing or Backspace
// fold into one step until Seal is called. Undo and Redo return the
// changes they made, so an editor can put the cursor at the last one.
// SetClean marks the text as saved, and IsClean tells whether it is as it
// was then, also after undoing back to it.
//
// # Positions
//
// Offsets are byte offsets into UTF-8 text. Lines are separated by '\n';
// LineEnd stops before "\r\n" as well, so Windows line endings need no
// special care. Pos gives a line and byte column, and PosUnits and
// OffsetUnits convert columns counted in runes, in UTF-16 code units, as
// the Language Server Protocol uses, or in grapheme clusters, the
// characters a reader sees. Column and OffsetAtColumn map to display cells
// for monospace layout, with tabs and wide characters.
//
// NextGrapheme, PrevGrapheme, NextWord, PrevWord and WordAt implement
// cursor movement and double-click selection by UAX #29 boundaries.
//
// # Marks and watchers
//
// A Mark is an offset that moves with edits; use one for each cursor,
// selection end or bookmark. Watch reports every Change with its line
// numbers, so line-based caches can shift and repaint only what changed.
//
// # Concurrency
//
// A Buffer is for one goroutine. A Snapshot is immutable and can be read
// from any goroutine while the buffer keeps changing; Snapshot.NewReader
// gives an io.RuneReader for regexp.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package buffer
