// Usage: node gen.js out.jsonl   (FEATURES_ONLY=1: only features.txt; ONIG_DATA=dir holding lines.txt and features.txt; TMREF=node_modules dir)
// For every match/begin/end/while pattern in npm tm-grammars, and for the
// hand-written patterns in features.txt, records vscode-oniguruma's
// findNextMatchSync results on lines of lines.txt (NUL-separated): up to
// 12 searches that match (continuing from each match end, as a tokenizer
// does, so \G is exercised) and 4 that do not.
const fs = require('fs');
const path = require('path');
const ROOT = process.env.TMREF || '/tmp/tmref/node_modules';
const onig = require(ROOT + '/vscode-oniguruma');
const wasm = fs.readFileSync(ROOT + '/vscode-oniguruma/release/onig.wasm').buffer;
const here = process.env.ONIG_DATA || __dirname;
const lines = fs.readFileSync(path.join(here, 'lines.txt'), 'utf8').split('\0');
let seed = 12345;
const rnd = (n) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; };
const pats = new Set();
function walk(o) {
  if (Array.isArray(o)) { o.forEach(walk); return; }
  if (o && typeof o === 'object') {
    for (const k of ['match', 'begin', 'end', 'while']) if (typeof o[k] === 'string') pats.add(o[k]);
    for (const v of Object.values(o)) walk(v);
  }
}
const dir = ROOT + '/tm-grammars/grammars';
if (!process.env.FEATURES_ONLY) for (const f of fs.readdirSync(dir).sort()) walk(JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8')));
const feat = path.join(here, 'features.txt');
if (fs.existsSync(feat)) for (const l of fs.readFileSync(feat, 'utf8').split('\n')) if (l) pats.add(l);
onig.loadWASM(wasm).then(() => {
  const out = fs.createWriteStream(process.argv[2]);
  const strs = lines.map(l => onig.createOnigString(l));
  for (const p of pats) {
    let sc;
    try { sc = new onig.OnigScanner([p]); } catch (e) { out.write(JSON.stringify({p, err: String(e.message || e)}) + '\n'); continue; }
    const cases = [];
    let hits = 0, misses = 0;
    for (let tries = 0; tries < 400 && (hits < 12 || misses < 4); tries++) {
      const li = rnd(lines.length);
      const L = lines[li].length;
      let start = tries % 2 === 0 ? 0 : rnd(L + 1);
      let m = sc.findNextMatchSync(strs[li], start);
      if (!m) {
        if (misses < 4) { cases.push([li, start, null]); misses++; }
        continue;
      }
      if (hits >= 12) continue;
      // Follow the chain along the line.
      for (let k = 0; k < 4 && m && hits < 12; k++) {
        cases.push([li, start, m.captureIndices.flatMap(c => [c.start, c.end])]);
        hits++;
        const e = m.captureIndices[0].end;
        start = e > start || e > m.captureIndices[0].start ? e : e + 1;
        if (start > L) break;
        m = sc.findNextMatchSync(strs[li], start);
      }
    }
    out.write(JSON.stringify({p, cases}) + '\n');
  }
  out.end();
});
