// Package epub reads and writes EPUB e-books (EPUB 2 and 3).
//
// # Reading
//
// Open or OpenFile reads a book's metadata (title, authors, language,
// identifier, publisher, dates, subjects, cover), its manifest of files,
// its reading order (the spine) and its table of contents, from the
// EPUB 3 navigation document or the EPUB 2 NCX. Item contents are read
// on demand; Item.Text and Book.Text extract readable text from the
// XHTML chapters, for search indexes and previews:
//
//	b, err := epub.OpenFile("book.epub", nil)
//	if err != nil { ... }
//	defer b.Close()
//	fmt.Println(b.Title, b.Authors)
//	for _, e := range b.TOC {
//		fmt.Println(e.Title, e.Path)
//	}
//	text, err := b.Text()
//
// Fonts obfuscated with the IDPF or Adobe algorithm are de-obfuscated;
// items under DRM give ErrEncrypted.
//
// # Writing
//
// NewWriter writes an EPUB 3 book that EPUB 2 reading systems open too
// (it carries an NCX). Chapters are XHTML fragments or Markdown; images,
// fonts and other files are added by path and referred to from the
// chapters:
//
//	w := epub.NewWriter(f, &epub.Metadata{Title: "Notes", Authors: []string{"Me"}})
//	w.AddFile("img/map.png", "", png)
//	w.AddChapter("Start", `<h1>Start</h1><p><img src="img/map.png" alt="Map"/></p>`)
//	w.AddMarkdown([]byte("# Next\n\nMore *text*."))
//	err := w.Close()
//
// Not supported: media overlays, fixed-layout properties and page lists
// on write; rendering (pair the chapters with an HTML/CSS engine).
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package epub
