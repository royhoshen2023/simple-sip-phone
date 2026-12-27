// Renders the launch screen mark (LaunchLogo.svg, LaunchLogo-Dark.svg) to the LaunchLogo image set,
// at 1x/2x/3x with a transparent background. Run from the repository folder: node design/render-launch.js
// (needs Playwright with Chromium).
const { chromium } = require('playwright');
const fs = require('fs');
const path = require('path');

const POINTS = 120;   // drawn size on the launch screen, in points
const out = path.join(__dirname, '..', 'SipPhone/Resources/Assets.xcassets/LaunchLogo.imageset');
const variants = [
  { svg: 'LaunchLogo.svg', name: 'LaunchLogo', appearances: undefined },
  { svg: 'LaunchLogo-Dark.svg', name: 'LaunchLogo-Dark', appearances: [{ appearance: 'luminosity', value: 'dark' }] },
];

(async () => {
  fs.mkdirSync(out, { recursive: true });
  const browser = await chromium.launch();
  const images = [];
  for (const v of variants) {
    const svg = fs.readFileSync(path.join(__dirname, v.svg), 'utf8');
    for (const scale of [1, 2, 3]) {
      const page = await browser.newPage({ viewport: { width: POINTS, height: POINTS }, deviceScaleFactor: scale });
      await page.setContent(`<html><body style="margin:0;background:transparent">
        <div style="width:${POINTS}px;height:${POINTS}px">${svg.replace('<svg ', '<svg style="width:100%;height:100%" ')}</div></body></html>`);
      const file = `${v.name}@${scale}x.png`;
      await page.screenshot({ path: path.join(out, file), omitBackground: true });
      await page.close();
      images.push({ ...(v.appearances && { appearances: v.appearances }), filename: file, idiom: 'universal', scale: `${scale}x` });
    }
  }
  await browser.close();
  fs.writeFileSync(path.join(out, 'Contents.json'),
    JSON.stringify({ images, info: { author: 'xcode', version: 1 } }, null, 2) + '\n');
  console.log(`wrote ${images.length} images to ${out}`);
})();
