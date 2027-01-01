// Shoots the pages gen.py wrote into the Play images (see ../README.md). Needs Playwright with Chromium.
const { chromium } = require('playwright'); const fs = require('fs'); const path = require('path');
(async () => {
  const b = await chromium.launch();
  const out = path.join(__dirname, '..');
  fs.mkdirSync(path.join(out, 'screenshots'), { recursive: true });
  for (const f of fs.readdirSync(__dirname).filter(n => n.endsWith('.html')).sort()) {
    const [w, h, scale, file] = f.startsWith('shot-') ? [360, 640, 3, `screenshots/${f.slice(5, -5)}.png`]
      : f === 'feature.html' ? [1024, 500, 1, 'feature-graphic.png'] : [512, 512, 1, 'icon-512.png'];
    const p = await b.newPage({ viewport: { width: w, height: h }, deviceScaleFactor: scale });
    await p.goto('file://' + path.join(__dirname, f));
    await p.evaluate(() => Promise.all([...document.images].map(i => i.decode())));
    await p.screenshot({ path: path.join(out, file) });
    await p.close();
  }
  await b.close();
})();
