// node node_collate.js OUT_DIR
// Writes compare.jsonl.gz (one JSON array per line: locale, options
// index, a, b, Node's compare result) and resolved.jsonl.gz (requested
// locale, options, resolvedOptions or the error) from Node's
// Intl.Collator (ICU 78.3). Test strings come from the characters each
// locale's tailoring rules mention (data/rules.txt.gz), plus a fixed set
// of Latin, digit, punctuation and case/accent variants.
const fs = require("fs");
const zlib = require("zlib");
const path = require("path");
const out = process.argv[2];

const rulesTxt = zlib.gunzipSync(fs.readFileSync(path.join(__dirname, "../data/rules.txt.gz"))).toString();
const rulesByLoc = {};
for (const line of rulesTxt.split("\n")) {
  const f = line.split("\t");
  if (f[0] === "R") (rulesByLoc[f[1]] = rulesByLoc[f[1]] || []).push(f.slice(3).join("\t"));
}

// Deterministic PRNG.
let seed = 12345;
const rnd = n => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; };

const available = Intl.Collator.supportedLocalesOf(
  fs.readFileSync(path.join(__dirname, "available.txt"), "utf8").split(/\s+/).filter(Boolean));

const base = ["a", "A", "b", "B", "á", "Á", "à", "ä", "Ä", "â", "ae", "æ", "Æ", "ab", "Ab", "aB", "ac", "c", "č", "ch", "Ch", "CH",
  "d", "đ", "e", "é", "ě", "h", "i", "ı", "İ", "I", "l", "ł", "ll", "n", "ñ", "o", "ö", "ø", "œ", "oe", "r", "ř", "s", "š", "ß",
  "ss", "t", "u", "ü", "ue", "v", "w", "x", "y", "z", "ž", "þ", "å", "aa", "Aa", "AA", "1", "2", "9", "10", "01", "a1", "a2",
  "a10", "a 1", " ", "-", "_", ".", "'", "a-b", "ab-", "a b", "co-op", "coop", "co op", "$", "€", "%", "@", "&", "日", "本",
  "一", "αβ", "Ω", "я", "Ё", "ё", "е", "א", "ب", "ก", "ไก", "क", "가", "あ", "ア", "ｱ", "ー", "ゝ", "🙂", "́a", "á",
  "ậ", "ậ", "ạ̀", "ǅ", "ǆ", "ﬁ", "fi"];

const optionSets = [{}, { sensitivity: "base" }, { sensitivity: "accent" }, { sensitivity: "case" },
  { caseFirst: "upper" }, { caseFirst: "lower" }, { numeric: true }, { ignorePunctuation: true }, { usage: "search" }];

const isSyntax = c => /[\s!-/:-@\[-`{-~]/.test(c);
function charsFor(loc) {
  const lang = loc.split("-")[0];
  const s = new Set();
  for (const [k, rs] of Object.entries(rulesByLoc)) {
    if (k !== lang && !k.startsWith(lang + "_")) continue;
    for (const r of rs) for (const c of r) {
      const cp = c.codePointAt(0);
      if (!isSyntax(c) && !(cp >= 0xd800 && cp <= 0xdfff) && cp !== 0xfffe && cp !== 0xffff) s.add(c);
    }
  }
  let a = [...s].filter(c => !isSyntax(c));
  while (a.length > 120) a.splice(rnd(a.length), 1);
  return a;
}

const opts = [];
const optIndex = o => { const k = JSON.stringify(o); let i = opts.indexOf(k); if (i < 0) { opts.push(k); i = opts.length - 1; } return i; };
const lines = [];
for (const loc of available) {
  const chars = charsFor(loc);
  let strs = [...base];
  for (const c of chars) {
    strs.push(c, c + "a", "a" + c, c.toUpperCase());
    strs.push(c + chars[rnd(chars.length)]);
  }
  for (let i = 0; i < 40 && chars.length; i++) strs.push(chars[rnd(chars.length)] + chars[rnd(chars.length)] + chars[rnd(chars.length)]);
  strs = [...new Set(strs)];
  const sets = [{}, optionSets[1 + rnd(optionSets.length - 1)], optionSets[1 + rnd(optionSets.length - 1)]];
  // Every collation type the locale has (V8's valid values).
  for (const co of ["phonebk", "trad", "dict", "stroke", "zhuyin", "unihan", "pinyin", "searchjl", "compat", "phonetic", "emoji", "eor"]) {
    const r = new Intl.Collator(loc, { collation: co }).resolvedOptions();
    if (r.collation === co) sets.push({ collation: co });
  }
  for (const o of sets) {
    const coll = new Intl.Collator(loc, o);
    const sorted = [...strs].sort(coll.compare);
    const oi = optIndex(o);
    const pairs = [];
    for (let i = 0; i + 1 < sorted.length; i++) pairs.push([sorted[i], sorted[i + 1]]);
    for (let i = 0; i < 60; i++) pairs.push([strs[rnd(strs.length)], strs[rnd(strs.length)]]);
    for (const [a, b] of pairs) lines.push(JSON.stringify([loc, oi, a, b, coll.compare(a, b)]));
  }
}
fs.writeFileSync(path.join(out, "options.json"), JSON.stringify(opts.map(s => JSON.parse(s))));
fs.writeFileSync(path.join(out, "compare.jsonl.gz"), zlib.gzipSync(lines.join("\n") + "\n", { level: 9 }));

// resolvedOptions.
const tags = [...available, "de-CH", "de-u-co-phonebk", "de-AT-u-co-phonebk", "de-u-co-search", "de-u-co-standard", "de-u-co-foo",
  "fr-u-co-phonebk", "zh-u-co-pinyin", "zh-u-co-stroke", "zh-TW-u-co-pinyin", "ja-u-co-unihan", "ko-u-co-searchjl", "es-u-co-trad",
  "sv-u-co-reformed", "en-u-kn", "en-u-kn-false", "en-u-kf-upper", "en-u-kn-true-kf-lower", "sr-Latn-ME", "yue", "und", "xx",
  "en-GB", "pt-BR", "ar-u-co-compat", "tl", "iw", "in", "mo", "sh", "ckb", "zh-Hans-CN", "es-ES", "en-u-nu-arab-kn",
  "de-u-co-eor", "sr-Latn-u-co-search", "zh-u-co-gb2312", "zh-u-co-big5han", "ko-u-co-search", "en-u-kf", "en-u-kn-yes",
  "si-u-co-dict", "ln-u-co-phonetic", "zh-Hant-u-co-zhuyin", "fi-u-co-trad", "bn-u-co-trad", "kn-u-co-trad", "vi-u-co-trad"];
const ropts = [{}, { usage: "search" }, { sensitivity: "case" }, { ignorePunctuation: true }, { numeric: true },
  { caseFirst: "upper" }, { collation: "phonebk" }, { collation: "search" }, { usage: "search", collation: "phonebk" },
  { caseFirst: "false" }, { collation: "eor" }, { collation: "trad" }, { numeric: false, caseFirst: "lower" }];
const rlines = [];
for (const t of tags) for (const o of ropts) {
  let r;
  try { r = new Intl.Collator(t, o).resolvedOptions(); } catch (e) { r = String(e); }
  rlines.push(JSON.stringify([t, o, r]));
}
fs.writeFileSync(path.join(out, "resolved.jsonl.gz"), zlib.gzipSync(rlines.join("\n") + "\n", { level: 9 }));
console.log(lines.length, "pairs,", rlines.length, "resolved");
