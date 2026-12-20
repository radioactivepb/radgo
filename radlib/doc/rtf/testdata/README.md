# rtf test data

- `writer.rtf`: LibreOffice 24.2's conversion (`soffice --headless
  --convert-to rtf`) of a DOCX that doc/docx wrote from Markdown
  (headings, formatting, link, nested and numbered lists, quote, code
  block, table, footnote, Unicode).
- `word-various.rtf`: `testRTFVarious.rtf` from Apache Tika's test
  documents (Apache License 2.0), written by Word: footnote, lists,
  table, hyperlink, Japanese and Gothic text, a text box.
- `legacy.rtf`: hand-written; code pages from \ansicpg and \fcharset
  (Cyrillic, Shift_JIS, Central European), a Word 95/WordPad \pn list.
- `*.md`: goldens written by `go test -run Golden -update`, checked
  against LibreOffice's text export.

Bigger checks: `RTF_CORPUS=dir go test -run Corpus` compares words with
`dir/pandoc/<name>.txt` (`pandoc -f rtf -t plain --wrap=none`) or, with
`RTF_REF=txt`, LibreOffice's `dir/txt/<name>.txt` (`soffice --headless
--convert-to "txt:Text (encoded):UTF8"`). The doc/docx corpus converted
to RTF with LibreOffice and Apache Tika's `testRTF*.rtf` files both work
well; `RTF_DIFF=1` lists the words that differ.
