// Usage: node theme.js cases.json themes.json out.jsonl
// For each theme (a tm-themes file name) and case, writes the foreground,
// background and font style of every UTF-16 unit of every line, as
// vscode-textmate computes them: {theme, file, lines: ["fg bg fs,..."]}.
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
  createOnigScanner: (p) => new onig.OnigScanner(p), createOnigString: (s) => new onig.OnigString(s) }));
function rawTheme(t) {
  let settings = t.tokenColors || t.settings || [];
  const hasDefault = settings.some(s => s.settings && (s.scope === undefined || s.scope === '' ));
  if (!hasDefault) settings = [{settings: {foreground: (t.colors || {})['editor.foreground'], background: (t.colors || {})['editor.background']}}, ...settings];
  return {name: t.name, settings};
}
(async () => {
  const cases = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
  const themes = JSON.parse(fs.readFileSync(process.argv[3], 'utf8'));
  const out = fs.createWriteStream(process.argv[4]);
  for (const tn of themes) {
    const t = JSON.parse(fs.readFileSync(ROOT + '/tm-themes/themes/' + tn, 'utf8'));
    const reg = new vt.Registry({ onigLib: lib, getInjections: (s) => injectTo[s] || [],
      loadGrammar: async (s) => byScope[s] ? vt.parseRawGrammar(fs.readFileSync(dir + byScope[s].name + '.json', 'utf8'), dir + byScope[s].name + '.json') : null });
    reg.setTheme(rawTheme(t));
    const cmap = reg.getColorMap();
    for (const c of cases) {
      const g = await reg.loadGrammar(c.scope);
      let st = vt.INITIAL;
      const lines = [];
      for (let line of fs.readFileSync(c.file, 'utf8').split('\n')) {
        if (line.endsWith('\r')) line = line.slice(0, -1);
        const r = g.tokenizeLine2(line, st);
        st = r.ruleStack;
        const toks = r.tokens; const parts = [];
        for (let i = 0; i < toks.length; i += 2) {
          const s = toks[i], e = i + 2 < toks.length ? toks[i + 2] : line.length, m = toks[i + 1];
          const fsy = (m >>> 11) & 0xF, fg = cmap[(m >>> 15) & 0x1FF], bg = cmap[(m >>> 24) & 0xFF];
          parts.push([s, e, fg, bg, fsy]);
        }
        lines.push(parts);
      }
      out.write(JSON.stringify({theme: tn, scope: c.scope, file: c.file, lines}) + '\n');
    }
  }
  out.end();
})();
