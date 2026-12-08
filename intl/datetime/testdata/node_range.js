// node node_range.js LOCALES_FILE OPTIONS_JSON OUT
// Writes node-range-icu78.tsv (locale, option index, pair index, parts)
// from Node's Intl.DateTimeFormat formatRangeToParts (ICU 78.3), over the
// option sets of options.json. Parts are type code + source code
// (s startRange, e endRange, x shared) + value, joined by "|".
const fs = require("fs");
const icuHas = l => new Intl.DateTimeFormat(l).resolvedOptions().locale === l;
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean).filter(icuHas);
const opts = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const U = Date.UTC;
const t0 = U(2024, 0, 5, 15, 4, 5, 123);
const pairs = [
  [t0, U(2025, 2, 9, 8, 30, 0, 0)],    // year
  [t0, U(2024, 2, 9, 15, 4, 5, 123)],  // month
  [t0, U(2024, 0, 7, 9, 4, 5, 123)],   // day
  [U(2024, 0, 5, 9, 30, 0, 0), t0],    // am/pm
  [t0, U(2024, 0, 5, 17, 4, 5, 123)],  // hour
  [t0, U(2024, 0, 5, 15, 11, 5, 123)], // minute
  [t0, U(2024, 0, 5, 15, 4, 7, 123)],  // second
  [t0, t0 + 1],                        // millisecond
  [t0, t0],                            // same
  [U(-49, 11, 31, 12, 0, 0, 0), t0],   // era
  [U(2024, 0, 5, 11, 0, 0, 0), U(2024, 0, 5, 12, 0, 0, 0)], // to noon
  [t0, U(2023, 11, 30, 23, 0, 0, 0)],  // end before start
  [U(2024, 0, 5, 0, 0, 0, 0), U(2024, 0, 5, 0, 45, 0, 0)],  // midnight
];
const code = { weekday: "w", era: "G", year: "y", month: "M", day: "d", dayPeriod: "B", hour: "h", minute: "m",
  second: "s", fractionalSecond: "S", timeZoneName: "z", literal: "l", relatedYear: "r", yearName: "Y", unknown: "u" };
const src = { startRange: "s", endRange: "e", shared: "x" };
const majors = new Set(["en", "en-GB", "en-IN", "de", "fr", "fr-CA", "es", "es-MX", "it", "pt", "pt-PT", "ru", "pl", "uk", "ja", "ko",
  "zh", "zh-Hant", "zh-HK", "ar", "ar-EG", "he", "fa", "hi", "bn", "th", "tr", "vi", "id", "nl", "sv", "fi", "da", "nb", "cs", "el", "hu", "ro", "sr", "sr-Latn"]);
const lines = [];
for (const l of locs) {
  const major = majors.has(l);
  opts.forEach((o, i) => {
    if (!major && i % 3 !== 0) return;
    const f = new Intl.DateTimeFormat(l, o);
    // A week-year pattern (gd's "LLL Y") makes V8 crash in formatToParts.
    if (/2025/.test(f.format(U(2024, 11, 31, 12)))) return;
    pairs.forEach(([x, y], pi) => {
      if (!major && pi % 4 !== i % 4) return;
      lines.push([l, i, pi, f.formatRangeToParts(x, y).map(p => code[p.type] + src[p.source] + p.value).join("|")].join("\t"));
    });
  });
}
fs.writeFileSync(process.argv[4], lines.join("\n") + "\n");
console.error(lines.length);
