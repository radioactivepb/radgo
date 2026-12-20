// node node_number.js LOCALES_FILE OUT_DIR
// Writes options.json (the option sets) and cases.tsv (locale, option
// index, value, output, parts) from Node's Intl.NumberFormat (ICU 78).
// Values: JS numbers as Go-parsable strings, "s:" exact decimal strings,
// "b:" BigInts.
const fs = require("fs");
// Only locales ICU has data for (it falls back to a parent for the rest,
// e.g. az-Arab to az, where CLDR has a locale of its own).
const icuHas = l => new Intl.NumberFormat(l).resolvedOptions().locale === l;
const all = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean).filter(icuHas);
const outDir = process.argv[3];
const main = ["en", "en-IN", "en-GB", "en-CA", "en-AU", "de", "de-CH", "de-AT", "fr", "fr-CH", "fr-CA",
  "es", "es-MX", "it", "pt", "pt-PT", "nl", "sv", "nb", "da", "fi", "pl", "cs", "ru", "uk", "tr",
  "ar", "ar-EG", "ar-SA", "ar-MA", "fa", "he", "hi", "bn", "mr", "th", "ja", "zh", "zh-Hant", "zh-HK",
  "ko", "vi", "id", "sw", "am", "my", "ne", "ur", "ps", "km", "lo", "ka", "hy", "kk", "ta", "te",
  "sr", "sr-Latn", "sl", "ga", "cy", "lt", "lv", "et", "el", "bg", "ro", "hu", "is", "ca", "eu",
  "en-u-nu-arab", "zh-u-nu-hanidec", "ar-u-nu-latn", "hi-u-nu-deva", "th-u-nu-thai", "fa-u-nu-latn",
  "en-u-nu-arabext", "bn-u-nu-latn", "mr-u-nu-latn", "es-419", "pt-AO", "en-001", "en-150", "gsw",
  "rm", "ks", "mni", "sat", "sd", "zu", "yo", "ha", "ig", "so", "ti", "si", "pa", "gu", "kn", "ml", "or", "as"];
const opts = [];
const cases = [];
const nums = [0, -0, 1, -1, 0.5, 1.5, 2.5, -2.5, 3, 11, 21, 101, 1000, 1234.5678, -1234.5678,
  0.000123456, 12345678.9, 1e21, 123456789012, 999999, 999.95, 0.1, 1000000, 2000000, 1.005,
  NaN, Infinity, -Infinity, 7.5e-8, 999500, 1050, 0.045, -0.004, 1e-7, 5e300];
const few = [0, -0, 1, 2, -1234.5678, 0.5, 1234567.891, 1000, 3, 21, 1e9, 999999];
function enc(v) {
  if (typeof v === "bigint") return "b:" + v;
  if (typeof v === "string") return "s:" + v;
  if (Object.is(v, -0)) return "-0";
  return String(v);
}
function partsEnc(ps) {
  return ps.map(p => p.type + "=" + p.value.replace(/\\/g, "\\\\").replace(/\|/g, "\\|")).join("|");
}
function add(locs, o, vals, withParts) {
  const i = opts.length;
  opts.push(o);
  for (const l of locs) {
    let f;
    try { f = new Intl.NumberFormat(l, o); } catch (e) { cases.push([l, i, "", "ERR", ""]); continue; }
    for (const v of vals) {
      const out = f.format(v);
      cases.push([l, i, enc(v), out, withParts ? partsEnc(f.formatToParts(v)) : ""]);
    }
  }
}
// Every locale: basic styles.
add(all, {}, few, false);
add(all, { style: "percent" }, [0.5, -0.123, 12.34], false);
add(all, { style: "currency", currency: "EUR" }, [1, -1234.5, 0], false);
add(all, { notation: "compact" }, [1234, 15000, 1234567, 999999, 2e9, -4.5e12, 1e15], false);
add(all, { notation: "compact", compactDisplay: "long" }, [1000, 1234, 15000, 1234567, 2000000, 2e9, 1e15], false);
add(all, { style: "unit", unit: "kilometer-per-hour", unitDisplay: "long" }, [1, 2.5, 5], false);
// Main locales: styles with parts.
const mainStyle = [
  {}, { style: "percent", maximumFractionDigits: 2 }, { style: "percent", signDisplay: "always" },
  { style: "currency", currency: "USD" }, { style: "currency", currency: "JPY" }, { style: "currency", currency: "CHF", currencyDisplay: "code" },
  { style: "currency", currency: "EUR", currencyDisplay: "name" }, { style: "currency", currency: "USD", currencyDisplay: "narrowSymbol" },
  { style: "currency", currency: "USD", currencySign: "accounting" }, { style: "currency", currency: "USD", currencySign: "accounting", signDisplay: "always" },
  { style: "currency", currency: "GBP", currencySign: "accounting", currencyDisplay: "name" }, { style: "currency", currency: "KWD" },
  { style: "currency", currency: "XYZ" }, { style: "currency", currency: "EUR", notation: "compact" },
  { style: "currency", currency: "USD", currencyDisplay: "code", notation: "compact" }, { style: "currency", currency: "EUR", currencyDisplay: "name", notation: "compact" },
  { notation: "scientific" }, { notation: "engineering" }, { notation: "scientific", maximumSignificantDigits: 3 },
  { notation: "compact" }, { notation: "compact", compactDisplay: "long" }, { notation: "compact", maximumFractionDigits: 2 },
  { style: "percent", notation: "compact" }, { style: "unit", unit: "kilometer", notation: "compact", unitDisplay: "long" },
  { style: "unit", unit: "kilometer" }, { style: "unit", unit: "kilometer", unitDisplay: "long" }, { style: "unit", unit: "kilometer", unitDisplay: "narrow" },
  { style: "unit", unit: "percent" }, { style: "unit", unit: "celsius", unitDisplay: "long" }, { style: "unit", unit: "liter-per-kilometer" },
  { style: "unit", unit: "liter-per-kilometer", unitDisplay: "long" }, { style: "unit", unit: "byte-per-second", unitDisplay: "long" },
  { style: "unit", unit: "megabyte-per-second", unitDisplay: "narrow" }, { style: "unit", unit: "gallon-per-mile" }, { style: "unit", unit: "mile-per-gallon", unitDisplay: "long" },
  { style: "unit", unit: "fluid-ounce", unitDisplay: "long" }, { style: "unit", unit: "day", unitDisplay: "long" }, { style: "unit", unit: "month", unitDisplay: "narrow" },
  { signDisplay: "always" }, { signDisplay: "exceptZero" }, { signDisplay: "negative" }, { signDisplay: "never" },
  { useGrouping: "always" }, { useGrouping: "min2" }, { useGrouping: false }, { minimumIntegerDigits: 4 },
];
const partsLocs = ["en", "de", "fr", "ar", "ar-EG", "ja", "hi", "fa", "he", "th", "zh", "ru", "es", "pt",
  "sw", "my", "en-u-nu-arab", "de-CH", "fr-CH", "ar-u-nu-latn", "ko", "bn", "pl", "es-MX"];
