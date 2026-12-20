const fs = require("fs");
const tags = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean);
const out = [];
for (const t of tags) {
  let r = { tag: t };
  try {
    r.canon = Intl.getCanonicalLocales(t)[0];
    const l = new Intl.Locale(t);
    r.max = l.maximize().toString();
    r.min = l.minimize().toString();
    r.rtl = (l.getTextInfo ? l.getTextInfo() : l.textInfo).direction === "rtl";
    r.week = l.getWeekInfo ? l.getWeekInfo() : l.weekInfo;
  } catch (e) { r.err = true; }
  out.push(r);
}
fs.writeFileSync(process.argv[3], JSON.stringify(out, null, 0).replace(/},{/g, "},\n{"));
