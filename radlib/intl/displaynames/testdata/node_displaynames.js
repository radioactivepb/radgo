// node node_displaynames.js LOCALES_FILE CODES_JSON OUT
// Intl.DisplayNames outputs (ICU 78.3). CODES_JSON maps type to codes (see
// gen_codes.py). Each line is: locale, "type/style/fallback/languageDisplay",
// code, result (JSON string, "undefined" or "RangeError"). Lines whose
// type is "resolved" give resolvedOptions().locale.
const fs = require("fs");
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean);
const codes = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const out = [];
const majors = new Set(["en", "en-GB", "en-AU", "en-IN", "de", "de-AT", "fr", "fr-CA", "es", "es-MX", "es-419", "it", "pt", "pt-PT", "ru", "pl", "uk", "ja", "ko",
  "zh", "zh-Hant", "zh-HK", "ar", "he", "fa", "hi", "bn", "th", "tr", "vi", "id", "nl", "sv", "fi", "da", "nb", "cs", "el", "hu", "ro", "sr", "sr-Latn", "ca", "az", "yue", "nds", "ms"]);
const SALT = process.env.DN_SALT || "";
function h(s) { s = SALT + s; let x = 2166136261; for (let i = 0; i < s.length; i++) { x ^= s.charCodeAt(i); x = Math.imul(x, 16777619) >>> 0; } return x; }
const styles = ["long", "short", "narrow"], fbs = ["code", "none"], lds = ["dialect", "standard"];
function run(l, type, code, style, fb, ld) {
  const o = { type, style, fallback: fb };
  if (type === "language") o.languageDisplay = ld;
  let r;
  try {
    const v = new Intl.DisplayNames(l, o).of(code);
    r = v === undefined ? "undefined" : JSON.stringify(v);
  } catch (e) { r = e.name; }
  out.push([l, [type, style, fb, type === "language" ? ld : ""].join("/"), code, r].join("\t"));
}
for (const l of locs) {
  let d;
  try { d = new Intl.DisplayNames(l, { type: "region" }); } catch (e) { continue; }
  out.push([l, "resolved", "", d.resolvedOptions().locale].join("\t"));
  const major = majors.has(l);
  for (const type of Object.keys(codes)) {
    const list = codes[type];
    const want = major ? (type === "language" ? 450 : 150) : (type === "language" ? 16 : 8);
    const step = Math.max(1, Math.floor(list.length / want));
    list.forEach(code => {
      if (h(l + "|" + type + "|" + code) % step !== 0) return;
      // Every picked code gets a style/fallback/languageDisplay mix.
      for (let k = 0; k < (major ? 2 : 1); k++) {
        const hv = h(l + code + k);
        run(l, type, code, styles[hv % 3], fbs[Math.floor(hv / 3) % 2], lds[Math.floor(hv / 6) % 2]);
      }
    });
  }
}
fs.writeFileSync(process.argv[4], out.join("\n") + "\n");
console.error(out.length);
