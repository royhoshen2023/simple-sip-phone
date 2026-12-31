// Renders og.html at exactly 1200×630 to og.png here; then save it as website/assets/og.jpg (JPEG, quality 88).
// Needs Playwright with Chromium.
const { chromium } = require('playwright');
const path = require('path');
(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 }, deviceScaleFactor: 1 });
  await page.goto('file://' + path.join(__dirname, 'og.html'));
  await page.evaluate(() => Promise.all([...document.images].map(i => i.decode())));
  await page.screenshot({ path: path.join(__dirname, 'og.png') });
  await browser.close();
})();
