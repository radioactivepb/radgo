// node node_range.js OUT_FILE
// Writes range cases (locale, options JSON, start, end, output, parts with
// sources) from Node's Intl.NumberFormat.prototype.formatRange (ICU 78).
const fs = require("fs");
const locs = ["en", "en-IN", "en-GB", "de", "de-CH", "fr", "fr-CA", "es", "es-MX", "it", "pt", "pt-PT",
  "nl", "sv", "da", "fi", "pl", "cs", "ru", "uk", "tr", "ar", "ar-EG", "fa", "he", "hi", "bn", "th", "ja",
  "zh", "zh-Hant", "ko", "vi", "id", "sw", "am", "my", "ka", "hy", "kk", "ta", "sr", "sl", "ga", "cy",
  "lt", "lv", "el", "bg", "ro", "hu", "ca", "en-u-nu-arab", "ar-u-nu-latn", "hi-u-nu-deva", "es-419", "gsw", "be", "mk", "is"];
const partsLocs = new Set(["en", "de", "fr", "ar", "ja", "hi", "fa", "he", "ru", "es", "pl", "zh", "en-u-nu-arab", "be", "bg"]);
const styles = [
  {}, { maximumFractionDigits: 0 }, { minimumFractionDigits: 2 }, { maximumSignificantDigits: 2 },
  { style: "percent" }, { style: "percent", signDisplay: "always" },
  { style: "currency", currency: "USD" }, { style: "currency", currency: "EUR" }, { style: "currency", currency: "JPY" },
  { style: "currency", currency: "CHF", currencyDisplay: "code" }, { style: "currency", currency: "EUR", currencyDisplay: "name" },
  { style: "currency", currency: "USD", currencySign: "accounting" }, { style: "currency", currency: "USD", notation: "compact" },
  { style: "currency", currency: "EUR", currencyDisplay: "name", notation: "compact" },
  { notation: "scientific" }, { notation: "engineering" }, { notation: "compact" }, { notation: "compact", compactDisplay: "long" },
  { style: "unit", unit: "kilometer" }, { style: "unit", unit: "kilometer", unitDisplay: "long" }, { style: "unit", unit: "kilometer", unitDisplay: "narrow" },
  { style: "unit", unit: "percent" }, { style: "unit", unit: "celsius", unitDisplay: "long" }, { style: "unit", unit: "liter-per-kilometer", unitDisplay: "long" },
  { style: "unit", unit: "day", unitDisplay: "long" }, { style: "unit", unit: "byte", notation: "compact", unitDisplay: "long" },
  { signDisplay: "always" }, { signDisplay: "exceptZero" }, { signDisplay: "negative" }, { signDisplay: "never" },
  { useGrouping: false }, { minimumIntegerDigits: 3 },
];
const pairs = [[3, 5], [5, 3], [-5, -3], [-5, 3], [0, 1], [1, 1], [2.9999, 3], [1000, 5000], [1000, 5e6], [1, 1e6],
  [-0, 0], [0, -0], [0.5, 1.5], [1234.5, 1234.5], [-Infinity, Infinity], [Infinity, Infinity], [-Infinity, -Infinity], [1, 2],
  [21, 22], [0.001, 0.002], [999.95, 1000], [1e21, 2e21], [-1, -1], [2, 5], [11, 25], [0, 0], [100, 102]];
const enc = v => Object.is(v, -0) ? "-0" : String(v);
const partsEnc = ps => ps.map(p => [p.type, p.value, p.source].map(s => s.replace(/\\/g, "\\\\").replace(/\|/g, "\\|").replace(/=/g, "\\=")).join("=")).join("|");
const esc = s => String(s).replace(/\\/g, "\\\\").replace(/\t/g, "\\t").replace(/\n/g, "\\n");
const rows = [];
for (const l of locs) for (const o of styles) {
  const f = new Intl.NumberFormat(l, o);
  for (const [a, b] of pairs) {
    rows.push([l, JSON.stringify(o), enc(a), enc(b), f.formatRange(a, b), partsLocs.has(l) ? partsEnc(f.formatRangeToParts(a, b)) : ""]);
  }
}
// Exact strings and BigInts.
for (const l of ["en", "de"]) {
  const f = new Intl.NumberFormat(l, { maximumFractionDigits: 30 });
  for (const [a, b] of [["1.000000000000000000001", "1.000000000000000000002"], ["1e400", "2e400"], ["-1e-30", "1e-30"]]) {
    rows.push([l, JSON.stringify({ maximumFractionDigits: 30 }), "s:" + a, "s:" + b, f.formatRange(a, b), partsEnc(f.formatRangeToParts(a, b))]);
  }
}
fs.writeFileSync(process.argv[2], rows.map(r => r.map(esc).join("\t")).join("\n") + "\n");
console.error(rows.length + " cases");
