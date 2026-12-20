const fs = require('fs');
const lines = fs.readFileSync(process.argv[2], 'utf8').split('\n');
const out = [];
for (const line of lines) {
  if (!line) continue;
  const c = JSON.parse(line);
  let u;
  try { u = c.b ? new URL(c.i, c.b) : new URL(c.i); } catch (e) { out.push(JSON.stringify('E')); continue; }
  if (c.s) u[c.s] = c.v;
  out.push(JSON.stringify(u.href + ' | ' + u.origin + ' | ' + u.protocol + ' ' + u.host + ' ' + u.hostname + ' ' + u.port + ' ' + u.pathname + ' ' + u.search + ' ' + u.hash));
}
console.log(out.join('\n'));
