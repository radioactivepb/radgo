// Parses every file in a directory with the npm "yaml" package (YAML 1.2
// core schema) and writes one JSON line per file:
//   node ref.mjs IN_DIR OUT.jsonl   (run with NODE_PATH or from a directory with node_modules/yaml)
import { parseAllDocuments } from 'yaml'
import fs from 'fs'
const [dir, out] = process.argv.slice(2)
const lines = []
for (const f of fs.readdirSync(dir).sort()) {
  const src = fs.readFileSync(`${dir}/${f}`, 'utf8')
  const r = { f }
  try {
    const docs = parseAllDocuments(src, { version: '1.2', merge: true, uniqueKeys: true, maxAliasCount: 100000 })
    const arr = Array.isArray(docs) ? docs : [docs]
    if (arr.some(d => d.errors.length)) { r.ok = false; r.err = arr.flatMap(d => d.errors).map(e => e.code).join(',') }
    else { r.ok = true; r.v = JSON.stringify(arr.map(d => d.toJS({ maxAliasCount: 100000 }))) }
  } catch (e) { r.ok = false; r.err = String(e).slice(0, 80) }
  lines.push(JSON.stringify(r))
}
fs.writeFileSync(out, lines.join('\n') + '\n')
