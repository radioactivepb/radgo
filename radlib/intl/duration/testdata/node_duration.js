// node --harmony-intl-duration-format node_duration.js LOCALES_FILE > out.jsonl
// (or: bun node_duration.js LOCALES_FILE). Env DUR_SALT varies the sample.
const fs = require("fs");
const locs = fs.readFileSync(process.argv[2], "utf8").split("\n").filter(Boolean);
let seed = 0;
for (const c of process.env.DUR_SALT || "a") seed = (seed * 131 + c.charCodeAt(0)) >>> 0;
function rnd() { seed = (seed + 0x6D2B79F5) >>> 0; let t = seed; t = Math.imul(t ^ (t >>> 15), t | 1); t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296; }
const pick = (a) => a[Math.floor(rnd() * a.length)];
const units = ["years", "months", "weeks", "days", "hours", "minutes", "seconds", "milliseconds", "microseconds", "nanoseconds"];
const styles = ["long", "short", "narrow"];
function opts() {
  const o = {};
  if (rnd() < 0.85) o.style = pick(["long", "short", "narrow", "digital", "digital"]);
  if (rnd() < 0.08) o.numberingSystem = pick(["arab", "deva", "thai", "latn", "fullwide", "beng", "arabext", "mymr", "bogus"]);
  for (let i = 0; i < units.length; i++) {
    if (rnd() < 0.18) {
      const ok = i >= 4 ? [...styles, "numeric", "2-digit"] : styles;
      o[units[i]] = rnd() < 0.03 ? "bogus" : pick(ok);
    }
    if (rnd() < 0.12) o[units[i] + "Display"] = pick(["auto", "always"]);
  }
  if (rnd() < 0.25) o.fractionalDigits = Math.floor(rnd() * 10);
  if (rnd() < 0.02) o.fractionalDigits = pick([-1, 10]);
  return o;
}
function num(max) { const r = rnd(); if (r < 0.4) return 0; if (r < 0.9) return Math.floor(rnd() * max); return Math.floor(rnd() * max * 1000); }
function dur() {
  const d = {}; const sign = rnd() < 0.12 ? -1 : 1;
  const mode = rnd();
  const sel = units.filter(() => rnd() < (mode < 0.3 ? 0.9 : 0.4));
  if (sel.length === 0) sel.push(pick(units));
  for (const u of sel) {
    const max = { years: 200, months: 24, weeks: 60, days: 400, hours: 100, minutes: 100, seconds: 100, milliseconds: 1500, microseconds: 1500, nanoseconds: 1500 }[u];
    d[u] = sign * num(max) || 0;
  }
  if (rnd() < 0.03) d[pick(units)] = pick([1.5, NaN, Infinity, -sign, 2 ** 53, 4294967296]);
  return d;
}
const per = +process.env.DUR_PER || 6;
for (const l of locs) {
  for (let k = 0; k < per; k++) {
    let loc = l;
    if (rnd() < 0.05) loc += "-u-nu-" + pick(["arab", "deva", "thai", "hanidec", "latn"]);
    const o = opts(), d = dur();
    const rec = { l: loc, o, d: Object.fromEntries(Object.entries(d).map(([k, v]) => [k, Number.isFinite(v) ? v : String(v)])) };
    try {
      const f = new Intl.DurationFormat(loc, o);
      rec.r = f.resolvedOptions();
      try {
        rec.f = f.format(d);
        rec.p = f.formatToParts(d).map((p) => (p.unit ? [p.type, p.value, p.unit] : [p.type, p.value]));
      } catch (e) { rec.e = e.name; }
    } catch (e) { rec.ce = e.name; }
    console.log(JSON.stringify(rec));
  }
}
