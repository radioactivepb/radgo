// node node_datetime.js LOCALES_FILE OUT_DIR
// Writes options.json (option sets) and node-icu78.tsv (locale, option
// index, time index, parts) from Node's Intl.DateTimeFormat (ICU 78.3),
// plus resolved.tsv (locale, option index, resolvedOptions JSON) for the
// major locales. Parts are type code + value joined by "|".
const fs = require("fs");
const icuHas = l => new Intl.DateTimeFormat(l).resolvedOptions().locale === l;
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean).filter(icuHas);
const out = process.argv[3];
const times = [Date.UTC(2024, 0, 5, 15, 4, 5, 123), Date.UTC(2023, 6, 9, 0, 7, 9, 5), Date.UTC(-49, 11, 31, 12, 0, 0, 0)];
const code = { weekday: "w", era: "G", year: "y", month: "M", day: "d", dayPeriod: "B", hour: "h", minute: "m",
  second: "s", fractionalSecond: "S", timeZoneName: "z", literal: "l", relatedYear: "r", yearName: "Y", unknown: "u" };
const core = [], full = [];
const add = (o, isCore) => { (isCore ? core : full).push(o); };
const U = { timeZone: "UTC" };
add({}, true);
for (const s of ["full", "long", "medium", "short"]) add({ dateStyle: s }, true);
for (const s of ["full", "long", "medium", "short"]) add({ timeStyle: s }, true);
add({ dateStyle: "full", timeStyle: "long" }, true);
add({ dateStyle: "long", timeStyle: "medium" });
add({ dateStyle: "medium", timeStyle: "short" }, true);
add({ dateStyle: "short", timeStyle: "full" });
add({ timeStyle: "short", hour12: true }, true);
add({ timeStyle: "medium", hourCycle: "h23" });
add({ timeStyle: "short", hour12: false }, true);
add({ weekday: "long", year: "numeric", month: "long", day: "numeric" }, true);
add({ month: "short", day: "numeric" }, true);
add({ year: "numeric", month: "short" });
add({ year: "2-digit", month: "2-digit", day: "2-digit" });
add({ hour: "numeric", minute: "2-digit" }, true);
add({ hour: "2-digit", minute: "2-digit", second: "2-digit" }, true);
add({ hour: "numeric", minute: "2-digit", hour12: false });
add({ hour: "numeric", hour12: true }, true);
add({ hour: "numeric", minute: "numeric", hourCycle: "h11" });
add({ hour: "numeric", hourCycle: "h24" });
add({ weekday: "short" });
add({ month: "narrow" });
add({ month: "long" });
add({ era: "long", year: "numeric" }, true);
add({ era: "short", year: "numeric", month: "short", day: "numeric" });
add({ dayPeriod: "short", hour: "numeric" }, true);
add({ dayPeriod: "long" }, true);
add({ dayPeriod: "narrow", hour: "numeric", minute: "numeric" });
add({ minute: "2-digit", second: "2-digit" });
add({ second: "numeric", fractionalSecondDigits: 3 }, true);
add({ hour: "numeric", minute: "2-digit", second: "2-digit", fractionalSecondDigits: 1 });
add({ weekday: "short", hour: "numeric", minute: "numeric" });
add({ month: "long", day: "numeric", hour: "numeric", minute: "numeric" });
add({ year: "numeric", month: "long", day: "numeric", weekday: "long", hour: "numeric", minute: "numeric", second: "numeric", timeZoneName: "short" }, true);
add({ year: "numeric", day: "numeric" }, true);
add({ month: "numeric", hour: "numeric" });
add({ weekday: "long", day: "numeric" });
add({ year: "numeric", month: "numeric" });
add({ month: "numeric", day: "numeric" });
for (const z of ["America/Los_Angeles", "Asia/Kolkata", "Europe/London", "America/Sao_Paulo", "Australia/Lord_Howe", "Europe/Berlin"])
  for (const n of ["short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"])
    add({ hour: "numeric", minute: "numeric", timeZoneName: n, timeZone: z }, z === "America/Los_Angeles" || z === "Asia/Kolkata");
add({ dateStyle: "medium", timeStyle: "full", timeZone: "America/New_York" });
const majors = new Set(["en", "en-GB", "en-IN", "de", "fr", "fr-CA", "es", "es-MX", "it", "pt", "pt-PT", "ru", "pl", "uk", "ja", "ko",
  "zh", "zh-Hant", "zh-HK", "ar", "ar-EG", "he", "fa", "hi", "bn", "th", "tr", "vi", "id", "nl", "sv", "fi", "da", "nb", "cs", "el", "hu", "ro", "sr", "sr-Latn"]);
const opts = [...core, ...full].map(o => Object.assign({ calendar: "gregory" }, o.timeZone ? {} : U, o));
const nCore = core.length;
fs.writeFileSync(out + "/options.json", JSON.stringify(opts, null, 0).replace(/\},\{/g, "},\n{") + "\n");
const lines = [], res = [];
for (const l of locs) {
  const major = majors.has(l);
  opts.forEach((o, i) => {
    if (!major && i >= nCore) return;
    const f = new Intl.DateTimeFormat(l, o);
    const ts = major ? (o.timeZone === "UTC" ? [0, 1, 2] : [0, 1]) : [0];
    for (const ti of ts)
      lines.push([l, i, ti, f.formatToParts(times[ti]).map(p => code[p.type] + p.value).join("|")].join("\t"));
    if (major) res.push([l, i, JSON.stringify(f.resolvedOptions())].join("\t"));
  });
}
fs.writeFileSync(out + "/node-icu78.tsv", lines.join("\n") + "\n");
fs.writeFileSync(out + "/resolved.tsv", res.join("\n") + "\n");
console.error(lines.length, res.length);
