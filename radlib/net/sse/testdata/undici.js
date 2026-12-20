// Differential oracle: feeds random event streams to Node's EventSource
// (undici) and records what it dispatches.
//   node --experimental-eventsource net/sse/testdata/undici.js 3000 | gzip > net/sse/testdata/undici.jsonl.gz
const http = require("http");
const N = Number(process.argv[2] ?? 2000);
let seed = 12345;
function rnd(n) { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; }
const toks = ["data", "data:", "data: x", "data:  two", "data:é", "event:foo", "event: bar", "event",
  "id: 1", "id:abc", "id", "id: a\0b", "retry: 100", "retry:abc", "retry: 5 ", "retry:", ":comment", ":",
  "\r", "\n", "\r\n", "\n\n", "\r\r", "\xef\xbb\xbf", "\xff", "\xe2\x82", "\xc3", " ", "x", "é", "😀", "data:a\rdata:b",
  "dat", "a:", "DATA:x", "data :x", "\0", "\t"];
function gen() {
  const parts = [];
  const n = 1 + rnd(25);
  for (let i = 0; i < n; i++) parts.push(toks[rnd(toks.length)]);
  // Byte strings: tokens with \x escapes above are raw bytes (latin1).
  return Buffer.concat(parts.map(t => /[\x80-\xff]/.test(t) && !/[^\x00-\xff]/.test(t) ? Buffer.from(t, "latin1") : Buffer.from(t, "utf8")));
}
let cur;
const srv = http.createServer((req, res) => {
  res.writeHead(200, { "Content-Type": "text/event-stream" });
  res.end(cur);
});
srv.listen(0, "127.0.0.1", async () => {
  const url = `http://127.0.0.1:${srv.address().port}/`;
  for (let i = 0; i < N; i++) {
    cur = gen();
    const events = await new Promise(resolve => {
      const evs = [];
      const es = new EventSource(url);
      const on = e => evs.push({ type: e.type, data: e.data, id: e.lastEventId });
      es.onmessage = on;
      for (const t of ["foo", "bar", "event", "message "]) es.addEventListener(t, on);
      es.onerror = () => { es.close(); resolve(evs); };
    });
    process.stdout.write(JSON.stringify({ in: cur.toString("base64"), events }) + "\n");
  }
  srv.close();
});
