// Package diff compares sequences and texts, writes and reads unified
// diffs, applies patches the way GNU patch does, and merges three
// versions of a text with conflict markers.
//
// # Comparing
//
// Slices compares any two slices of a comparable type and returns a
// Script: runs of Equal, Delete and Insert edits with indices into both
// slices. Text compares two texts split into Lines, Words, Graphemes,
// Runes or Bytes and returns edits with byte offsets, ready for
// highlighting. SplitLines, SplitWords and SplitGraphemes give the tokens
// as strings, which can be passed to Slices.
//
// The default algorithm is Myers' O(ND) algorithm with its linear-space
// refinement, as GNU diff and git use; Patience and Histogram are git's
// alternatives, which often read better on source code. Options can
// ignore case and white space for text.
//
// # Unified diffs and patches
//
// Unified compares two files' lines and returns a FilePatch whose WriteTo
// writes diff -u or git diff output, including "\ No newline at end of
// file". Parse reads such output, with git's extended headers, into a
// Patch. Apply applies a FilePatch to a text with GNU patch's offset and
// fuzz rules and reports where each hunk went; rejected hunks come back
// as a *RejectError and a FilePatch for a .rej file.
//
//	fp, err := diff.Unified("a/main.go", "b/main.go", before, after, nil)
//	if err != nil {
//		return err
//	}
//	fp.WriteTo(os.Stdout) // --- a/main.go, +++ b/main.go, @@ ... @@
//
//	res, err := diff.Apply(before, fp, nil) // res.Text equals after
//
// # Merging
//
// Merge3 classifies the regions of a three-way comparison of any
// comparable slices, as diff3 does. Merge merges two versions of a text
// against their base and writes conflicts in git's or diff3's style.
//
// # Limits
//
// Every function bounds its work for untrusted input. Options.MaxElements
// caps the lines or tokens per input; Options.MaxCost and Options.MaxWork
// bound the Myers search, which past them finishes with a correct but
// non-minimal script (Script.Minimal reports it) instead of failing, so
// the result depends only on the inputs and options, never on the clock.
// ParseOptions.MaxSize caps patch size and ApplyOptions.MaxWork the hunk
// search. Going over a hard limit returns an error wrapping ErrTooLarge.
//
// # Concurrency
//
// All functions are safe to call from several goroutines at once. A Patch
// and its parts are plain data, safe to read concurrently while nobody
// changes them.
//
// # Status
//
// Experimental: API sketch only, nothing is implemented yet. See
// DESIGN.md for the plan: conformance against GNU diffutils 3.10, git
// 2.43 and GNU patch 2.7.6 on generated inputs, minimality property
// tests and fuzzing. Not supported: context, normal and ed diff formats,
// git binary patches, diff -B (ignore blank lines), and directory
// comparison.
package diff
