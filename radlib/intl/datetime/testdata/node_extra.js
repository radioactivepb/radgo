// node node_extra.js OUT: special cases for Intl.DateTimeFormat (ICU 78.3):
// locale keywords, numbering systems, defaults, and many time zones.
// Lines: tag, method (f = format, t = toLocaleTimeString defaults,
// a = toLocaleString defaults), options JSON, time ms, parts, resolved.
const fs = require("fs");
const code = { weekday: "w", era: "G", year: "y", month: "M", day: "d", dayPeriod: "B", hour: "h", minute: "m",
  second: "s", fractionalSecond: "S", timeZoneName: "z", literal: "l" };
const T = [Date.UTC(2024, 0, 5, 15, 4, 5, 123), Date.UTC(2023, 6, 9, 0, 7, 9, 5), Date.UTC(2024, 2, 31, 12, 0, 0), Date.UTC(1970, 0, 1, 0, 0, 0)];
const out = [];
function add(tag, method, o, ti) {
  o = Object.assign({ calendar: "gregory" }, o);
  const dtfOpts = Object.assign({}, o);
  if (method === "t" && !["hour", "minute", "second", "dayPeriod", "fractionalSecondDigits", "timeStyle"].some(k => k in o)) Object.assign(dtfOpts, { hour: "numeric", minute: "numeric", second: "numeric" });
  if (method === "a" && !["weekday", "year", "month", "day", "hour", "minute", "second", "dayPeriod", "fractionalSecondDigits", "dateStyle", "timeStyle"].some(k => k in o)) Object.assign(dtfOpts, { year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" });
  let f;
  try { f = new Intl.DateTimeFormat(tag, dtfOpts); } catch (e) { out.push([tag, method, JSON.stringify(o), T[ti], "!" + e.name, ""].join("\t")); return; }
  // Check the defaults emulation against the real methods.
  const d = new Date(T[ti]);
  const real = method === "t" ? d.toLocaleTimeString(tag, o) : method === "a" ? d.toLocaleString(tag, o) : f.format(d);
  if (real !== f.format(d)) throw new Error("defaults mismatch " + tag + JSON.stringify(o));
  out.push([tag, method, JSON.stringify(o), T[ti], f.formatToParts(d).map(p => code[p.type] + p.value).join("|"), JSON.stringify(f.resolvedOptions())].join("\t"));
}
const U = { timeZone: "UTC" };
for (const tag of ["en-u-hc-h23", "en-u-hc-h11", "en-u-hc-h24", "ja-JP", "ja", "en-u-nu-arab", "ar-EG", "ar", "fa", "th", "hi-u-nu-deva",
  "zh-u-ca-gregory", "de-u-hc-h12", "en-GB-u-hc-h12", "ko-KR", "es-419", "pt-BR", "ar-SA", "he-IL", "ur-IN", "my", "ne", "mr", "bn-IN", "en-u-rg-gbzzzz"]) {
  for (const ti of [0, 1, 2]) {
    add(tag, "f", Object.assign({}, U), ti);
    add(tag, "f", Object.assign({ hour: "numeric", minute: "numeric" }, U), ti);
    add(tag, "f", Object.assign({ hour: "numeric", hour12: true }, U), ti);
    add(tag, "f", Object.assign({ hour: "numeric", hourCycle: "h23" }, U), ti);
    add(tag, "f", Object.assign({ hour: "numeric", hourCycle: "h11", hour12: false }, U), ti);
    add(tag, "f", Object.assign({ timeStyle: "medium" }, U), ti);
    add(tag, "f", Object.assign({ timeStyle: "short", hourCycle: "h24" }, U), ti);
    add(tag, "f", Object.assign({ dateStyle: "full", timeStyle: "short", hour12: true }, U), ti);
    add(tag, "f", Object.assign({ dayPeriod: "long", hour: "numeric", minute: "numeric" }, U), ti);
    add(tag, "t", Object.assign({}, U), ti);
    add(tag, "a", Object.assign({}, U), ti);
    add(tag, "a", Object.assign({ hour12: false }, U), ti);
    add(tag, "f", Object.assign({ numberingSystem: "thai" }, U), ti);
    add(tag, "f", Object.assign({ numberingSystem: "arab", hour: "2-digit", minute: "2-digit", timeZoneName: "longOffset", timeZone: "Asia/Kathmandu" }), ti);
  }
}
const zones = ["Asia/Calcutta", "asia/kolkata", "utc", "Etc/GMT", "GMT", "+05:30", "-08", "+0545", "America/Indiana/Knox", "Antarctica/Troll",
  "Pacific/Chatham", "Asia/Kathmandu", "America/St_Johns", "America/Phoenix", "Europe/Dublin", "Africa/Casablanca", "Asia/Tokyo",
  "America/Argentina/Buenos_Aires", "Australia/Sydney", "Australia/Adelaide", "Europe/Kiev", "Europe/Kyiv", "America/Detroit",
  "America/Halifax", "Pacific/Honolulu", "America/Anchorage", "Europe/Moscow", "Asia/Shanghai", "Asia/Urumqi", "Europe/Lisbon",
  "Atlantic/Azores", "America/Mexico_City", "America/Tijuana", "Europe/Madrid", "Atlantic/Canary", "Africa/Abidjan", "Pacific/Kiritimati",
  "America/Santiago", "Pacific/Easter", "Asia/Kolkata", "Europe/Paris", "Europe/Zurich", "America/Toronto", "America/Vancouver", "US/Eastern",
  "Etc/GMT+5", "Etc/GMT-14", "CET", "EST5EDT", "America/Nuuk", "America/Godthab", "Asia/Dubai", "Asia/Singapore"];
for (const tag of ["en", "en-GB", "de", "fr", "ja", "es-MX", "en-AU", "pt-BR", "zh-Hant", "ar", "ru", "hi"]) {
  for (const z of zones) {
    for (const n of ["short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric"]) {
      for (const ti of [0, 1]) add(tag, "f", { hour: "numeric", minute: "numeric", timeZoneName: n, timeZone: z }, ti);
    }
  }
}
for (const o of [{ timeZone: "Mars/Olympus" }, { timeZone: "+24:00" }, { hour: "numeric", dateStyle: "short" }, { fractionalSecondDigits: 4 }, { month: "long", timeZone: "UTC", year: "numeric", day: "numeric", era: "narrow" }])
  add("en", "f", o, 3);
fs.writeFileSync(process.argv[2], out.join("\n") + "\n");
console.error(out.length);
