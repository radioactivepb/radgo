// Usage: node tok.js cases.json out.jsonl
// cases.json: [{"scope": "source.go", "file": "/path"}...]. Tokenizes each
// file with vscode-textmate and the grammars of npm tm-grammars, writing
// one JSON line per file: {scope, file, lines: [[[start, end, scopes...]...]...]}
// (UTF-16 offsets, lines split on \n with a trailing \r removed).
const fs = require('fs');
const ROOT = process.env.TMREF || '/tmp/tmref/node_modules';
const vt = require(ROOT + '/vscode-textmate');
const onig = require(ROOT + '/vscode-oniguruma');
const meta = require(ROOT + '/tm-grammars');
const dir = ROOT + '/tm-grammars/grammars/';
const byScope = {};
for (const g of [...meta.grammars, ...meta.injections]) byScope[g.scopeName] = g;
const injectTo = {};
for (const g of [...meta.grammars, ...meta.injections]) for (const t of g.injectTo || []) (injectTo[t] = injectTo[t] || []).push(g.scopeName);
const lib = onig.loadWASM(fs.readFileSync(ROOT + '/vscode-oniguruma/release/onig.wasm').buffer).then(() => ({
  createOnigScanner: (p) => new onig.OnigScanner(p),
  createOnigString: (s) => new onig.OnigString(s),
}));
const reg = new vt.Registry({
  onigLib: lib,
  loadGrammar: async (scope) => {
    const g = byScope[scope];
    if (!g || (process.env.ONLY_SCOPES && !process.env.ONLY_SCOPES.split(',').includes(scope))) return null;
    return vt.parseRawGrammar(fs.readFileSync(dir + g.name + '.json', 'utf8'), dir + g.name + '.json');
  },
  getInjections: (scope) => process.env.ONLY_SCOPES ? [] : injectTo[scope] || [],
});
(async () => {
  const cases = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
  const out = fs.createWriteStream(process.argv[3]);
  for (const c of cases) {
    const g = await reg.loadGrammar(c.scope);
    if (!g) continue;
    const text = fs.readFileSync(c.file, 'utf8');
    let st = vt.INITIAL;
    const lines = [];
    for (let line of text.split('\n')) {
      if (line.endsWith('\r')) line = line.slice(0, -1);
      const r = g.tokenizeLine(line, st);
      st = r.ruleStack;
      lines.push(r.tokens.map(t => [t.startIndex, t.endIndex, ...t.scopes]));
    }
    out.write(JSON.stringify({scope: c.scope, file: c.file, lines}) + '\n');
  }
  out.end();
})();
