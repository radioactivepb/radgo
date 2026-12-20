const fs = require("fs");
const locales = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean);
const nums = ["0","1","2","3","4","5","6","7","8","10","11","12","13","14","15","19","20","21","22","23","25","40","100","101","102","111","200","1000","1001","10000","100000","1000000","2000000","0.0","0.5","1.0","1.5","2.0","2.5","0.1","0.2","1.1","1.25","10.0","11.1","0.01","100.5","3.3"];
const out = [];
for (const loc of locales) {
  for (const type of ["cardinal", "ordinal"]) {
    for (const s of nums) {
      const v = s.includes(".") ? s.split(".")[1].length : 0;
      if (type === "ordinal" && v > 0) continue;
      const pr = new Intl.PluralRules(loc, { type, minimumFractionDigits: v, maximumFractionDigits: v });
      out.push([loc, type[0], s, pr.select(Number(s))]);
    }
  }
}
fs.writeFileSync(process.argv[3], out.map(r => r.join("\t")).join("\n") + "\n");
