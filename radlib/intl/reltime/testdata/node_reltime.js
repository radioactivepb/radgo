// node node_reltime.js LOCALES_FILE OUT: Intl.RelativeTimeFormat outputs
// (ICU 78.3). Parts: type initial + value, "u" marks a unit attribute.
const fs = require("fs");
const icuHas = l => new Intl.RelativeTimeFormat(l).resolvedOptions().locale === l;
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean).filter(icuHas);
const all = ["year", "quarter", "month", "week", "day", "hour", "minute", "second"];
const full = [-2, -1, -0, 0, 1, 2, 3, 1.5, -12345.678, 21];
const out = [];
const enc = v => Object.is(v, -0) ? "-0" : String(v);
function add(l, style, numeric, units, vals) {
  const f = new Intl.RelativeTimeFormat(l, { style, numeric });
  for (const u of units) for (const v of vals)
    out.push([l, style, numeric, u, enc(v), f.formatToParts(v, u).map(p => p.type[0] + (p.unit ? "u" : "") + p.value).join("|")].join("\t"));
}
for (const l of locs) {
  if (["en", "ar", "de", "pl", "ja"].includes(l)) {
    for (const style of ["long", "short", "narrow"]) for (const numeric of ["always", "auto"]) add(l, style, numeric, all, full);
    continue;
  }
  add(l, "long", "always", all, [-1, 2]);
  add(l, "long", "auto", ["day"], [-2, -1, 0, 1, 2]);
  add(l, "short", "always", ["month"], [-3, 1.5]);
  add(l, "narrow", "auto", ["second", "year"], [0, 5]);
}
fs.writeFileSync(process.argv[3], out.join("\n") + "\n");
console.error(out.length);