const small = [0, -0, 1, 2, -1234.5678, 1234567.891, 21];
for (const o of mainStyle) {
  add(partsLocs, o, few, true);
  add(main.filter(l => !partsLocs.includes(l)), o, small, false);
}
// Rounding options: a few locales, many numbers.
const rnd = ["en", "de", "ar-EG", "hi"];
const roundOpts = [
  { maximumFractionDigits: 0 }, { maximumFractionDigits: 2 }, { minimumFractionDigits: 2 }, { minimumFractionDigits: 3, maximumFractionDigits: 5 },
  { maximumFractionDigits: 20 }, { minimumFractionDigits: 100 },
  { maximumSignificantDigits: 1 }, { maximumSignificantDigits: 3 }, { minimumSignificantDigits: 5 }, { minimumSignificantDigits: 2, maximumSignificantDigits: 4 },
  { maximumSignificantDigits: 21 }, { minimumSignificantDigits: 21 },
  { minimumSignificantDigits: 2, maximumFractionDigits: 1, roundingPriority: "lessPrecision" },
  { minimumSignificantDigits: 2, maximumFractionDigits: 1, roundingPriority: "morePrecision" },
  { maximumSignificantDigits: 2, maximumFractionDigits: 2, roundingPriority: "morePrecision" },
  { maximumSignificantDigits: 2, maximumFractionDigits: 2, roundingPriority: "lessPrecision" },
  { minimumFractionDigits: 2, maximumSignificantDigits: 2, roundingPriority: "morePrecision" },
  { minimumFractionDigits: 2, maximumSignificantDigits: 2, roundingPriority: "lessPrecision" },
  { maximumFractionDigits: 2, trailingZeroDisplay: "stripIfInteger", minimumFractionDigits: 2 },
  { minimumSignificantDigits: 4, trailingZeroDisplay: "stripIfInteger" },
  { maximumFractionDigits: 0, roundingIncrement: 5 }, { maximumFractionDigits: 2, minimumFractionDigits: 2, roundingIncrement: 25 },
  { maximumFractionDigits: 1, minimumFractionDigits: 1, roundingIncrement: 5000 }, { maximumFractionDigits: 0, roundingIncrement: 50, roundingMode: "halfEven" },
];
for (const m of ["ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven"]) {
  roundOpts.push({ maximumFractionDigits: 0, roundingMode: m });
  roundOpts.push({ maximumSignificantDigits: 2, roundingMode: m });
}
for (const n of ["scientific", "engineering", "compact"]) {
  roundOpts.push({ notation: n, maximumFractionDigits: 1, roundingMode: "floor" });
  roundOpts.push({ notation: n, minimumSignificantDigits: 3 });
}
roundOpts.push({ style: "currency", currency: "USD", maximumFractionDigits: 0 });
roundOpts.push({ style: "currency", currency: "USD", minimumFractionDigits: 0 });
roundOpts.push({ style: "currency", currency: "JPY", maximumSignificantDigits: 2 });
roundOpts.push({ style: "currency", currency: "USD", notation: "scientific" });
roundOpts.push({ style: "percent", minimumFractionDigits: 1 });
for (const o of roundOpts) add(rnd, o, nums, false);
// Exact values.
const exact = ["123456789012345678901234567890.123456789", "-0.00000000000000000000000000001", "1e400", "-1e-400",
  "0.5", "2.5", "1.0000000000000000000000001", "", "  42  ", "0x1F", "+7", "-0", "9.99999999999999999999999"];
add(["en", "de"], { maximumFractionDigits: 100 }, exact, false);
add(["en"], { maximumSignificantDigits: 21, roundingMode: "halfEven" }, exact, false);
add(["en"], { notation: "compact" }, exact, false);
add(["en"], { notation: "scientific" }, exact, false);
add(["en", "fr"], {}, [10n ** 30n, -(2n ** 70n), 0n], false);
fs.writeFileSync(outDir + "/options.json", JSON.stringify(opts, null, 0).replace(/\},\{/g, "},\n{") + "\n");
const esc = s => String(s).replace(/\\/g, "\\\\").replace(/\t/g, "\\t").replace(/\n/g, "\\n");
fs.writeFileSync(outDir + "/cases.tsv", cases.map(r => r.map(esc).join("\t")).join("\n") + "\n");
console.error(opts.length + " option sets, " + cases.length + " cases");
