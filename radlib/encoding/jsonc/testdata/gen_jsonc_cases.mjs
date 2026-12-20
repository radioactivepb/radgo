// Extracts the parse cases of microsoft/node-jsonc-parser's
// src/test/json.test.ts into jsonc-parser-cases.json.
//
//   node gen_jsonc_cases.mjs path/to/node-jsonc-parser/src/test/json.test.ts > jsonc-parser-cases.json
//
// Each line calling assertValidParse or assertInvalidParse is evaluated
// with stand-ins that record the input, the expected value and the
// options; "let options = {...}" lines set the options for the calls
// after them until the next test().
import { readFileSync } from "node:fs";

const src = readFileSync(process.argv[2], "utf8");
const cases = [];
let options = undefined;
const record = (valid) => (input, expected, opts) => {
  cases.push({ input, valid, value: expected === undefined ? null : expected, options: opts || {} });
};
const assertValidParse = record(true);
const assertInvalidParse = record(false);
for (const line of src.split("\n")) {
  const t = line.trim();
  if (t.startsWith("test(")) {
    options = undefined;
  } else if (/^let options = .*;$/.test(t)) {
    options = eval("(" + t.slice("let options = ".length, -1) + ")");
  } else if (/^assert(Valid|Invalid)Parse\(.*\);$/.test(t)) {
    eval(t);
  }
}
process.stdout.write(JSON.stringify(cases, null, 1) + "\n");
