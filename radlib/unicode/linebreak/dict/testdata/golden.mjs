// golden.mjs writes the golden files of the dict tests: for each corpus
// file <dir>/<code>.txt (one line of text each, from
// `go test -run TestWriteCorpus -corpus <dir>`), it writes
// <out>/golden-<code>.txt.gz with each line, a tab and the indexes (in
// code points) where ICU's word break iterator starts a new word.
//
//	node testdata/golden.mjs /tmp/sea testdata
//
// Run with Node 22 or later built with full ICU; process.versions.icu
// must be 78.x so the results match the bundled word lists.
import { readFileSync, writeFileSync } from "node:fs";
import { gzipSync } from "node:zlib";
import { join } from "node:path";

const [dir, out] = process.argv.slice(2);
if (!dir || !out) {
  console.error("usage: node golden.mjs CORPUS_DIR OUT_DIR");
  process.exit(2);
}
if (!process.versions.icu.startsWith("78.")) {
  console.error(`ICU ${process.versions.icu}, want 78.x`);
  process.exit(1);
}
const locales = { Thai: "th", Laoo: "lo", Khmr: "km", Mymr: "my" };
for (const [code, locale] of Object.entries(locales)) {
  const seg = new Intl.Segmenter(locale, { granularity: "word" });
  const lines = readFileSync(join(dir, code + ".txt"), "utf8").split("\n").filter((l) => l !== "");
  const rows = lines.map((text) => {
    const breaks = [];
    for (const s of seg.segment(text)) {
      if (s.index > 0) {
        breaks.push([...text.slice(0, s.index)].length); // UTF-16 to code points
      }
    }
    return text + "\t" + breaks.join(" ");
  });
  const file = join(out, `golden-${code}.txt.gz`);
  // mtime 0 and no name, so the output depends only on the input.
  writeFileSync(file, gzipSync(rows.join("\n") + "\n", { level: 9 }));
  console.log(`${file}: ${rows.length} lines (ICU ${process.versions.icu})`);
}
