// Chrome oracle for TestChrome: runs every selector in window.SELS
// through querySelectorAll and CSSOM, then replaces the document with
// the JSON results. Elements are numbered in getElementsByTagName("*")
// order. Used by chrome.sh.
(function () {
  for (const s of Array.from(document.querySelectorAll("script.oracle"))) s.remove();
  const all = Array.from(document.getElementsByTagName("*"));
  const out = [];
  for (const sel of window.SELS) {
    const r = { s: sel };
    try {
      r.m = Array.from(document.querySelectorAll(sel), (e) => all.indexOf(e));
    } catch (e) {
      r.err = true;
    }
    try {
      const sh = new CSSStyleSheet();
      sh.insertRule(sel + "{}");
      if (sh.cssRules.length === 1 && sh.cssRules[0].selectorText !== undefined) r.t = sh.cssRules[0].selectorText;
    } catch (e) {}
    out.push(r);
  }
  const pre = document.createElement("pre");
  pre.id = "out";
  pre.textContent = JSON.stringify(out);
  document.documentElement.replaceChildren(pre);
})();
