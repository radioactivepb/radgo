package buffer_test

import (
	"fmt"
	"regexp"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

func Example() {
	b := buffer.NewString("Hello world\n")
	b.InsertString(5, ",")
	b.ReplaceString(7, 5, "there")
	fmt.Printf("%q\n", b.String())

	b.Undo()
	fmt.Printf("%q\n", b.String())
	b.Redo()
	fmt.Printf("%q\n", b.String())
	// Output:
	// "Hello, there\n"
	// "Hello, world\n"
	// "Hello, there\n"
}

func ExampleBuffer_MergeTyping() {
	b := buffer.NewString("")
	b.MergeTyping = true
	for i, r := range "type" {
		b.InsertString(i, string(r)) // one call per key press
	}
	b.Seal() // the cursor moved: start a new undo step
	b.InsertString(0, ">")
	fmt.Printf("%q\n", b.String())
	b.Undo()
	fmt.Printf("%q\n", b.String())
	b.Undo()
	fmt.Printf("%q\n", b.String())
	// Output:
	// ">type"
	// "type"
	// ""
}

func ExampleBuffer_Apply() {
	// Two cursors type at once, as one undo step.
	b := buffer.NewString("a = 1\nb = 2\n")
	b.Apply([]buffer.Edit{
		{Off: 0, Text: []byte("let ")},
		{Off: 6, Text: []byte("let ")},
	})
	fmt.Print(b.String())
	// Output:
	// let a = 1
	// let b = 2
}

func ExampleBuffer_NewMark() {
	b := buffer.NewString("one three")
	cursor := b.NewMark(4, buffer.After)
	b.InsertString(4, "two ") // typing at the cursor moves it along
	b.InsertString(0, "zero ")
	fmt.Println(cursor.Offset(), cursor.Pos())
	// Output:
	// 13 {0 13}
}

func ExampleBuffer_Watch() {
	b := buffer.NewString("a\nb\nc\n")
	b.Watch(func(c buffer.Change) {
		fmt.Printf("line %d: -%d +%d lines\n", c.Line, c.RemovedLines, c.InsertedLines)
	})
	b.Delete(2, 2)          // remove "b\n"
	b.InsertString(0, "\n") // add a line at the top
	// Output:
	// line 1: -1 +0 lines
	// line 0: -0 +1 lines
}

func ExampleSnapshot() {
	b := buffer.NewString("draft")
	s := b.Snapshot() // hand this to another goroutine, e.g. to save
	b.InsertString(5, " 2")
	fmt.Println(s.String(), "|", b.String())
	// Output:
	// draft | draft 2
}

func ExampleSnapshot_NewReader() {
	b := buffer.NewString("first line\nsecond line\n")
	loc := regexp.MustCompile(`sec\w+`).FindReaderIndex(b.NewReader(0))
	fmt.Println(loc, b.Pos(loc[0]))
	// Output:
	// [11 17] {1 0}
}

func ExampleSnapshot_PosUnits() {
	// An LSP client counts columns in UTF-16 code units.
	b := buffer.NewString("let 😀 = 1")
	off := 9 // the byte offset of "="
	fmt.Println(b.Pos(off), b.Snapshot().PosUnits(off, buffer.UTF16))
	// Output:
	// {0 9} {0 7}
}

func ExampleSnapshot_PosUnits_graphemes() {
	// A status bar counts what the reader sees as characters, from one.
	s := buffer.NewString("first\ncafe\u0301 👩‍🚀 ok").Snapshot()
	off := s.Index([]byte("ok"), 0)
	p := s.PosUnits(off, buffer.Graphemes)
	fmt.Printf("Ln %d, Col %d\n", p.Line+1, p.Col+1)
	fmt.Println(s.Pos(off).Col, "bytes;", s.OffsetUnits(p, buffer.Graphemes) == off)
	// Output:
	// Ln 2, Col 8
	// 19 bytes; true
}

func ExampleSnapshot_NextWord() {
	s := buffer.NewString("go to the next word").Snapshot()
	off := 0
	for off < s.Len() {
		off = s.NextWord(off)
		fmt.Print(off, " ")
	}
	fmt.Println()
	// Output:
	// 2 5 9 14 19
}
