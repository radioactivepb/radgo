// usage: node gen.mjs SEED COUNT NODE_PATH_DIR > cases.jsonl
// Random MessageFormat patterns and arguments, formatted by @messageformat/core.
import { createRequire } from 'module';
const require = createRequire(process.argv[4] + '/');
const MF = require('@messageformat/core');
let seed = +process.argv[2];
const rnd = () => { seed = (seed * 1664525 + 1013904223) >>> 0; return seed / 2 ** 32; };
const pick = a => a[Math.floor(rnd() * a.length)];
const locales = ['en', 'de', 'fr', 'ru', 'pl', 'ar', 'ja', 'cs', 'es', 'he'];
const words = ['apple', 'x', 'item', "don't", 'a b', 'ünï', '{', '}'.repeat(0), 'foo'];
function text() {
  const t = pick(['hello ', 'x ', ' ', "it''s ", "'{'quoted'}' ", 'a\'b ', '', 'ü ', '100% ']);
  return t;
}
function msg(depth, inPlural) {
  let out = '';
  for (let i = rnd() * 3 | 0; i >= 0; i--) {
    const k = rnd();
    if (k < .35 || depth > 2) out += text();
    else if (k < .5) out += '{' + pick(['a', 'b']) + '}';
    else if (k < .6 && inPlural) out += '#';
    else if (k < .7) out += '{n, number' + pick(['', ', integer', ', percent']) + '}';
    else if (k < .85) {
      let s = '{n, ' + pick(['plural', 'selectordinal']) + ', ';
      if (rnd() < .2) s += 'offset:1 ';
      if (rnd() < .5) s += '=0 {' + msg(depth + 1, true) + '} ';
      if (rnd() < .3) s += '=1 {' + msg(depth + 1, true) + '} ';
      for (const c of ['zero', 'one', 'two', 'few', 'many']) if (rnd() < .4) s += c + ' {' + msg(depth + 1, true) + '} ';
      out += s + 'other {' + msg(depth + 1, true) + '}}';
    } else {
      out += '{s, select, ' + (rnd() < .6 ? 'x {' + msg(depth + 1, false) + '} ' : '') + 'other {' + msg(depth + 1, false) + '}}';
    }
  }
  return out;
}
const n = +process.argv[3];
for (let i = 0; i < n; i++) {
  const pattern = msg(0, false);
  const loc = pick(locales);
  const nv = pick([0, 1, 2, 3, 5, 11, 21, 22, 100, 101, 1000, 1234567, 1.5, 0.25, 12.345678, 2.000001, -3, 42.7]);
  const args = { n: nv, s: pick(['x', 'y']), a: pick(['A', 'bb']), b: 'B' };
  let expect, error = false;
  try { expect = new MF(loc).compile(pattern)(args); } catch (e) { error = true; expect = String(e.message).slice(0, 80); }
  console.log(JSON.stringify({ pattern, loc, args, expect, error }));
}
