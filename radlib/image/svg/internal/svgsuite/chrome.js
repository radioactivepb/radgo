// node chrome.js ROOT WIDTH HEIGHT SCALE < list
//
// Takes a picture of each file of the list, "NAME<tab>PICTURE" a line, as
// Chrome shows it. ROOT is served as http://svgsuite.test/; nothing else is
// reachable.
const fs = require('fs');
const path = require('path');
const { chromium } = require('playwright');

const root = process.argv[2];
const [width, height, scale] = process.argv.slice(3).map(Number);
const base = 'http://svgsuite.test/';
const types = {
  '.svg': 'image/svg+xml', '.png': 'image/png', '.jpg': 'image/jpeg', '.gif': 'image/gif', '.css': 'text/css',
  '.html': 'text/html', '.xhtml': 'application/xhtml+xml', '.xht': 'application/xhtml+xml', '.js': 'text/javascript',
  '.ttf': 'font/ttf', '.otf': 'font/otf', '.woff': 'font/woff', '.woff2': 'font/woff2',
};

(async () => {
  const list = fs.readFileSync(0, 'utf8').split('\n').filter(Boolean).map((l) => l.split('\t'));
  const browser = await chromium.launch({ args: ['--disable-lcd-text', '--font-render-hinting=none', '--force-color-profile=srgb'] });
  const work = async () => {
    const context = await browser.newContext({ viewport: { width, height }, deviceScaleFactor: scale });
    await context.route('**/*', (route) => {
      const url = new URL(route.request().url());
      const file = path.join(root, path.normalize(decodeURIComponent(url.pathname)));
      if (url.origin + '/' !== base || !fs.existsSync(file) || !fs.statSync(file).isFile()) return route.fulfill({ status: 404, body: '' });
      return route.fulfill({ body: fs.readFileSync(file), contentType: types[path.extname(file)] || 'application/octet-stream' });
    });
    const page = await context.newPage();
    for (let next; (next = list.shift()); ) {
      const [name, picture] = next;
      try {
        await page.goto(base + name.split('/').map(encodeURIComponent).join('/'), { timeout: 10000 });
        await page.evaluate(() => document.fonts.ready.then(() => 0));
        await page.screenshot({ path: picture, timeout: 10000 });
      } catch (e) {
        console.log(`${name}: Chrome: ${String(e).split('\n')[0]}`);
      }
    }
  };
  await Promise.all([1, 2, 3, 4].map(work));
  await browser.close();
})();
