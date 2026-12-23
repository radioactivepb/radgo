# Bundled word lists

The files in `data/` are the word lists of ICU's dictionary break
engines, from the [ICU](https://github.com/unicode-org/icu) repository at
tag `release-78.3` (commit 21d1eb0f306e1141c10931e914dfc038c06121da),
directory `icu4c/source/data/brkitr/dictionaries/`. Only the words are
used: comments and the order of the source files are not kept. `gen.go`
regenerates them from a checkout of that tag (no network needed at build
time; the data is committed):

    git clone --depth 1 --branch release-78.3 https://github.com/unicode-org/icu.git /tmp/icu
    go run gen.go -icu /tmp/icu -tag release-78.3

| File | Source | Words | Licence |
|------|--------|-------|---------|
| thai.gz | thaidict.txt | 26,383 | Unicode License V3 (IBM, Apple and others) |
| lao.gz | laodict.txt | 30,550 | Unicode License V3, and the BSD-style notice of Brian Eugene Wilson and Robert Martin Campbell (lao-dictionary project) |
| khmer.gz | khmerdict.txt | 81,028 | Unicode License V3 (IBM and others) |
| mymr.gz | burmesedict.txt | 41,120 | Unicode License V3, and the BSD-style notice of LeRoy Benjamin Sharon (myanmar-karen-word-lists) |

The licence texts are in the NOTICE file at the root of the module
(section 5 for the Unicode License V3, sections 16 and 17 for the two
BSD-style notices). The break engine in this package is a port of ICU's
`icu4c/source/common/dictbe.cpp` and `dictionarydata.cpp` (same tag),
also under the Unicode License V3.

## File format

Each file is gzip-compressed. Inside:

- 4 bytes `RLBD`, then a format version byte (1).
- The block base as a little-endian uint32 (U+0E00, U+0E80, U+1780,
  U+1000), then the word count as a little-endian uint32.
- One byte holding the length of the ICU tag, then the tag.
- The words, sorted by their bytes, front-coded: for each word one byte
  with the length it shares with the word before, one byte with the
  length of the rest, then the rest.

A word is stored one byte per code point, as ICU's own dictionaries are:
the code point minus the block base (0x00 to 0xFD), ZWNJ (U+200C) as 0xFE
and ZWJ (U+200D) as 0xFF.
