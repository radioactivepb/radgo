// Package diff finds the differences between two versions of a text or of
// any sequence, writes them as a unified diff (the patch format of diff -u
// and git diff), reads such patches back, and applies them to a text, the
// way the patch tool does, even when the text has changed a little since
// the patch was made.
//
// # When to use it
//
// Use it to show what changed between two versions (a review view, test
// output, an editor's "compare with saved"), to produce a patch file
// someone else applies with patch or git apply, to read a patch file and
// see which files and lines it touches, or to apply a patch to text you
// hold in memory and learn which parts did not fit.
//
// # When not to use it
//
//   - Binary files: it compares and patches text by lines. For compact
//     binary patches use compress/bsdiff in this repository.
//   - Whole directory trees: it works on one file at a time. Walk the
//     tree yourself, call Unified per file, and apply each FilePatch of a
//     Patch to the file named by FilePatch.Path.
//   - Git repository work (commits, branches, rename detection, applying
//     a patch to a working tree with its modes and renames): run git, or
//     use a git library. This package reads and writes git's patch format
//     but knows nothing of repositories.
//   - Patching by characters with loose matching, as Google's
//     diff-match-patch does: patches here are line-based and follow
//     patch's rules.
//
// # Quick start
//
//	before := []byte("apple\nbanana\ncherry\n")
//	after := []byte("apple\nblueberry\ncherry\n")
//
//	// Make a patch.
//	fp, err := diff.Unified("a/fruit.txt", "b/fruit.txt", before, after, nil)
//	if err != nil {
//		return err
//	}
//	fmt.Print(fp)
//	// --- a/fruit.txt
//	// +++ b/fruit.txt
//	// @@ -1,3 +1,3 @@
//	//  apple
//	// -banana
//	// +blueberry
//	//  cherry
//
//	// Read a patch and apply it.
//	p, err := diff.Parse([]byte(fp.String()), nil)
//	if err != nil {
//		return err
//	}
//	res, err := diff.Apply(before, p.Files[0], nil)
//	if err != nil {
//		return err // a *diff.RejectError if some hunks did not fit
//	}
//	// res.Text equals after.
//
//	// Compare any slices: 2 is deleted, 4 is inserted.
//	s, _ := diff.Slices([]int{1, 2, 3}, []int{1, 3, 4}, nil)
//	for _, e := range s.Edits {
//		fmt.Println(e.Op, e.AStart, e.AEnd, e.BStart, e.BEnd)
//	}
//	// equal 0 1 0 1
//	// delete 1 2 1 1
//	// equal 2 3 1 2
//	// insert 3 3 2 3
//
// # Showing a diff
//
// A viewer (a review pane, an editor's compare view) calls Unified and
// walks the FilePatch's hunks: Hunk.Numbered gives each line with its old
// and new line numbers for a unified view, and Hunk.SideBySide pairs
// deleted lines with the lines that replaced them for a two-column view.
// A very large UnifiedOptions.Context gives one hunk covering the whole
// file. To highlight the words that changed inside a replaced line, pass
// the two sides of a Row to Text with Words.
//
// # Words used in this package
//
//   - Edit script: the list of steps (keep, delete, insert) that turns
//     the old version into the new one; a Script. The shortest such list
//     is called minimal.
//   - Hunk: one block of a unified diff: a run of changed lines with some
//     unchanged lines around them, introduced by a line such as
//     "@@ -12,7 +12,8 @@" that gives the block's first line and length in
//     the old and the new version.
//   - Context: the unchanged lines around a change in a hunk, shown with a
//     leading space. They let Apply check that it is changing the right
//     place.
//   - Offset: how many lines away from the line its header names a hunk
//     was applied, because lines were added or removed above it since the
//     patch was made.
//   - Fuzz: how many context lines at each end of a hunk Apply ignored to
//     make it fit, because they too had changed. More fuzz means more risk
//     of applying in the wrong place.
//   - Reject: a hunk Apply could not place. Rejected hunks are reported,
//     and can be written to a ".rej" file for a person to apply by hand.
//   - Unit, token: what a comparison treats as one element: a line, word,
//     character, code point or byte (see Unit).
//   - Myers: the standard algorithm for minimal edit scripts, used by diff
//     and git. It narrows the problem by finding a "middle snake", a run of
//     equal elements that some shortest script passes through, and solves
//     the two halves; Options.MaxCost and Options.MaxWork bound that
//     search.
//
// # Limits
//
// Everything that can take input from strangers is bounded by default, so
// a hostile input cannot use unbounded memory or time. Inputs may have at
// most DefaultMaxElements lines or tokens (Options.MaxElements); more is an
// error matching ErrTooLarge. A diff that would take too long
// (Options.MaxCost, Options.MaxWork) does not fail: it finishes quickly
// with a correct but longer-than-necessary script, and Script.Minimal is
// false; the result depends only on the inputs and options, never on the
// clock. Parse reads at most DefaultMaxPatchSize bytes, and Apply spends
// at most DefaultMaxApplyWork comparisons placing hunks.
//
// # Errors
//
// Errors match the sentinels ErrTooLarge, ErrUnsupported, ErrInvalid and
// ErrRejected with errors.Is, and carry details in *LimitError,
// *SyntaxError and *RejectError for errors.As. Bad input never panics;
// the few programmer errors that do are named in each function's doc.
//
// # Concurrency and memory
//
// Every function is safe to call from several goroutines at once and
// keeps no state between calls. Results are new values owned by the
// caller: they never share memory with the arguments, except that
// SplitLines, SplitWords and SplitGraphemes return substrings of their
// argument. Patch, FilePatch, Hunk and the result types are plain data:
// reading them from several goroutines is safe while nobody changes them.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Pure Go; it does no I/O, so it behaves the
// same on every platform.
//
// Conformance, checked with the tools as black boxes (their source was
// not read): Myers scripts are minimal (the same edit distance as
// diff --minimal, and against an O(N*M) table in the tests), and Unified
// output is byte-identical to diff -u --minimal (GNU diffutils 3.10) and
// git diff --no-index --minimal --no-indent-heuristic (git 2.43) in about
// 97% of random small-alphabet cases; the rest pick a different one of
// several shortest scripts. Apply agrees with GNU patch 2.7.6 (patched
// text, applied and rejected hunks, the printed line, offset and fuzz,
// .rej contents, -R and -N) on 20,000 random cases. A golden set of these
// answers in testdata runs with the default tests.
//
// Not supported: the Patience and Histogram algorithms, three-way merge,
// context, normal and ed diff formats (Parse returns ErrUnsupported),
// applying git binary patches, ignoring blank-line-only changes (diff -B),
// and patching directory trees.
package diff
