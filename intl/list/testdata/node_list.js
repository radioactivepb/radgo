// node node_list.js LOCALES_FILE OUT: Intl.ListFormat outputs (ICU 78.3).
const fs = require("fs");
const icuHas = l => new Intl.ListFormat(l).resolvedOptions().locale === l;
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean).filter(icuHas);
const basic = [["a", "b"], ["a", "b", "c", "d"]];
const special = [[], ["a"], ["a", "b", "c"], ["a", "b", "c", "d", "e"], ["Juan", "Inés"], ["Juan", "hielo"], ["Juan", "hierro"], ["Juan", "hia"], ["uno", "otro"], ["7", "8"], ["10", "11"], ["10", "11 gatos"], ["10", "110"], ["x", "Hola"],
  ["א", "ב"], ["א", "B"], ["א", "ב", "1"]];
const out = [];
for (const l of locs) for (const type of ["conjunction", "disjunction", "unit"]) for (const style of ["long", "short", "narrow"]) {
  const f = new Intl.ListFormat(l, { type, style });
  for (const x of /^(es|he|en)$/.test(l) ? basic.concat(special) : basic) {
    out.push([l, type, style, x.join("|"), f.formatToParts(x).map(p => p.type[0] + p.value).join("|")].join("\t"));
  }
}
fs.writeFileSync(process.argv[3], out.join("\n") + "\n");
console.error(out.length);
