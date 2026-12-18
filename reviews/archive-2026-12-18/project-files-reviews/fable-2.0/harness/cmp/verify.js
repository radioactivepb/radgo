const fs = require('fs'), z = require('zlib');
let bad = 0;
const dir = '/root/fable/tmp/cmp/';
for (const f of fs.readdirSync(dir).sort()) {
  if (!f.endsWith('.zst') && !f.endsWith('.br')) continue;
  const raw = fs.readFileSync(dir + f.replace(/\.\w+$/, '.raw'));
  try {
    const got = f.endsWith('.zst') ? z.zstdDecompressSync(fs.readFileSync(dir + f), {maxOutputLength: 1<<30}) : z.brotliDecompressSync(fs.readFileSync(dir + f));
    if (!got.equals(raw)) { console.log('MISMATCH', f); bad++; }
  } catch (e) { console.log('ERROR', f, e.message); bad++; }
}
console.log('node done, bad =', bad);
