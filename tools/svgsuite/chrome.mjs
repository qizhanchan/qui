// Renders the resvg suite's SVGs in Chrome: the reference images for
// tools/svgsuite (go run ./tools/svgsuite).
//
//   node tools/svgsuite/chrome.mjs [substring ...]
//
// Each test is opened as a top-level SVG document (so <image> hrefs and
// relative resources load as they do in a page) and screenshotted with a
// transparent background at the size of resvg's own PNG for it (300px
// wide: the suite tests scaling). A root with an absolute width is drawn at
// that width with deviceScaleFactor = 300 / width; a root sized only by its
// viewBox fills a 300px viewport. The suite's fonts (tests/fonts) are
// supplied by @font-face in an adopted style sheet, so the document tree
// and its selectors are untouched.
//
// Outputs go to svg/testdata/out/chrome/<category>/<feature>/<name>.png and
// are reused while newer than their SVG (FORCE=1 redraws).

import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {launchChrome} from '../../widgets/scripts/web/chrome.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const suite = path.join(root, 'svg/testdata/resvg/crates/resvg/tests');
const tests = path.join(suite, 'tests');
const out = path.join(root, 'svg/testdata/out/chrome');
const filters = process.argv.slice(2);
const force = process.env.FORCE === '1';

function walk(dir, acc = []) {
  for (const e of fs.readdirSync(dir, {withFileTypes: true})) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p, acc);
    else if (e.name.endsWith('.svg')) acc.push(p);
  }
  return acc;
}

function pngSize(file) {
  const b = fs.readFileSync(file);
  return {w: b.readUInt32BE(16), h: b.readUInt32BE(20)};
}

const fontsURL = pathToFileURL(path.join(suite, 'fonts')).href;
const faces = [
  ['Noto Sans', 'NotoSans-Regular.ttf', 400, 'normal'],
  ['Noto Sans', 'NotoSans-Italic.ttf', 400, 'italic'],
  ['Noto Sans', 'NotoSans-Thin.ttf', 100, 'normal'],
  ['Noto Sans', 'NotoSans-Light.ttf', 300, 'normal'],
  ['Noto Sans', 'NotoSans-Bold.ttf', 700, 'normal'],
  ['Noto Sans', 'NotoSans-Black.ttf', 900, 'normal'],
  ['Noto Serif', 'NotoSerif-Regular.ttf', 400, 'normal'],
  ['Noto Mono', 'NotoMono-Regular.ttf', 400, 'normal'],
  ['Noto Sans Devanagari', 'NotoSansDevanagari-Regular.ttf', 400, 'normal'],
  ['Noto Sans Malayalam', 'NotoSansMalayalam-Regular.ttf', 400, 'normal'],
  ['Noto Sans No OS2', 'NotoSansNoOS2.subset.ttf', 400, 'normal'],
  ['Noto Color Emoji', 'NotoColorEmojiCOLR.subset.ttf', 400, 'normal'],
  ['Twitter Color Emoji', 'TwitterColorEmoji.subset.ttf', 400, 'normal'],
  ['Amiri', 'Amiri-Regular.ttf', 400, 'normal'],
  ['Mplus 1p', 'MPLUS1p-Regular.ttf', 400, 'normal'],
  ['Roboto Flex', 'RobotoFlex.subset.ttf', '100 1000', 'normal'],
  ['Sedgwick Ave Display', 'SedgwickAveDisplay-Regular.ttf', 400, 'normal'],
  ['Source Sans Pro', 'SourceSansPro-Regular.ttf', 400, 'normal'],
  ['Yellowtail', 'Yellowtail-Regular.ttf', 400, 'normal'],
];
const fontCSS = faces.map(([family, file, weight, style]) =>
  `@font-face{font-family:"${family}";src:url("${fontsURL}/${file}");font-weight:${weight};font-style:${style}}`).join('\n');

const files = walk(tests).sort().filter(f => filters.length === 0 || filters.some(s => f.includes(s)));
const browser = await launchChrome(['--allow-file-access-from-files', '--force-color-profile=srgb', '--font-render-hinting=none']);
const page = await browser.newPage();
let drawn = 0, kept = 0, failed = 0;
for (const file of files) {
  const rel = path.relative(tests, file).replace(/\.svg$/, '.png');
  const dst = path.join(out, rel);
  const refPNG = file.replace(/\.svg$/, '.png');
  if (!fs.existsSync(refPNG)) continue;
  if (!force && fs.existsSync(dst) && fs.statSync(dst).mtimeMs >= fs.statSync(file).mtimeMs) { kept++; continue; }
  const {w, h} = pngSize(refPNG);
  try {
    await page.setViewport({width: w, height: h, deviceScaleFactor: 1});
    await page.goto(pathToFileURL(file).href, {waitUntil: 'load', timeout: 15000});
    const iw = await page.evaluate(async (css) => {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(css);
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
      if (document.fonts) {
        // Ask for every face the document's text names, then wait for them.
        await document.fonts.ready;
      }
      const svg = document.documentElement;
      if (!(svg instanceof SVGSVGElement)) return 0;
      const a = svg.getAttribute('width');
      if (a === null || a.trim().endsWith('%')) return 0;
      try { return svg.width.baseVal.value; } catch { return 0; }
    }, fontCSS);
    if (iw > 0 && Math.abs(iw - w) > 0.01) {
      const s = w / iw;
      await page.setViewport({width: Math.round(iw), height: Math.max(1, Math.round(h / s)), deviceScaleFactor: s});
    }
    // Two frames so font swaps and the new scale have painted.
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    fs.mkdirSync(path.dirname(dst), {recursive: true});
    await page.screenshot({path: dst, omitBackground: true, clip: {x: 0, y: 0, width: w / (iw > 0 ? w / iw : 1), height: h / (iw > 0 ? w / iw : 1)}});
    drawn++;
  } catch (e) {
    failed++;
    console.error(`chrome: ${rel}: ${e.message}`);
  }
}
await browser.close();
console.log(`chrome: ${drawn} drawn, ${kept} up to date, ${failed} failed`);
