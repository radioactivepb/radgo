// Generates bun.json: CSS colour strings and Bun.color's [r,g,b,a]
// (lightningcss) for them, or null where Bun rejects the input.
//   bun testdata/bun_colors.js > testdata/bun.json && gzip -9n testdata/bun.json
let seed = 12345;
const rnd = () => (seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648;
const pick = (a) => a[Math.floor(rnd() * a.length)];
const n = (lo, hi, dp = 2) => (lo + rnd() * (hi - lo)).toFixed(pick([0, dp]));
const out = [];
const add = (s) => out.push([s, Bun.color(s, "[rgba]")]);
for (let i = 0; i < 400; i++) {
  const h = (rnd() * 16 ** 8 >>> 0).toString(16).padStart(8, "0");
  add("#" + h.slice(0, pick([3, 4, 6, 8])));
}
for (let i = 0; i < 3000; i++) {
  const alpha = pick(["", "", ` / ${n(0, 1)}`, ` / ${n(0, 100)}%`]);
  const lalpha = pick(["", "", `, ${n(0, 1)}`, `, ${n(0, 100)}%`]);
  const hu = pick([n(-400, 800), n(-400, 800) + "deg", n(-7, 7) + "rad", n(-500, 500) + "grad", n(-2, 2) + "turn"]);
  switch (i % 9) {
    case 0: add(`rgb(${n(-20, 280)} ${n(-20, 280)} ${n(-20, 280)}${alpha})`); break;
    case 1: add(`rgb(${n(-5, 105)}% ${n(-5, 105)}% ${n(-5, 105)}%${alpha})`); break;
    case 2: add(`${pick(["rgb", "rgba"])}(${n(0, 255, 0)}, ${n(0, 255, 0)}, ${n(0, 255, 0)}${lalpha})`); break;
    case 3: add(`hsl(${hu} ${n(0, 100)}% ${n(0, 100)}%${alpha})`); break;
    case 4: add(`${pick(["hsl", "hsla"])}(${n(-360, 720)}, ${n(0, 100)}%, ${n(0, 100)}%${lalpha})`); break;
    case 5: add(`hwb(${hu} ${n(0, 100)}% ${n(0, 100)}%${alpha})`); break;
    case 6: add(`lab(${n(0, 100)}% ${n(-125, 125)} ${n(-125, 125)}${alpha})`); break;
    case 7: add(`lch(${n(0, 100)}% ${n(0, 150)} ${n(0, 360)}${alpha})`); break;
    case 8: add(`oklch(${n(0, 100)}% ${n(0, 0.4, 3)} ${n(0, 360)}${alpha})`); break;
  }
}
for (const s of ["red", "rebeccapurple", "transparent", "rgb(none 20 30)", "hsl(none 50% 50%)",
  "rgb(10.6, 20.4, 30.5)", "rgb(1e1 20 30)", "hsl(0.5turn 50% 50%)", "#ABCDEF", "lab(50 40 -20)"]) add(s);
console.log(JSON.stringify(out).replace(/\],\[/g, "],\n["));
