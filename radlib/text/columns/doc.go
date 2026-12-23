// Package columns lines up tab-separated cells into columns by display
// width, for the output of command-line programs. It does the job of
// text/tabwriter for text that holds colour codes and wide characters:
// escape sequences take no cells, and a CJK character or an emoji takes
// two.
//
// # Quick start
//
// Write rows with a tab between two cells, then call Flush:
//
//	w := columns.NewWriter(os.Stdout, nil)
//	fmt.Fprintln(w, "NAME\tSIZE\tNOTE")
//	fmt.Fprintf(w, "%s\t%d\t%s\n", name, size, note)
//	if err := w.Flush(); err != nil { ... }
//
// To fit a terminal, set Options.MaxWidth to its width (sys/term
// Size): long text in the last cell of a row is then wrapped below
// itself, or cut with Options.Truncate. Set Options.Plain when the
// output is not a terminal, to leave out the colours.
//
// # Layout
//
// All rows between two calls of Flush form one table, blank rows
// included (text/tabwriter starts a new table at each row that lacks a
// column). A column is as wide as its widest cell, and Options.Padding
// spaces separate two columns.
//
// The last cell of a row is not padded and does not widen its column, so
// a heading without tabs does not move the columns below it. End it with
// a tab to make it count. In a right-aligned column (Options.AlignRight)
// it always counts. No line ends with padding.
//
// # Colours
//
// Cells may hold SGR colours and OSC 8 links. Styling that is open at the
// end of a cell is closed there and opened again in the next cell, so a
// whole row can be coloured at once, the padding is never coloured or
// underlined, and a cell that is cut or wrapped does not colour what
// follows. Flush leaves no styling on.
//
// The package does not clean text. Other escape sequences and controls
// are written as they are and count 0 cells, but some of them move the
// cursor or do worse: remove them from text that comes from outside the
// program, along with its tabs and line breaks, before writing it here.
//
// # Limits and concurrency
//
// Rows are held in memory until Flush, at most [DefaultMaxRows] rows and
// [DefaultMaxSize] bytes unless [Options] says otherwise, with at most
// [MaxColumns] cells in a row. Past a limit, Write and Flush return
// [ErrTooLarge]. Input is UTF-8. A Writer is for one goroutine at a time.
//
// # Status
//
// Experimental: new in 0.4 (radgo #62). Checked by unit and fuzz tests,
// and against text/tabwriter on plain ASCII tables; not yet run on real
// terminals.
package columns
