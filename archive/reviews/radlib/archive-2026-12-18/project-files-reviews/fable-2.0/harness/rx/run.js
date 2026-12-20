const fs = require('fs');
const vm = require('vm');
const lines = fs.readFileSync(process.argv[2], 'utf8').split('\n');
const out = [];
for (const line of lines) {
  if (!line) continue;
  const c = JSON.parse(line);
  const p = String.fromCharCode(...c.p), s = String.fromCharCode(...c.s);
  let re;
  try { re = new RegExp(p, c.f + 'd'); } catch (e) { out.push('E'); continue; }
  re.lastIndex = c.li;
  let m;
  try {
    m = vm.runInNewContext('re.exec(s)', {re, s}, {timeout: 300});
  } catch (e) { out.push('T'); continue; }
  if (m === null) { out.push('N'); continue; }
  const idx = [];
  for (let i = 0; i < m.indices.length; i++) {
    const x = m.indices[i];
    if (x === undefined) idx.push(-1, -1); else idx.push(x[0], x[1]);
  }
  out.push('[' + idx.join(',') + ']');
}
console.log(out.join('\n'));
